package api

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

const adSecret = "ad-secret"

func withAds(w *world) *FakeAdProvider {
	provider := &FakeAdProvider{Secret: []byte(adSecret), BaseURL: "http://api.test"}
	w.server.Ads = provider
	return provider
}

func (w *world) adOffer(session string) (available bool, leftToday float64) {
	w.t.Helper()
	recorder, body := w.call("GET", "/v1/ads", session, nil)
	if recorder.Code != http.StatusOK {
		w.t.Fatalf("ads status %d: %s", recorder.Code, recorder.Body)
	}
	return body["available"].(bool), body["left_today"].(float64)
}

func (w *world) startAd(session string) string {
	w.t.Helper()
	recorder, body := w.call("POST", "/v1/ads/start", session, nil)
	if recorder.Code != http.StatusOK {
		w.t.Fatalf("ads/start status %d: %s", recorder.Code, recorder.Body)
	}
	watch, err := url.Parse(body["url"].(string))
	if err != nil {
		w.t.Fatal(err)
	}
	return watch.Query().Get("view")
}

func (w *world) adCallback(body, signature string) int {
	request := httptest.NewRequest("POST", "/v1/ads/callback", bytes.NewBufferString(body))
	request.Header.Set(FakeSignatureHeader, signature)
	recorder := httptest.NewRecorder()
	w.server.ServeHTTP(recorder, request)
	return recorder.Code
}

func (w *world) adWatched(provider *FakeAdProvider, view string) int {
	body := `{"view":"` + view + `","status":"completed"}`
	return w.adCallback(body, provider.Sign([]byte(body)))
}

func TestAdsAreNotOfferedWhenNoProviderIsConfigured(t *testing.T) {
	w := newWorld(t)
	session := w.signIn()

	available, _ := w.adOffer(session)
	start, body := w.call("POST", "/v1/ads/start", session, nil)

	if available || start.Code != http.StatusServiceUnavailable || body["error"] != "ads_unavailable" {
		t.Fatalf("available %v, start status %d body %v", available, start.Code, body)
	}
}

func TestAFreeAccountIsOfferedFourAdsADayForThirtyMinutesEach(t *testing.T) {
	w := newWorld(t)
	withAds(w)
	session := w.signIn()

	signedOut, _ := w.call("GET", "/v1/ads", "", nil)
	_, body := w.call("GET", "/v1/ads", session, nil)

	if signedOut.Code != http.StatusUnauthorized {
		t.Fatalf("signed out status %d, want 401", signedOut.Code)
	}
	if body["available"] != true || body["left_today"].(float64) != 4 || body["reward_minutes"].(float64) != 30 {
		t.Fatalf("offer %v", body)
	}
}

func TestStartingAnAdAloneEarnsNothing(t *testing.T) {
	w := newWorld(t)
	withAds(w)
	session := w.signIn()

	view := w.startAd(session)

	if plan, _ := w.memberUntil(session); view == "" || plan != "free" {
		t.Fatalf("view %q plan %q, want a view and free", view, plan)
	}
	if _, left := w.adOffer(session); left != 4 {
		t.Fatalf("left today %v, want 4", left)
	}
}

func TestAnAdWatchedToTheEndGivesThirtyMinutes(t *testing.T) {
	w := newWorld(t)
	provider := withAds(w)
	session := w.signIn()

	status := w.adWatched(provider, w.startAd(session))

	plan, until := w.memberUntil(session)
	if status != http.StatusNoContent || plan != "member" || !until.Equal(w.clock.Add(30*time.Minute)) {
		t.Fatalf("status %d, %q until %v, want 204 and member for 30 minutes", status, plan, until)
	}
	if _, left := w.adOffer(session); left != 3 {
		t.Fatalf("left today %v, want 3", left)
	}
}

func TestTheSameViewReportedTwiceIsRewardedOnce(t *testing.T) {
	w := newWorld(t)
	provider := withAds(w)
	session := w.signIn()
	view := w.startAd(session)
	w.adWatched(provider, view)

	second := w.adWatched(provider, view)

	_, until := w.memberUntil(session)
	if second != http.StatusNoContent || !until.Equal(w.clock.Add(30*time.Minute)) {
		t.Fatalf("second status %d, member until %v, want 204 and still 30 minutes", second, until)
	}
	if _, left := w.adOffer(session); left != 3 {
		t.Fatalf("left today %v, want 3", left)
	}
}

func TestASecondAdIsOfferedWhileOnEarnedTimeAndAddsToItsEnd(t *testing.T) {
	w := newWorld(t)
	provider := withAds(w)
	session := w.signIn()
	w.adWatched(provider, w.startAd(session))

	available, _ := w.adOffer(session)
	w.adWatched(provider, w.startAd(session))

	if _, until := w.memberUntil(session); !available || !until.Equal(w.clock.Add(60*time.Minute)) {
		t.Fatalf("available %v, member until %v, want offered and 60 minutes", available, until)
	}
}

func TestTheFifthAdInADayIsRefusedAndTheCountStartsAgainTheNextDay(t *testing.T) {
	w := newWorld(t)
	provider := withAds(w)
	session := w.signIn()
	for view := 0; view < 4; view++ {
		w.adWatched(provider, w.startAd(session))
	}

	availableToday, leftToday := w.adOffer(session)
	fifth, body := w.call("POST", "/v1/ads/start", session, nil)
	w.clock = w.clock.Add(oneDay)
	availableTomorrow, leftTomorrow := w.adOffer(session)

	if availableToday || leftToday != 0 || fifth.Code != http.StatusTooManyRequests || body["error"] != "ad_limit_reached" {
		t.Fatalf("today: available %v left %v, start status %d body %v", availableToday, leftToday, fifth.Code, body)
	}
	if !availableTomorrow || leftTomorrow != 4 {
		t.Fatalf("tomorrow: available %v left %v, want offered and 4", availableTomorrow, leftTomorrow)
	}
}

func TestViewsStartedBeforeTheLimitWasReachedDoNotGetAroundIt(t *testing.T) {
	w := newWorld(t)
	provider := withAds(w)
	session := w.signIn()
	views := make([]string, 5)
	for index := range views {
		views[index] = w.startAd(session)
	}
	for _, view := range views[:4] {
		w.adWatched(provider, view)
	}

	fifth := w.adWatched(provider, views[4])

	if _, until := w.memberUntil(session); fifth != http.StatusConflict || !until.Equal(w.clock.Add(120*time.Minute)) {
		t.Fatalf("fifth status %d, member until %v, want 409 and 120 minutes", fifth, until)
	}
}

func TestAMemberWithMoreThanADayLeftIsNotOfferedAds(t *testing.T) {
	w := newWorld(t)
	withAds(w)
	session := w.signIn()
	if err := w.server.Store.GrantMembership(email, w.clock.Add(25*time.Hour)); err != nil {
		t.Fatal(err)
	}

	available, _ := w.adOffer(session)
	start, body := w.call("POST", "/v1/ads/start", session, nil)

	if available || start.Code != http.StatusConflict || body["error"] != "ads_not_offered" {
		t.Fatalf("available %v, start status %d body %v", available, start.Code, body)
	}
}

func TestACallbackWithAWrongSignatureEarnsNothing(t *testing.T) {
	w := newWorld(t)
	withAds(w)
	session := w.signIn()
	view := w.startAd(session)

	status := w.adCallback(`{"view":"`+view+`","status":"completed"}`, "not-the-signature")

	if plan, _ := w.memberUntil(session); status != http.StatusUnauthorized || plan != "free" {
		t.Fatalf("status %d plan %q, want 401 and free", status, plan)
	}
}

func TestAViewThatWasMadeUpAlteredOrLeftTooLongEarnsNothing(t *testing.T) {
	w := newWorld(t)
	provider := withAds(w)
	session := w.signIn()
	view := w.startAd(session)
	stale := w.startAd(session)

	madeUp := w.adWatched(provider, "1.9999999999.abc.def")
	altered := w.adWatched(provider, "2"+view[1:])
	skipped := w.adCallback(`{"view":"`+view+`","status":"skipped"}`, provider.Sign([]byte(`{"view":"`+view+`","status":"skipped"}`)))
	w.clock = w.clock.Add(AdViewLifetime + time.Second)
	tooLate := w.adWatched(provider, stale)

	if madeUp != http.StatusNotFound || altered != http.StatusNotFound || skipped != http.StatusNoContent || tooLate != http.StatusNotFound {
		t.Fatalf("made up %d altered %d skipped %d too late %d, want 404, 404, 204 and 404", madeUp, altered, skipped, tooLate)
	}
	if plan, _ := w.memberUntil(session); plan != "free" {
		t.Fatalf("plan %q, want free", plan)
	}
}

func TestAnAdRewardIsWrittenToTheLedger(t *testing.T) {
	w := newWorld(t)
	provider := withAds(w)
	session := w.signIn()

	w.adWatched(provider, w.startAd(session))

	_, body := w.call("GET", "/v1/referral", session, nil)
	if earned := body["earned_seconds"].(float64); earned != (30 * time.Minute).Seconds() {
		t.Fatalf("earned %v seconds, want 30 minutes", earned)
	}
}

func TestTheFakeAdPageRewardsThroughTheSameCallback(t *testing.T) {
	w := newWorld(t)
	withAds(w)
	session := w.signIn()
	view := url.QueryEscape(w.startAd(session))

	page, _ := w.call("GET", "/fake-ad?view="+view, "", nil)
	finish, _ := w.call("POST", "/fake-ad/complete?view="+view, "", nil)

	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), "30 分钟") {
		t.Fatalf("ad page status %d, reward missing", page.Code)
	}
	if plan, _ := w.memberUntil(session); finish.Code != http.StatusOK || plan != "member" {
		t.Fatalf("finish status %d plan %q, want 200 and member", finish.Code, plan)
	}
}

func TestTheFakeAdPageDoesNotExistWithoutTheStandInProvider(t *testing.T) {
	w := newWorld(t)

	recorder, _ := w.call("GET", "/fake-ad?view=anything", "", nil)

	if recorder.Code != http.StatusNotFound {
		t.Fatalf("status %d, want 404", recorder.Code)
	}
}
