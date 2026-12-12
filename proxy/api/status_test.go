package api

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"guitu/proxy"
)

func withProbes(w *world) *Prober {
	w.server.Rules = proxy.Rules{Version: 7, Services: []proxy.Service{
		{ID: "bilibili", Name: "B站", Kind: "video", Gate: []string{"bilibili.com"},
			Probe: &proxy.Probe{URL: "https://api.bilibili.com/zone", Unlocked: "86", Blocked: "44"}},
		{ID: "qq", Name: "QQ音乐", Kind: "audio", Gate: []string{"y.qq.com"}},
	}}
	w.server.Nodes = []proxy.Node{
		{Scheme: "https", Host: "sh1.example.net", Port: 443},
		{Scheme: "https", Host: "gz1.example.net", Port: 443},
	}
	w.server.Board = NewStatusBoard(w.server.Store)
	return &Prober{
		Rules:  w.server.Rules,
		Nodes:  w.server.Nodes,
		Secret: w.server.Secret,
		Board:  w.server.Board,
		Now:    w.server.Now,
	}
}

func nodesOf(t *testing.T, body map[string]any, serviceID string) []map[string]any {
	t.Helper()
	for _, raw := range body["services"].([]any) {
		service := raw.(map[string]any)
		if service["id"] == serviceID {
			var nodes []map[string]any
			for _, node := range service["nodes"].([]any) {
				nodes = append(nodes, node.(map[string]any))
			}
			return nodes
		}
	}
	t.Fatalf("service %q missing from %v", serviceID, body)
	return nil
}

func TestStatusBeforeAnyProbeIsPendingOrUntested(t *testing.T) {
	w := newWorld(t)
	withProbes(w)

	recorder, body := w.call("GET", "/v1/status", "", nil)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d", recorder.Code)
	}
	if got := nodesOf(t, body, "bilibili")[0]["status"]; got != StatusPending {
		t.Fatalf("bilibili %v, want pending", got)
	}
	if got := nodesOf(t, body, "qq")[0]["status"]; got != StatusUntested {
		t.Fatalf("qq %v, want untested", got)
	}
}

func TestProberRecordsEachServicePerNodeWithAProbeCredential(t *testing.T) {
	w := newWorld(t)
	prober := withProbes(w)
	var seenUsers []string
	prober.Fetch = func(ctx context.Context, node proxy.Node, credential proxy.Credential, probe proxy.Probe) proxy.ProbeResult {
		identity, err := proxy.Verify(w.server.Secret, credential.Username, credential.Password, w.clock)
		if err != nil {
			t.Errorf("probe credential rejected: %v", err)
		}
		seenUsers = append(seenUsers, identity.UserID)
		if node.Host == "sh1.example.net" {
			return proxy.ProbeResult{Status: proxy.ProbeUnlocked, Millis: 120}
		}
		return proxy.ProbeResult{Status: proxy.ProbeBlocked, Millis: 300}
	}

	prober.RunOnce(context.Background())
	_, body := w.call("GET", "/v1/status", "", nil)

	nodes := nodesOf(t, body, "bilibili")
	if len(nodes) != 2 {
		t.Fatalf("nodes %v", nodes)
	}
	if nodes[0]["node"] != "线路 1" || nodes[0]["status"] != proxy.ProbeUnlocked || nodes[0]["millis"].(float64) != 120 {
		t.Fatalf("first node %v", nodes[0])
	}
	if nodes[1]["node"] != "线路 2" || nodes[1]["status"] != proxy.ProbeBlocked {
		t.Fatalf("second node %v", nodes[1])
	}
	if int64(nodes[0]["checked_at"].(float64)) != w.clock.Unix() {
		t.Fatalf("checked_at %v", nodes[0]["checked_at"])
	}
	if len(seenUsers) != 2 || seenUsers[0] != proxy.ProbeUserID {
		t.Fatalf("probe ran as %v", seenUsers)
	}
	if got := nodesOf(t, body, "qq")[0]["status"]; got != StatusUntested {
		t.Fatalf("qq %v, want untested", got)
	}
}

func TestStatusNeverExposesNodeAddressesOrCredentials(t *testing.T) {
	w := newWorld(t)
	prober := withProbes(w)
	prober.Fetch = func(context.Context, proxy.Node, proxy.Credential, proxy.Probe) proxy.ProbeResult {
		return proxy.ProbeResult{Status: proxy.ProbeUnlocked}
	}

	before, _ := w.call("GET", "/v1/status", "", nil)
	prober.RunOnce(context.Background())
	recorder, _ := w.call("GET", "/v1/status", "", nil)

	for _, secret := range []string{testSecret, "probe.member", ":443", "example.net"} {
		if strings.Contains(before.Body.String(), secret) {
			t.Fatalf("status before any probe leaks %q: %s", secret, before.Body)
		}
		if strings.Contains(recorder.Body.String(), secret) {
			t.Fatalf("status leaks %q: %s", secret, recorder.Body)
		}
	}
}

func fixedResult(status string) func(context.Context, proxy.Node, proxy.Credential, proxy.Probe) proxy.ProbeResult {
	return func(context.Context, proxy.Node, proxy.Credential, proxy.Probe) proxy.ProbeResult {
		return proxy.ProbeResult{Status: status, Millis: 100}
	}
}

func TestStatusReportsTheShareOfUnlockedProbesOverSevenDays(t *testing.T) {
	w := newWorld(t)
	prober := withProbes(w)
	for _, status := range []string{proxy.ProbeUnlocked, proxy.ProbeUnlocked, proxy.ProbeBlocked, proxy.ProbeUnlocked} {
		prober.Fetch = fixedResult(status)
		prober.RunOnce(context.Background())
		w.clock = w.clock.Add(5 * time.Minute)
	}

	_, body := w.call("GET", "/v1/status", "", nil)

	node := nodesOf(t, body, "bilibili")[0]
	if node["uptime_7d"].(float64) != 0.75 || node["probes_7d"].(float64) != 4 {
		t.Fatalf("node %v, want uptime 0.75 over 4 probes", node)
	}
}

func TestUptimeIgnoresProbesOlderThanSevenDays(t *testing.T) {
	w := newWorld(t)
	prober := withProbes(w)
	prober.Fetch = fixedResult(proxy.ProbeBlocked)
	prober.RunOnce(context.Background())
	w.clock = w.clock.Add(8 * 24 * time.Hour)
	prober.Fetch = fixedResult(proxy.ProbeUnlocked)
	prober.RunOnce(context.Background())

	_, body := w.call("GET", "/v1/status", "", nil)

	node := nodesOf(t, body, "bilibili")[0]
	if node["uptime_7d"].(float64) != 1 || node["probes_7d"].(float64) != 1 {
		t.Fatalf("node %v, want uptime 1 over 1 probe", node)
	}
}

func TestStatusSurvivesARestartBecauseProbesAreStored(t *testing.T) {
	w := newWorld(t)
	prober := withProbes(w)
	prober.Fetch = fixedResult(proxy.ProbeUnlocked)
	prober.RunOnce(context.Background())

	w.server.Board = NewStatusBoard(w.server.Store)
	_, body := w.call("GET", "/v1/status", "", nil)

	if got := nodesOf(t, body, "bilibili")[0]["status"]; got != proxy.ProbeUnlocked {
		t.Fatalf("after restart status %v, want unlocked", got)
	}
}

func resultByHost(statuses map[string]string) func(context.Context, proxy.Node, proxy.Credential, proxy.Probe) proxy.ProbeResult {
	return func(_ context.Context, node proxy.Node, _ proxy.Credential, _ proxy.Probe) proxy.ProbeResult {
		return proxy.ProbeResult{Status: statuses[node.Host], Millis: 100}
	}
}

func (w *world) credentialNodeHosts(session string) []string {
	w.t.Helper()
	recorder, body := w.call("POST", "/v1/credentials", session, nil)
	if recorder.Code != http.StatusOK {
		w.t.Fatalf("credentials status %d: %s", recorder.Code, recorder.Body)
	}
	var hosts []string
	for _, node := range body["nodes"].([]any) {
		hosts = append(hosts, node.(map[string]any)["host"].(string))
	}
	return hosts
}

func TestANodeWhoseRecentProbesAllFailedToConnectIsLeftOutOfCredentials(t *testing.T) {
	w := newWorld(t)
	prober := withProbes(w)
	prober.Fetch = resultByHost(map[string]string{"sh1.example.net": proxy.ProbeError, "gz1.example.net": proxy.ProbeBlocked})
	prober.RunOnce(context.Background())

	hosts := w.credentialNodeHosts(w.signIn())

	if len(hosts) != 1 || hosts[0] != "gz1.example.net" {
		t.Fatalf("nodes %v, want only gz1: sh1 cannot be reached, and blocked is not a node failure", hosts)
	}
}

func TestANodeWithOneRecentAnswerIsStillHandedOut(t *testing.T) {
	w := newWorld(t)
	prober := withProbes(w)
	prober.Fetch = resultByHost(map[string]string{"sh1.example.net": proxy.ProbeUnlocked, "gz1.example.net": proxy.ProbeUnlocked})
	prober.RunOnce(context.Background())
	w.clock = w.clock.Add(5 * time.Minute)
	prober.Fetch = resultByHost(map[string]string{"sh1.example.net": proxy.ProbeError, "gz1.example.net": proxy.ProbeUnlocked})
	prober.RunOnce(context.Background())

	hosts := w.credentialNodeHosts(w.signIn())

	if len(hosts) != 2 {
		t.Fatalf("nodes %v, want both: one failed probe is not enough", hosts)
	}
}

func TestOldFailuresDoNotHoldANodeBack(t *testing.T) {
	w := newWorld(t)
	prober := withProbes(w)
	prober.Fetch = resultByHost(map[string]string{"sh1.example.net": proxy.ProbeError, "gz1.example.net": proxy.ProbeUnlocked})
	prober.RunOnce(context.Background())
	w.clock = w.clock.Add(NodeFailureWindow + time.Minute)

	hosts := w.credentialNodeHosts(w.signIn())

	if len(hosts) != 2 {
		t.Fatalf("nodes %v, want both: the failure is outside the window", hosts)
	}
}

func TestWhenEveryNodeIsFailingTheFullListIsHandedOut(t *testing.T) {
	w := newWorld(t)
	prober := withProbes(w)
	prober.Fetch = resultByHost(map[string]string{"sh1.example.net": proxy.ProbeError, "gz1.example.net": proxy.ProbeError})
	prober.RunOnce(context.Background())

	hosts := w.credentialNodeHosts(w.signIn())

	if len(hosts) != 2 {
		t.Fatalf("nodes %v, want both: a probe fault must not lock everyone out", hosts)
	}
}

func TestAProbeRoundDeletesRowsOlderThanTheRetention(t *testing.T) {
	w := newWorld(t)
	prober := withProbes(w)
	prober.Fetch = fixedResult(proxy.ProbeUnlocked)
	prober.RunOnce(context.Background())
	w.clock = w.clock.Add(ProbeRetention - time.Hour)
	prober.RunOnce(context.Background())
	w.clock = w.clock.Add(2 * time.Hour)

	prober.RunOnce(context.Background())

	_, kept, err := w.server.Store.ProbeCounts("bilibili", "sh1.example.net", proxy.ProbeUnlocked, time.Unix(0, 0))
	if err != nil || kept != 2 {
		t.Fatalf("%d rows kept (err %v), want 2: the first is past the retention", kept, err)
	}
}

func TestAServiceWithNoProbesYetHasNoUptimeFigure(t *testing.T) {
	w := newWorld(t)
	withProbes(w)

	_, body := w.call("GET", "/v1/status", "", nil)

	if _, present := nodesOf(t, body, "bilibili")[0]["uptime_7d"]; present {
		t.Fatal("uptime shown with no probes behind it")
	}
}

func TestStatusPageIsServedAsHTML(t *testing.T) {
	w := newWorld(t)

	recorder, _ := w.call("GET", "/status", "", nil)

	if recorder.Code != http.StatusOK || !strings.HasPrefix(recorder.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("status %d type %q", recorder.Code, recorder.Header().Get("Content-Type"))
	}
	if !strings.Contains(recorder.Body.String(), "/v1/status") {
		t.Fatal("page does not load the status data")
	}
}

func TestASecondCodeRequestWithinAMinuteIsRefused(t *testing.T) {
	w := newWorld(t)
	w.requestCode()
	w.clock = w.clock.Add(59 * time.Second)

	recorder, body := w.call("POST", "/v1/auth/code", "", map[string]string{"email": email})

	if recorder.Code != http.StatusTooManyRequests || body["error"] != "too_many_requests" {
		t.Fatalf("status %d body %v", recorder.Code, body)
	}
	if len(w.mailer.sent) != 1 {
		t.Fatalf("%d mails sent, want 1", len(w.mailer.sent))
	}
}

func TestACodeCanBeRequestedAgainAfterAMinute(t *testing.T) {
	w := newWorld(t)
	w.requestCode()
	w.clock = w.clock.Add(61 * time.Second)

	recorder, _ := w.call("POST", "/v1/auth/code", "", map[string]string{"email": email})

	if recorder.Code != http.StatusNoContent {
		t.Fatalf("status %d, want 204", recorder.Code)
	}
}

func (w *world) requestCodeFor(address string) int {
	recorder, _ := w.call("POST", "/v1/auth/code", "", map[string]string{"email": address})
	return recorder.Code
}

func TestOneNetworkAddressCannotRequestCodesForManyEmails(t *testing.T) {
	w := newWorld(t)
	w.remoteAddr = "203.0.113.9:40000"
	for i := 0; i < CodeRequestsPerNetworkAddress; i++ {
		if status := w.requestCodeFor(fmt.Sprintf("user%d@example.com", i)); status != http.StatusNoContent {
			t.Fatalf("request %d status %d, want 204", i, status)
		}
	}

	status := w.requestCodeFor("onemore@example.com")

	if status != http.StatusTooManyRequests {
		t.Fatalf("status %d, want 429", status)
	}
	if len(w.mailer.sent) != CodeRequestsPerNetworkAddress {
		t.Fatalf("%d mails sent, want %d", len(w.mailer.sent), CodeRequestsPerNetworkAddress)
	}
}

func TestTheNetworkAddressLimitIgnoresThePortAndOtherAddresses(t *testing.T) {
	w := newWorld(t)
	w.remoteAddr = "203.0.113.9:40000"
	for i := 0; i < CodeRequestsPerNetworkAddress; i++ {
		w.requestCodeFor(fmt.Sprintf("user%d@example.com", i))
	}

	w.remoteAddr = "203.0.113.9:40001"
	samePlace := w.requestCodeFor("a@example.com")
	w.remoteAddr = "198.51.100.7:40000"
	elsewhere := w.requestCodeFor("b@example.com")

	if samePlace != http.StatusTooManyRequests || elsewhere != http.StatusNoContent {
		t.Fatalf("same address %d, other address %d; want 429 and 204", samePlace, elsewhere)
	}
}

func TestTheNetworkAddressLimitLiftsAfterItsWindow(t *testing.T) {
	w := newWorld(t)
	w.remoteAddr = "203.0.113.9:40000"
	for i := 0; i < CodeRequestsPerNetworkAddress; i++ {
		w.requestCodeFor(fmt.Sprintf("user%d@example.com", i))
	}
	w.clock = w.clock.Add(CodeNetworkAddressWindow + time.Second)

	if status := w.requestCodeFor("later@example.com"); status != http.StatusNoContent {
		t.Fatalf("status %d, want 204", status)
	}
}

func TestACodeCanBeRequestedAgainExactlyAMinuteLater(t *testing.T) {
	w := newWorld(t)
	w.requestCode()
	w.clock = w.clock.Add(CodeRequestInterval)

	if status := w.requestCodeFor(email); status != http.StatusNoContent {
		t.Fatalf("status %d, want 204", status)
	}
}

func TestTheNetworkAddressLimitLiftsExactlyAtTheEndOfItsWindow(t *testing.T) {
	w := newWorld(t)
	w.remoteAddr = "203.0.113.9:40000"
	for i := 0; i < CodeRequestsPerNetworkAddress; i++ {
		w.requestCodeFor(fmt.Sprintf("user%d@example.com", i))
	}
	w.clock = w.clock.Add(CodeNetworkAddressWindow - time.Second)
	early := w.requestCodeFor("early@example.com")
	w.clock = w.clock.Add(time.Second)
	onTime := w.requestCodeFor("ontime@example.com")

	if early != http.StatusTooManyRequests || onTime != http.StatusNoContent {
		t.Fatalf("a second early %d, at the window's end %d; want 429 and 204", early, onTime)
	}
}

func TestARequestRefusedForItsEmailDoesNotCountAgainstTheCaller(t *testing.T) {
	w := newWorld(t)
	w.remoteAddr = "203.0.113.9:40000"
	for i := 0; i < CodeRequestsPerNetworkAddress; i++ {
		w.requestCodeFor(email)
	}

	for i := 1; i < CodeRequestsPerNetworkAddress; i++ {
		if status := w.requestCodeFor(fmt.Sprintf("user%d@example.com", i)); status != http.StatusNoContent {
			t.Fatalf("request %d status %d, want 204: only the first request for %s was sent", i, status, email)
		}
	}
}

func TestTheCodeRequestLimitIsPerAddress(t *testing.T) {
	w := newWorld(t)
	w.requestCode()

	recorder, _ := w.call("POST", "/v1/auth/code", "", map[string]string{"email": "grace@example.com"})

	if recorder.Code != http.StatusNoContent {
		t.Fatalf("status %d, want 204", recorder.Code)
	}
}
