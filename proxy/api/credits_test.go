package api

import (
	"context"
	"testing"
	"time"

	"guitu/proxy"
)

const oneDay = 24 * time.Hour

// probeFor runs probe rounds half an hour apart, starting now, with a fixed result per node.
func (w *world) probeFor(prober *Prober, rounds int, statuses map[string]string) {
	prober.Fetch = resultByHost(statuses)
	for i := 0; i < rounds; i++ {
		prober.RunOnce(context.Background())
		w.clock = w.clock.Add(30 * time.Minute)
	}
}

// startNextDay moves the clock just past midnight UTC and runs the round that judges the day before.
func (w *world) startNextDay(prober *Prober) {
	midnight := w.clock.UTC().Truncate(oneDay).Add(oneDay)
	w.clock = midnight.Add(10 * time.Minute)
	prober.Fetch = resultByHost(map[string]string{"sh1.example.net": proxy.ProbeUnlocked, "gz1.example.net": proxy.ProbeUnlocked})
	prober.RunOnce(context.Background())
}

func (w *world) memberSince(until time.Time) string {
	w.t.Helper()
	session := w.signIn()
	if err := w.server.Store.GrantMembership(email, until); err != nil {
		w.t.Fatal(err)
	}
	return session
}

var (
	bothDown = map[string]string{"sh1.example.net": proxy.ProbeBlocked, "gz1.example.net": proxy.ProbeError}
	bothUp   = map[string]string{"sh1.example.net": proxy.ProbeUnlocked, "gz1.example.net": proxy.ProbeUnlocked}
	oneDown  = map[string]string{"sh1.example.net": proxy.ProbeBlocked, "gz1.example.net": proxy.ProbeUnlocked}
)

func TestADayWhenAServiceWasDownOnEveryNodeGivesMembersOneMoreDay(t *testing.T) {
	w := newWorld(t)
	prober := withProbes(w)
	until := w.clock.Add(20 * oneDay)
	session := w.memberSince(until)
	w.probeFor(prober, MinProbesToJudgeADay, bothDown)

	w.startNextDay(prober)

	if _, got := w.memberUntil(session); !got.Equal(until.Add(oneDay)) {
		t.Fatalf("member until %v, want %v: one day of credit", got, until.Add(oneDay))
	}
	_, body := w.call("GET", "/v1/status", "", nil)
	credits := body["credits"].([]any)
	if len(credits) != 1 {
		t.Fatalf("credits %v, want one", credits)
	}
	credit := credits[0].(map[string]any)
	if credit["day"] != "2027-01-10" || credit["services"].([]any)[0] != "bilibili" {
		t.Fatalf("credit %v, want 2027-01-10 for bilibili", credit)
	}
}

func TestAnOutageDayIsCreditedOnceHoweverManyRoundsFollow(t *testing.T) {
	w := newWorld(t)
	prober := withProbes(w)
	until := w.clock.Add(20 * oneDay)
	session := w.memberSince(until)
	w.probeFor(prober, MinProbesToJudgeADay, bothDown)
	w.startNextDay(prober)

	w.probeFor(prober, 3, bothUp)

	if _, got := w.memberUntil(session); !got.Equal(until.Add(oneDay)) {
		t.Fatalf("member until %v, want %v: still one day", got, until.Add(oneDay))
	}
}

func TestAGoodDayGivesNoCredit(t *testing.T) {
	w := newWorld(t)
	prober := withProbes(w)
	until := w.clock.Add(20 * oneDay)
	session := w.memberSince(until)
	w.probeFor(prober, MinProbesToJudgeADay, bothUp)

	w.startNextDay(prober)

	_, body := w.call("GET", "/v1/status", "", nil)
	if _, got := w.memberUntil(session); !got.Equal(until) || len(body["credits"].([]any)) != 0 {
		t.Fatalf("member until %v credits %v, want no change", got, body["credits"])
	}
}

func TestOneBadNodeIsNotAnOutageWhileAnotherNodeWorked(t *testing.T) {
	w := newWorld(t)
	prober := withProbes(w)
	until := w.clock.Add(20 * oneDay)
	session := w.memberSince(until)
	w.probeFor(prober, MinProbesToJudgeADay, oneDown)

	w.startNextDay(prober)

	if _, got := w.memberUntil(session); !got.Equal(until) {
		t.Fatalf("member until %v, want %v: the other node carried the service", got, until)
	}
}

func TestTooFewProbesInADayAreNotEnoughToCallAnOutage(t *testing.T) {
	w := newWorld(t)
	prober := withProbes(w)
	until := w.clock.Add(20 * oneDay)
	session := w.memberSince(until)
	w.probeFor(prober, MinProbesToJudgeADay-1, bothDown)

	w.startNextDay(prober)

	if _, got := w.memberUntil(session); !got.Equal(until) {
		t.Fatalf("member until %v, want %v: not enough probes to judge", got, until)
	}
}

func TestTodayIsNotJudgedBeforeItEnds(t *testing.T) {
	w := newWorld(t)
	prober := withProbes(w)
	until := w.clock.Add(20 * oneDay)
	session := w.memberSince(until)

	w.probeFor(prober, MinProbesToJudgeADay, bothDown)

	if _, got := w.memberUntil(session); !got.Equal(until) {
		t.Fatalf("member until %v, want %v: the day is not over", got, until)
	}
}

func TestAMembershipThatEndedDuringTheOutageDayGetsNoCredit(t *testing.T) {
	w := newWorld(t)
	prober := withProbes(w)
	halfAnHourToday := w.clock.Add(30 * time.Minute)
	w.memberSince(halfAnHourToday)
	w.probeFor(prober, MinProbesToJudgeADay, bothDown)

	w.startNextDay(prober)

	if got := w.storedMemberUntil(); !got.Equal(halfAnHourToday) {
		t.Fatalf("member until %v, want %v unchanged: half an hour of membership is not a day lost", got, halfAnHourToday)
	}
}

func (w *world) storedMemberUntil() time.Time {
	w.t.Helper()
	var stored int64
	if err := w.server.Store.db.QueryRow(`SELECT member_until FROM users WHERE email = ?`, email).Scan(&stored); err != nil {
		w.t.Fatal(err)
	}
	return time.Unix(stored, 0)
}

func TestCreditGoesOnlyToThoseWhoWereMembersThatDay(t *testing.T) {
	w := newWorld(t)
	prober := withProbes(w)
	lapsed := w.clock.Add(-3 * oneDay)
	session := w.memberSince(lapsed)
	w.probeFor(prober, MinProbesToJudgeADay, bothDown)

	w.startNextDay(prober)

	_, body := w.call("GET", "/v1/me", session, nil)
	if body["plan"] != "free" {
		t.Fatalf("plan %v, want free: a lapsed membership is not revived by a credit", body["plan"])
	}
	var stored int64
	if err := w.server.Store.db.QueryRow(`SELECT member_until FROM users WHERE email = ?`, email).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored != lapsed.Unix() {
		t.Fatalf("member until %v, want %v unchanged", time.Unix(stored, 0), lapsed)
	}
}
