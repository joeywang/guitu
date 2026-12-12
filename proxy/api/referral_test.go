package api

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

const activationBytes = 500

func referralWorld(t *testing.T) *world {
	w := newWorld(t)
	w.server.ReferralActivationBytes = activationBytes
	return w
}

// signUp signs in as the address from a network address of its own, so the code request limit stays out of the way.
func (w *world) signUp(address, invite string) string {
	w.t.Helper()
	w.signUps++
	w.remoteAddr = fmt.Sprintf("10.0.%d.%d:4000", w.signUps/250, w.signUps%250)
	defer func() { w.remoteAddr = "" }()
	if recorder, _ := w.call("POST", "/v1/auth/code", "", map[string]string{"email": address}); recorder.Code != http.StatusNoContent {
		w.t.Fatalf("auth/code status %d: %s", recorder.Code, recorder.Body)
	}
	code := w.mailer.sent[len(w.mailer.sent)-1].code
	recorder, body := w.call("POST", "/v1/auth/verify", "", map[string]string{"email": address, "code": code, "invite": invite})
	if recorder.Code != http.StatusOK {
		w.t.Fatalf("auth/verify status %d: %s", recorder.Code, recorder.Body)
	}
	return body["session"].(string)
}

func (w *world) referral(session string) (code string, invited, rewarded float64) {
	w.t.Helper()
	recorder, body := w.call("GET", "/v1/referral", session, nil)
	if recorder.Code != http.StatusOK {
		w.t.Fatalf("referral status %d: %s", recorder.Code, recorder.Body)
	}
	return body["code"].(string), body["invited"].(float64), body["rewarded"].(float64)
}

func (w *world) inviteCode(session string) string {
	code, _, _ := w.referral(session)
	return code
}

func (w *world) used(session string, bytes int64) {
	w.t.Helper()
	_, account := w.call("GET", "/v1/me", session, nil)
	usage := map[string]int64{account["user_id"].(string): bytes}
	if recorder, _ := w.call("POST", "/v1/nodes/usage", testNodeToken, map[string]any{"usage": usage}); recorder.Code != http.StatusNoContent {
		w.t.Fatalf("nodes/usage status %d: %s", recorder.Code, recorder.Body)
	}
}

func TestTheInviteCodeNeedsASessionAndIsTheSameEachTime(t *testing.T) {
	w := referralWorld(t)
	ada := w.signUp("ada@example.com", "")
	bob := w.signUp("bob@example.com", "")

	signedOut, _ := w.call("GET", "/v1/referral", "", nil)
	_, body := w.call("GET", "/v1/referral", ada, nil)

	if signedOut.Code != http.StatusUnauthorized {
		t.Fatalf("signed out status %d, want 401", signedOut.Code)
	}
	if w.inviteCode(ada) == "" || w.inviteCode(ada) != w.inviteCode(ada) || w.inviteCode(ada) == w.inviteCode(bob) {
		t.Fatalf("codes %q and %q", w.inviteCode(ada), w.inviteCode(bob))
	}
	if body["reward_days"].(float64) != 7 {
		t.Fatalf("reward_days %v, want 7", body["reward_days"])
	}
}

func TestTheReferralAnswerCarriesAnInviteLinkOnThePublicAddress(t *testing.T) {
	w := referralWorld(t)
	w.server.PublicURL = "http://api.test"
	ada := w.signUp("ada@example.com", "")

	_, body := w.call("GET", "/v1/referral", ada, nil)

	if want := "http://api.test/i/" + w.inviteCode(ada); body["link"] != want {
		t.Fatalf("link %v, want %q", body["link"], want)
	}
}

func TestTheInvitePageShowsTheCodeAndTheOfferButNotWhoInvited(t *testing.T) {
	w := referralWorld(t)
	code := w.inviteCode(w.signUp("ada@example.com", ""))

	page, _ := w.call("GET", "/i/"+strings.ToLower(code), "", nil)

	body := page.Body.String()
	if page.Code != http.StatusOK || !strings.Contains(body, code) || !strings.Contains(body, "7 天") {
		t.Fatalf("status %d, code or offer missing from the page", page.Code)
	}
	if strings.Contains(body, "ada@example.com") {
		t.Fatal("the page names the inviter")
	}
}

func TestTheInvitePageForAMadeUpCodeIsNotFound(t *testing.T) {
	w := referralWorld(t)
	code := w.inviteCode(w.signUp("ada@example.com", ""))

	page, _ := w.call("GET", "/i/"+code+"X", "", nil)

	if page.Code != http.StatusNotFound {
		t.Fatalf("status %d, want 404", page.Code)
	}
}

func TestAFriendWhoSignsUpWithTheCodeIsCountedButNobodyIsRewardedYet(t *testing.T) {
	w := referralWorld(t)
	ada := w.signUp("ada@example.com", "")

	bob := w.signUp("bob@example.com", w.inviteCode(ada))

	if _, invited, rewarded := w.referral(ada); invited != 1 || rewarded != 0 {
		t.Fatalf("invited %v rewarded %v, want 1 and 0", invited, rewarded)
	}
	if plan, _ := w.memberUntil(ada); plan != "free" {
		t.Fatalf("inviter plan %q, want free", plan)
	}
	if plan, _ := w.memberUntil(bob); plan != "free" {
		t.Fatalf("friend plan %q, want free", plan)
	}
}

func TestOnceTheFriendHasUsedEnoughBothGetSevenDays(t *testing.T) {
	w := referralWorld(t)
	ada := w.signUp("ada@example.com", "")
	bob := w.signUp("bob@example.com", w.inviteCode(ada))

	w.used(bob, activationBytes)

	want := w.clock.Add(7 * oneDay)
	for name, session := range map[string]string{"inviter": ada, "friend": bob} {
		if plan, until := w.memberUntil(session); plan != "member" || !until.Equal(want) {
			t.Fatalf("%s is %q until %v, want member until %v", name, plan, until, want)
		}
	}
	if _, invited, rewarded := w.referral(ada); invited != 1 || rewarded != 1 {
		t.Fatalf("invited %v rewarded %v, want 1 and 1", invited, rewarded)
	}
}

func TestUsageAddsUpAcrossReportsAndDaysToReachTheThreshold(t *testing.T) {
	w := referralWorld(t)
	ada := w.signUp("ada@example.com", "")
	bob := w.signUp("bob@example.com", w.inviteCode(ada))

	w.used(bob, activationBytes-1)
	planBefore, _ := w.memberUntil(ada)
	w.clock = w.clock.Add(oneDay)
	w.used(bob, 1)
	planAfter, _ := w.memberUntil(ada)

	if planBefore != "free" || planAfter != "member" {
		t.Fatalf("inviter was %q below the threshold and %q at it, want free then member", planBefore, planAfter)
	}
}

func TestTheRewardIsGivenOnceHoweverMuchTheFriendUsesAfterwards(t *testing.T) {
	w := referralWorld(t)
	ada := w.signUp("ada@example.com", "")
	bob := w.signUp("bob@example.com", w.inviteCode(ada))
	w.used(bob, activationBytes)
	_, first := w.memberUntil(ada)

	w.used(bob, activationBytes)
	w.used(bob, activationBytes)

	if _, until := w.memberUntil(ada); !until.Equal(first) {
		t.Fatalf("inviter member until %v, want unchanged %v", until, first)
	}
	if _, until := w.memberUntil(bob); !until.Equal(first) {
		t.Fatalf("friend member until %v, want unchanged %v", until, first)
	}
}

func TestTheRewardIsAddedToTheEndOfAnExistingMembership(t *testing.T) {
	w := referralWorld(t)
	ada := w.signUp("ada@example.com", "")
	paidUntil := w.clock.Add(30 * oneDay)
	if err := w.server.Store.GrantMembership("ada@example.com", paidUntil); err != nil {
		t.Fatal(err)
	}
	bob := w.signUp("bob@example.com", w.inviteCode(ada))

	w.used(bob, activationBytes)

	if _, until := w.memberUntil(ada); !until.Equal(paidUntil.Add(7 * oneDay)) {
		t.Fatalf("inviter member until %v, want %v", until, paidUntil.Add(7*oneDay))
	}
}

func TestAnAccountThatAlreadyExistsCannotBeInvited(t *testing.T) {
	w := referralWorld(t)
	ada := w.signUp("ada@example.com", "")
	w.signUp("bob@example.com", "")
	w.clock = w.clock.Add(2 * CodeRequestInterval)

	bob := w.signUp("bob@example.com", w.inviteCode(ada))
	w.used(bob, activationBytes)

	if _, invited, _ := w.referral(ada); invited != 0 {
		t.Fatalf("invited %v, want 0", invited)
	}
	if plan, _ := w.memberUntil(bob); plan != "free" {
		t.Fatalf("plan %q, want free", plan)
	}
}

func TestAWrongInviteCodeStillSignsInAndInvitesNobody(t *testing.T) {
	w := referralWorld(t)
	ada := w.signUp("ada@example.com", "")
	tampered := w.inviteCode(ada) + "X"

	bob := w.signUp("bob@example.com", tampered)
	w.used(bob, activationBytes)

	if _, invited, _ := w.referral(ada); invited != 0 {
		t.Fatalf("invited %v, want 0", invited)
	}
	if plan, _ := w.memberUntil(bob); plan != "free" {
		t.Fatalf("plan %q, want free", plan)
	}
}

func TestAfterTenRewardsInThirtyDaysTheInviterEarnsNoMoreButTheFriendStillDoes(t *testing.T) {
	w := referralWorld(t)
	ada := w.signUp("ada@example.com", "")
	code := w.inviteCode(ada)
	for friend := 1; friend <= 10; friend++ {
		w.used(w.signUp(fmt.Sprintf("friend%d@example.com", friend), code), activationBytes)
	}
	_, afterTen := w.memberUntil(ada)

	eleventh := w.signUp("friend11@example.com", code)
	w.used(eleventh, activationBytes)

	if want := w.clock.Add(70 * oneDay); !afterTen.Equal(want) {
		t.Fatalf("after ten friends the inviter is a member until %v, want %v", afterTen, want)
	}
	if _, until := w.memberUntil(ada); !until.Equal(afterTen) {
		t.Fatalf("after the eleventh the inviter is a member until %v, want unchanged %v", until, afterTen)
	}
	if plan, until := w.memberUntil(eleventh); plan != "member" || !until.Equal(w.clock.Add(7*oneDay)) {
		t.Fatalf("eleventh friend is %q until %v, want member for 7 days", plan, until)
	}
	if _, invited, rewarded := w.referral(ada); invited != 11 || rewarded != 10 {
		t.Fatalf("invited %v rewarded %v, want 11 and 10", invited, rewarded)
	}
}

func TestTheInviterEarnsAgainOnceThirtyDaysHavePassed(t *testing.T) {
	w := referralWorld(t)
	ada := w.signUp("ada@example.com", "")
	code := w.inviteCode(ada)
	for friend := 1; friend <= 10; friend++ {
		w.used(w.signUp(fmt.Sprintf("friend%d@example.com", friend), code), activationBytes)
	}
	_, afterTen := w.memberUntil(ada)
	w.clock = w.clock.Add(30*oneDay + time.Minute)

	w.used(w.signUp("later@example.com", code), activationBytes)
	ada = w.signUp("ada@example.com", "")

	if _, until := w.memberUntil(ada); !until.Equal(afterTen.Add(7 * oneDay)) {
		t.Fatalf("inviter member until %v, want %v", until, afterTen.Add(7*oneDay))
	}
}

func TestEveryRewardIsWrittenToTheLedger(t *testing.T) {
	w := referralWorld(t)
	ada := w.signUp("ada@example.com", "")
	bob := w.signUp("bob@example.com", w.inviteCode(ada))

	w.used(bob, activationBytes)
	w.used(bob, activationBytes)

	for name, session := range map[string]string{"inviter": ada, "friend": bob} {
		_, body := w.call("GET", "/v1/referral", session, nil)
		if earned := body["earned_seconds"].(float64); earned != (7 * oneDay).Seconds() {
			t.Fatalf("%s earned %v seconds, want 7 days", name, earned)
		}
	}
}
