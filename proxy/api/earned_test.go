package api

import (
	"net/http"
	"testing"
	"time"
)

type earnedEntry struct {
	reason  string
	seconds float64
	at      float64
}

func (w *world) earned(session string) (total float64, entries []earnedEntry) {
	w.t.Helper()
	recorder, body := w.call("GET", "/v1/earned", session, nil)
	if recorder.Code != http.StatusOK {
		w.t.Fatalf("earned status %d: %s", recorder.Code, recorder.Body)
	}
	list, isList := body["entries"].([]any)
	if !isList {
		w.t.Fatalf("entries is not a list: %s", recorder.Body)
	}
	for _, raw := range list {
		entry := raw.(map[string]any)
		entries = append(entries, earnedEntry{entry["reason"].(string), entry["seconds"].(float64), entry["at"].(float64)})
	}
	return body["total_seconds"].(float64), entries
}

func TestTheListOfTimeEarnedNeedsASession(t *testing.T) {
	w := newWorld(t)

	recorder, _ := w.call("GET", "/v1/earned", "", nil)

	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("status %d, want 401", recorder.Code)
	}
}

func TestAnAccountThatEarnedNothingGetsAnEmptyList(t *testing.T) {
	w := newWorld(t)

	total, entries := w.earned(w.signIn())

	if total != 0 || len(entries) != 0 {
		t.Fatalf("total %v entries %v, want nothing", total, entries)
	}
}

func TestTimeEarnedIsListedNewestFirstWithWhatItWasFor(t *testing.T) {
	w := newWorld(t)
	provider := withAds(w)
	session := w.signIn()
	other := w.signUp("grace@example.com", "")

	reportedAt := w.clock
	w.report(session, false, bilibiliBlocked)
	w.clock = w.clock.Add(time.Hour)
	watchedAt := w.clock
	w.adWatched(provider, w.startAd(session))
	total, entries := w.earned(session)
	otherTotal, otherEntries := w.earned(other)

	want := []earnedEntry{
		{"ad", (AdReward).Seconds(), float64(watchedAt.Unix())},
		{"report", (ReportReward).Seconds(), float64(reportedAt.Unix())},
	}
	if len(entries) != 2 || entries[0] != want[0] || entries[1] != want[1] {
		t.Fatalf("entries %v, want %v", entries, want)
	}
	if total != (AdReward + ReportReward).Seconds() {
		t.Fatalf("total %v, want 40 minutes", total)
	}
	if otherTotal != 0 || len(otherEntries) != 0 {
		t.Fatalf("another account sees total %v entries %v", otherTotal, otherEntries)
	}
}

func TestOnlyTheNewestEntriesAreListedButTheTotalCountsThemAll(t *testing.T) {
	w := newWorld(t)
	session := w.signIn()
	days := EarnedListLimit + 1

	for day := 0; day < days; day++ {
		w.report(session, false, bilibiliBlocked)
		w.clock = w.clock.Add(oneDay)
	}
	total, entries := w.earned(session)

	if len(entries) != EarnedListLimit {
		t.Fatalf("%d entries listed, want %d", len(entries), EarnedListLimit)
	}
	if newest := float64(w.clock.Add(-oneDay).Unix()); entries[0].at != newest {
		t.Fatalf("first entry at %v, want the newest at %v", entries[0].at, newest)
	}
	if want := float64(days) * ReportReward.Seconds(); total != want {
		t.Fatalf("total %v, want %v", total, want)
	}
}
