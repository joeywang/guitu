package api

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

type reported struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	Millis int64  `json:"millis"`
}

func (w *world) report(session string, viaNode bool, results ...reported) (int, map[string]any) {
	recorder, body := w.call("POST", "/v1/reports", session, map[string]any{"via_node": viaNode, "results": results})
	return recorder.Code, body
}

// reportTotals reads the public totals for bilibili: reports on the direct connection, how many of those were blocked,
// reports through a node, and how many of those were unlocked.
func (w *world) reportTotals() (direct, directBlocked, viaNode, viaNodeUnlocked float64) {
	w.t.Helper()
	_, body := w.call("GET", "/v1/status", "", nil)
	for _, entry := range body["reports"].([]any) {
		service := entry.(map[string]any)
		if service["service_id"] == "bilibili" {
			return service["direct"].(float64), service["direct_blocked"].(float64),
				service["via_node"].(float64), service["via_node_unlocked"].(float64)
		}
	}
	return 0, 0, 0, 0
}

var bilibiliBlocked = reported{ID: "bilibili", Status: "blocked", Millis: 300}

func TestReportingNeedsASession(t *testing.T) {
	w := newWorld(t)

	offer, _ := w.call("GET", "/v1/reports", "", nil)
	status, _ := w.report("", false, bilibiliBlocked)

	if offer.Code != http.StatusUnauthorized || status != http.StatusUnauthorized {
		t.Fatalf("offer %d report %d, want 401 for both", offer.Code, status)
	}
}

func TestAReportIsOfferedOnceADayForTenMinutes(t *testing.T) {
	w := newWorld(t)
	session := w.signIn()

	_, before := w.call("GET", "/v1/reports", session, nil)
	w.report(session, false, bilibiliBlocked)
	_, after := w.call("GET", "/v1/reports", session, nil)
	w.clock = w.clock.Add(oneDay)
	_, nextDay := w.call("GET", "/v1/reports", session, nil)

	if before["available"] != true || before["reward_minutes"].(float64) != 10 {
		t.Fatalf("offer before %v", before)
	}
	if after["available"] != false || nextDay["available"] != true {
		t.Fatalf("after %v, next day %v, want not available then available", after, nextDay)
	}
}

func TestAReportJoinsThePublicTotalsAndEarnsTenMinutes(t *testing.T) {
	w := newWorld(t)
	session := w.signIn()

	status, body := w.report(session, false, bilibiliBlocked)

	if status != http.StatusOK || body["stored"] != true || body["reward_minutes"].(float64) != 10 {
		t.Fatalf("status %d body %v", status, body)
	}
	if plan, until := w.memberUntil(session); plan != "member" || !until.Equal(w.clock.Add(10*time.Minute)) {
		t.Fatalf("%q until %v, want member for 10 minutes", plan, until)
	}
	if direct, blocked, viaNode, _ := w.reportTotals(); direct != 1 || blocked != 1 || viaNode != 0 {
		t.Fatalf("direct %v blocked %v via node %v, want 1, 1 and 0", direct, blocked, viaNode)
	}
}

func TestASecondReportTheSameDayIsNeitherStoredNorRewarded(t *testing.T) {
	w := newWorld(t)
	session := w.signIn()
	w.report(session, false, bilibiliBlocked)

	status, body := w.report(session, true, reported{ID: "bilibili", Status: "unlocked", Millis: 200})

	if status != http.StatusOK || body["stored"] != false {
		t.Fatalf("status %d body %v, want 200 and not stored", status, body)
	}
	if _, until := w.memberUntil(session); !until.Equal(w.clock.Add(10 * time.Minute)) {
		t.Fatalf("member until %v, want still 10 minutes", until)
	}
	if direct, _, viaNode, _ := w.reportTotals(); direct != 1 || viaNode != 0 {
		t.Fatalf("direct %v via node %v, want 1 and 0", direct, viaNode)
	}
}

func TestTotalsKeepDirectAndNodeResultsApartAcrossUsers(t *testing.T) {
	w := newWorld(t)
	w.report(w.signUp("ada@example.com", ""), false, bilibiliBlocked)
	w.report(w.signUp("bob@example.com", ""), false, reported{ID: "bilibili", Status: "unlocked", Millis: 90})
	w.report(w.signUp("cy@example.com", ""), true, reported{ID: "bilibili", Status: "unlocked", Millis: 400})
	w.report(w.signUp("di@example.com", ""), true, reported{ID: "bilibili", Status: "blocked", Millis: 400})

	direct, directBlocked, viaNode, viaNodeUnlocked := w.reportTotals()

	if direct != 2 || directBlocked != 1 || viaNode != 2 || viaNodeUnlocked != 1 {
		t.Fatalf("direct %v (%v blocked), via node %v (%v unlocked), want 2 (1) and 2 (1)", direct, directBlocked, viaNode, viaNodeUnlocked)
	}
}

func TestReportsOlderThanSevenDaysLeaveTheTotals(t *testing.T) {
	w := newWorld(t)
	w.report(w.signIn(), false, bilibiliBlocked)

	w.clock = w.clock.Add(7*oneDay + time.Minute)

	if direct, _, _, _ := w.reportTotals(); direct != 0 {
		t.Fatalf("direct %v, want 0", direct)
	}
}

func TestAReportWithNothingUsableIsRefusedAndEarnsNothing(t *testing.T) {
	w := newWorld(t)
	session := w.signIn()

	unknownService, body := w.report(session, false, reported{ID: "netflix", Status: "blocked", Millis: 10})
	untested, _ := w.report(session, false, reported{ID: "bilibili", Status: "untested"})
	madeUpStatus, _ := w.report(session, false, reported{ID: "bilibili", Status: "amazing", Millis: 10})
	empty, _ := w.report(session, false)

	for name, status := range map[string]int{"unknown service": unknownService, "untested": untested, "made up status": madeUpStatus, "empty": empty} {
		if status != http.StatusBadRequest {
			t.Fatalf("%s: status %d, want 400", name, status)
		}
	}
	if plan, _ := w.memberUntil(session); body["error"] != "invalid_report" || plan != "free" {
		t.Fatalf("error %v plan %q, want invalid_report and free", body["error"], plan)
	}
}

func TestOnlyTheUsablePartOfAMixedReportIsStored(t *testing.T) {
	w := newWorld(t)
	session := w.signIn()

	status, body := w.report(session, false, bilibiliBlocked,
		reported{ID: "netflix", Status: "blocked", Millis: 10},
		reported{ID: "bilibili", Status: "unlocked", Millis: 10})

	direct, blocked, _, _ := w.reportTotals()
	if status != http.StatusOK || body["stored"] != true || direct != 1 || blocked != 1 {
		t.Fatalf("status %d body %v, direct %v blocked %v, want stored with the first bilibili result only", status, body, direct, blocked)
	}
}

func TestAReportRewardIsWrittenToTheLedger(t *testing.T) {
	w := newWorld(t)
	session := w.signIn()

	w.report(session, false, bilibiliBlocked)

	_, body := w.call("GET", "/v1/referral", session, nil)
	if earned := body["earned_seconds"].(float64); earned != (10 * time.Minute).Seconds() {
		t.Fatalf("earned %v seconds, want 10 minutes", earned)
	}
}

func TestTheStatusPageHasAPlaceForUserReports(t *testing.T) {
	w := newWorld(t)

	page, _ := w.call("GET", "/status", "", nil)

	if !strings.Contains(page.Body.String(), `id="reports"`) {
		t.Fatal("the status page has no reports section")
	}
}
