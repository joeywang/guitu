package proxy

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

const connectLine = "CONNECT www.allowed.test:443 HTTP/1.1"

func TestNodeRefusesATunnelWhenItIsFull(t *testing.T) {
	h := startProxyWith(t, func(handler *Handler) { handler.MaxTunnels = 1 })
	_, first := sendRequest(t, h.proxyAddr, connectLine, validAuthHeader("u1"))

	_, second := sendRequest(t, h.proxyAddr, connectLine, validAuthHeader("u2"))

	if first.StatusCode != http.StatusOK || second.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("statuses %d and %d, want 200 and 503", first.StatusCode, second.StatusCode)
	}
}

func TestNodeLimitsTunnelsPerUserButNotOtherUsers(t *testing.T) {
	h := startProxyWith(t, func(handler *Handler) { handler.MaxTunnelsPerUser = 1 })
	sendRequest(t, h.proxyAddr, connectLine, validAuthHeader("u1"))

	_, sameUser := sendRequest(t, h.proxyAddr, connectLine, validAuthHeader("u1"))
	_, otherUser := sendRequest(t, h.proxyAddr, connectLine, validAuthHeader("u2"))

	if sameUser.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("same user status %d, want 429", sameUser.StatusCode)
	}
	if otherUser.StatusCode != http.StatusOK {
		t.Fatalf("other user status %d, want 200", otherUser.StatusCode)
	}
}

func TestClosingATunnelFreesItsSlot(t *testing.T) {
	h := startProxyWith(t, func(handler *Handler) { handler.MaxTunnels = 1 })
	conn, _ := sendRequest(t, h.proxyAddr, connectLine, validAuthHeader("u1"))
	conn.Close()

	deadline := time.Now().Add(2 * time.Second)
	for {
		_, response := sendRequest(t, h.proxyAddr, connectLine, validAuthHeader("u2"))
		if response.StatusCode == http.StatusOK {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("slot never freed, last status %d", response.StatusCode)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestThrottleSpreadsBytesOverTimeAtTheGivenRate(t *testing.T) {
	clock := time.Unix(0, 0)
	var slept time.Duration
	throttle := NewThrottle(1000,
		func() time.Time { return clock },
		func(d time.Duration) { slept += d; clock = clock.Add(d) })

	throttle.Wait(500)
	throttle.Wait(500)
	throttle.Wait(1000)

	if slept != time.Second {
		t.Fatalf("slept %v, want 1s for 2000 bytes at 1000 B/s with the first chunk free", slept)
	}
}

func TestThrottleDoesNotSaveUpAllowanceWhileIdle(t *testing.T) {
	clock := time.Unix(0, 0)
	var slept time.Duration
	throttle := NewThrottle(1000,
		func() time.Time { return clock },
		func(d time.Duration) { slept += d; clock = clock.Add(d) })
	throttle.Wait(1000)
	clock = clock.Add(time.Hour)

	throttle.Wait(1000)
	throttle.Wait(1000)

	if slept != time.Second {
		t.Fatalf("slept %v, want 1s", slept)
	}
}

func TestRateForPlanFallsBackToNoLimit(t *testing.T) {
	handler := &Handler{RateBytesPerSecond: map[string]int64{"free": 500}}

	if handler.throttleFor(Identity{UserID: "u1", Plan: "free"}) == nil {
		t.Fatal("free plan should be throttled")
	}
	if handler.throttleFor(Identity{UserID: "u2", Plan: "member"}) != nil {
		t.Fatal("plan without a rate should not be throttled")
	}
	first := handler.throttleFor(Identity{UserID: "u1", Plan: "free"})
	if first != handler.throttleFor(Identity{UserID: "u1", Plan: "free"}) {
		t.Fatal("a user's tunnels must share one throttle")
	}
}

func TestReporterSendsDrainedUsageWithTheNodeToken(t *testing.T) {
	var gotAuth string
	var gotBody struct{ Usage map[string]int64 }
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		json.NewDecoder(r.Body).Decode(&gotBody)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer api.Close()
	usage := NewUsage()
	usage.Add("u1", 42)
	reporter := &Reporter{Usage: usage, URL: api.URL, Token: "node-token"}

	if err := reporter.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}

	if gotAuth != "Bearer node-token" || gotBody.Usage["u1"] != 42 {
		t.Fatalf("auth %q body %+v", gotAuth, gotBody)
	}
	if len(usage.Snapshot()) != 0 {
		t.Fatal("usage not cleared after a successful report")
	}
}

func TestReporterKeepsUsageWhenTheAPIRefuses(t *testing.T) {
	url, received := startReportingAPI(t, 1)
	usage := NewUsage()
	usage.Add("u1", 42)
	reporter := &Reporter{Usage: usage, URL: url, Token: "node-token"}

	if err := reporter.Flush(context.Background()); err == nil {
		t.Fatal("expected an error")
	}
	if err := reporter.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}

	reports := *received
	if len(reports) != 2 || reports[1].Usage["u1"] != 42 {
		t.Fatalf("usage lost after a refusal: %+v", reports)
	}
}

type usageReport struct {
	Day   string
	Batch string
	Usage map[string]int64
}

// startReportingAPI answers the first `refusals` reports with 500 and records every report it receives.
func startReportingAPI(t *testing.T, refusals int) (string, *[]usageReport) {
	t.Helper()
	received := &[]usageReport{}
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var report usageReport
		json.NewDecoder(r.Body).Decode(&report)
		*received = append(*received, report)
		if len(*received) <= refusals {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(api.Close)
	return api.URL, received
}

func TestReporterResendsARefusedReportUnchangedAndSendsLaterUsageSeparately(t *testing.T) {
	url, received := startReportingAPI(t, 1)
	usage := NewUsage()
	usage.Add("u1", 42)
	reporter := &Reporter{Usage: usage, URL: url, Token: "node-token"}
	reporter.Flush(context.Background())
	usage.Add("u1", 8)

	if err := reporter.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}

	reports := *received
	if len(reports) != 3 {
		t.Fatalf("%d reports, want the refused one, its resend and one for the later usage: %+v", len(reports), reports)
	}
	refused, resent, later := reports[0], reports[1], reports[2]
	if refused.Batch == "" || resent.Batch != refused.Batch || resent.Usage["u1"] != 42 {
		t.Fatalf("resend %+v does not repeat the refused report %+v", resent, refused)
	}
	if later.Batch == refused.Batch || later.Usage["u1"] != 8 {
		t.Fatalf("later usage report %+v", later)
	}
}

func TestReporterGivesUpOnAReportAfterItsAttemptsSoLaterUsageStillGetsThrough(t *testing.T) {
	url, received := startReportingAPI(t, 3)
	usage := NewUsage()
	usage.Add("u1", 42)
	reporter := &Reporter{Usage: usage, URL: url, Token: "node-token", MaxAttempts: 3}
	for i := 0; i < 3; i++ {
		if err := reporter.Flush(context.Background()); err == nil {
			t.Fatalf("attempt %d: expected an error", i+1)
		}
	}
	usage.Add("u1", 8)

	if err := reporter.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}

	reports := *received
	if len(reports) != 4 {
		t.Fatalf("%d reports, want three attempts at the first and one for the later usage: %+v", len(reports), reports)
	}
	if later := reports[3]; later.Batch == reports[0].Batch || later.Usage["u1"] != 8 {
		t.Fatalf("after giving up, sent %+v, want only the later usage under a new identifier", later)
	}
}

func TestReporterSendsNothingWhenThereIsNoUsage(t *testing.T) {
	called := false
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { called = true }))
	defer api.Close()
	reporter := &Reporter{Usage: NewUsage(), URL: api.URL, Token: "node-token"}

	if err := reporter.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	if called {
		t.Fatal("reported empty usage")
	}
}
