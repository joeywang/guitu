package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"guitu/proxy"
)

const (
	testSecret    = "node-secret"
	testNodeToken = "node-report-token"
	email         = "ada@example.com"
)

type sentMail struct{ to, code string }

type fakeMailer struct{ sent []sentMail }

func (m *fakeMailer) SendCode(to, code string) error {
	m.sent = append(m.sent, sentMail{to, code})
	return nil
}

type world struct {
	t      *testing.T
	server *Server
	mailer *fakeMailer
	clock  time.Time
	// remoteAddr is the caller's network address; empty means the test default.
	remoteAddr string
	signUps    int
}

func newWorld(t *testing.T) *world {
	t.Helper()
	store, err := OpenStore(filepath.Join(t.TempDir(), "guitu.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	w := &world{t: t, mailer: &fakeMailer{}, clock: time.Date(2027, 1, 10, 12, 0, 0, 0, time.UTC)}
	w.server = w.newServer(store)
	return w
}

// restart stands in for the API process stopping and starting: the database stays, what the server held in memory goes.
func (w *world) restart() { w.server = w.newServer(w.server.Store) }

func (w *world) newServer(store *Store) *Server {
	return &Server{
		Store:     store,
		Secret:    []byte(testSecret),
		NodeToken: testNodeToken,
		Rules: proxy.Rules{Version: 7, Services: []proxy.Service{
			{ID: "bilibili", Name: "B站", Kind: "video", Gate: []string{"bilibili.com"}},
		}},
		Nodes:          []proxy.Node{{Scheme: "http", Host: "127.0.0.1", Port: 8080}},
		Mailer:         w.mailer,
		Now:            func() time.Time { return w.clock },
		FreeDailyBytes: 1000,
	}
}

func (w *world) call(method, path, bearer string, body any) (*httptest.ResponseRecorder, map[string]any) {
	w.t.Helper()
	var payload bytes.Buffer
	if body != nil {
		json.NewEncoder(&payload).Encode(body)
	}
	request := httptest.NewRequest(method, path, &payload)
	if w.remoteAddr != "" {
		request.RemoteAddr = w.remoteAddr
	}
	if bearer != "" {
		request.Header.Set("Authorization", "Bearer "+bearer)
	}
	recorder := httptest.NewRecorder()
	w.server.ServeHTTP(recorder, request)
	decoded := map[string]any{}
	json.Unmarshal(recorder.Body.Bytes(), &decoded)
	return recorder, decoded
}

func (w *world) requestCode() string {
	w.t.Helper()
	recorder, _ := w.call("POST", "/v1/auth/code", "", map[string]string{"email": email})
	if recorder.Code != http.StatusNoContent {
		w.t.Fatalf("auth/code status %d: %s", recorder.Code, recorder.Body)
	}
	return w.mailer.sent[len(w.mailer.sent)-1].code
}

func (w *world) signIn() string {
	w.t.Helper()
	code := w.requestCode()
	recorder, body := w.call("POST", "/v1/auth/verify", "", map[string]string{"email": email, "code": code})
	if recorder.Code != http.StatusOK {
		w.t.Fatalf("auth/verify status %d: %s", recorder.Code, recorder.Body)
	}
	return body["session"].(string)
}

func TestSignInByEmailedCodeThenReadAccount(t *testing.T) {
	w := newWorld(t)

	session := w.signIn()
	recorder, body := w.call("GET", "/v1/me", session, nil)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d", recorder.Code)
	}
	if body["email"] != email || body["plan"] != "free" {
		t.Fatalf("body %v", body)
	}
	if body["used_today_bytes"].(float64) != 0 || body["daily_cap_bytes"].(float64) != 1000 {
		t.Fatalf("body %v", body)
	}
	if w.mailer.sent[0].to != email || len(w.mailer.sent[0].code) != 6 {
		t.Fatalf("mail %+v", w.mailer.sent)
	}
}

func TestEmailIsNormalisedSoCaseDoesNotCreateASecondAccount(t *testing.T) {
	w := newWorld(t)
	w.signIn()
	w.clock = w.clock.Add(2 * time.Minute)
	w.call("POST", "/v1/auth/code", "", map[string]string{"email": "  ADA@Example.com "})
	code := w.mailer.sent[len(w.mailer.sent)-1].code

	recorder, body := w.call("POST", "/v1/auth/verify", "", map[string]string{"email": "ADA@example.com", "code": code})

	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d", recorder.Code)
	}
	_, me := w.call("GET", "/v1/me", body["session"].(string), nil)
	if me["user_id"] != "u1" {
		t.Fatalf("second account created: %v", me)
	}
}

func TestInvalidEmailIsRejected(t *testing.T) {
	w := newWorld(t)

	recorder, _ := w.call("POST", "/v1/auth/code", "", map[string]string{"email": "not-an-email"})

	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status %d, want 400", recorder.Code)
	}
	if len(w.mailer.sent) != 0 {
		t.Fatal("mail sent for an invalid address")
	}
}

func TestWrongCodeIsRefused(t *testing.T) {
	w := newWorld(t)
	w.requestCode()

	recorder, _ := w.call("POST", "/v1/auth/verify", "", map[string]string{"email": email, "code": "000000x"})

	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("status %d, want 401", recorder.Code)
	}
}

func TestCodeStopsWorkingAfterFiveWrongGuesses(t *testing.T) {
	w := newWorld(t)
	code := w.requestCode()
	for i := 0; i < 5; i++ {
		w.call("POST", "/v1/auth/verify", "", map[string]string{"email": email, "code": "wrong"})
	}

	recorder, _ := w.call("POST", "/v1/auth/verify", "", map[string]string{"email": email, "code": code})

	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("status %d, want 401", recorder.Code)
	}
}

// guessWrongAcrossNewCodes asks for a new code whenever the last one is spent, which used to buy five more guesses each time.
func (w *world) guessWrongAcrossNewCodes(guesses int) {
	w.t.Helper()
	for i := 0; i < guesses; i++ {
		if i%maxCodeAttempts == 0 {
			w.clock = w.clock.Add(2 * CodeRequestInterval)
			w.requestCode()
		}
		w.call("POST", "/v1/auth/verify", "", map[string]string{"email": email, "code": "wrong"})
	}
}

func TestANewCodeDoesNotBuyMoreGuessesPastTheHourlyLimit(t *testing.T) {
	w := newWorld(t)
	w.guessWrongAcrossNewCodes(WrongCodesPerEmail)
	w.clock = w.clock.Add(2 * CodeRequestInterval)
	code := w.requestCode()

	recorder, body := w.call("POST", "/v1/auth/verify", "", map[string]string{"email": email, "code": code})

	if recorder.Code != http.StatusTooManyRequests || body["error"] != "too_many_attempts" {
		t.Fatalf("status %d body %v, want 429 too_many_attempts", recorder.Code, body)
	}
}

func TestSignInWorksAgainOnceTheWrongGuessesAreAnHourOld(t *testing.T) {
	w := newWorld(t)
	w.guessWrongAcrossNewCodes(WrongCodesPerEmail)
	w.clock = w.clock.Add(WrongCodeWindow)
	code := w.requestCode()

	recorder, _ := w.call("POST", "/v1/auth/verify", "", map[string]string{"email": email, "code": code})

	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d, want 200", recorder.Code)
	}
}

func TestGuessesAtAnAddressWithNoCodeDoNotLockItOut(t *testing.T) {
	w := newWorld(t)
	for i := 0; i < WrongCodesPerEmail; i++ {
		w.call("POST", "/v1/auth/verify", "", map[string]string{"email": email, "code": "wrong"})
	}
	code := w.requestCode()

	recorder, _ := w.call("POST", "/v1/auth/verify", "", map[string]string{"email": email, "code": code})

	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d, want 200: nobody had asked for a code, so there was nothing to guess", recorder.Code)
	}
}

func TestOneCallerCanOnlyTrySoManyCodesInTenMinutes(t *testing.T) {
	w := newWorld(t)
	w.remoteAddr = "203.0.113.9:40000"
	for i := 0; i < VerifyAttemptsPerNetworkAddress; i++ {
		w.call("POST", "/v1/auth/verify", "", map[string]string{"email": fmt.Sprintf("someone%d@example.com", i), "code": "wrong"})
	}

	blocked, body := w.call("POST", "/v1/auth/verify", "", map[string]string{"email": "another@example.com", "code": "wrong"})
	w.remoteAddr = "198.51.100.7:40000"
	elsewhere, _ := w.call("POST", "/v1/auth/verify", "", map[string]string{"email": "another@example.com", "code": "wrong"})

	if blocked.Code != http.StatusTooManyRequests || body["error"] != "too_many_requests" {
		t.Fatalf("status %d body %v, want 429 too_many_requests", blocked.Code, body)
	}
	if elsewhere.Code != http.StatusUnauthorized {
		t.Fatalf("another caller got %d, want 401: the limit is per caller", elsewhere.Code)
	}
}

func TestACallerCanTryCodesAgainAfterTenMinutes(t *testing.T) {
	w := newWorld(t)
	for i := 0; i <= VerifyAttemptsPerNetworkAddress; i++ {
		w.call("POST", "/v1/auth/verify", "", map[string]string{"email": "nobody@example.com", "code": "wrong"})
	}
	w.clock = w.clock.Add(CodeNetworkAddressWindow)
	code := w.requestCode()

	recorder, _ := w.call("POST", "/v1/auth/verify", "", map[string]string{"email": email, "code": code})

	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d, want 200", recorder.Code)
	}
}

func TestOldWrongGuessesAreDroppedFromMemory(t *testing.T) {
	w := newWorld(t)
	w.guessWrongAcrossNewCodes(3)
	w.clock = w.clock.Add(WrongCodeWindow)

	w.call("POST", "/v1/auth/verify", "", map[string]string{"email": "grace@example.com", "code": "wrong"})

	if remembered := len(w.server.signInLimits().wrongCodes.times); remembered != 0 {
		t.Fatalf("%d addresses still remembered, want none: the guesses are an hour old and the new one had no code", remembered)
	}
}

func TestWrongGuessesForOneEmailDoNotLockAnother(t *testing.T) {
	w := newWorld(t)
	w.guessWrongAcrossNewCodes(WrongCodesPerEmail)
	other := "grace@example.com"
	w.call("POST", "/v1/auth/code", "", map[string]string{"email": other})
	code := w.mailer.sent[len(w.mailer.sent)-1].code

	recorder, _ := w.call("POST", "/v1/auth/verify", "", map[string]string{"email": other, "code": code})

	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d, want 200", recorder.Code)
	}
}

func TestCodeExpiresAfterTenMinutes(t *testing.T) {
	w := newWorld(t)
	code := w.requestCode()
	w.clock = w.clock.Add(10*time.Minute + time.Second)

	recorder, _ := w.call("POST", "/v1/auth/verify", "", map[string]string{"email": email, "code": code})

	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("status %d, want 401", recorder.Code)
	}
}

func TestCodeCannotBeUsedTwice(t *testing.T) {
	w := newWorld(t)
	code := w.requestCode()
	w.call("POST", "/v1/auth/verify", "", map[string]string{"email": email, "code": code})

	recorder, _ := w.call("POST", "/v1/auth/verify", "", map[string]string{"email": email, "code": code})

	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("status %d, want 401", recorder.Code)
	}
}

func TestSessionExpires(t *testing.T) {
	w := newWorld(t)
	session := w.signIn()
	w.clock = w.clock.Add(SessionLifetime + time.Second)

	recorder, _ := w.call("GET", "/v1/me", session, nil)

	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("status %d, want 401", recorder.Code)
	}
}

func TestSignOutEndsTheSession(t *testing.T) {
	w := newWorld(t)
	session := w.signIn()
	w.call("POST", "/v1/auth/signout", session, nil)

	recorder, _ := w.call("GET", "/v1/me", session, nil)

	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("status %d, want 401", recorder.Code)
	}
}

func TestRulesArePublic(t *testing.T) {
	w := newWorld(t)

	recorder, body := w.call("GET", "/v1/rules", "", nil)

	if recorder.Code != http.StatusOK || body["version"].(float64) != 7 {
		t.Fatalf("status %d body %v", recorder.Code, body)
	}
}

func TestCredentialsNeedASession(t *testing.T) {
	w := newWorld(t)

	for _, bearer := range []string{"", "made-up-token"} {
		recorder, _ := w.call("POST", "/v1/credentials", bearer, nil)
		if recorder.Code != http.StatusUnauthorized {
			t.Errorf("bearer %q: status %d, want 401", bearer, recorder.Code)
		}
	}
}

func TestCredentialIsBoundToTheSignedInUserAndAcceptedByTheNode(t *testing.T) {
	w := newWorld(t)
	session := w.signIn()

	recorder, body := w.call("POST", "/v1/credentials", session, nil)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d: %s", recorder.Code, recorder.Body)
	}
	identity, err := proxy.Verify([]byte(testSecret), body["username"].(string), body["password"].(string), w.clock)
	if err != nil {
		t.Fatalf("node would reject it: %v", err)
	}
	if identity.UserID != "u1" || identity.Plan != "free" {
		t.Fatalf("identity %+v", identity)
	}
	if int64(body["expires_at"].(float64)) != w.clock.Add(proxy.CredentialLifetime).Unix() {
		t.Fatalf("expires_at %v", body["expires_at"])
	}
	if len(body["nodes"].([]any)) != 1 {
		t.Fatalf("nodes %v", body["nodes"])
	}
}

func TestNodeUsageReportNeedsTheNodeToken(t *testing.T) {
	w := newWorld(t)

	recorder, _ := w.call("POST", "/v1/nodes/usage", "wrong", map[string]any{"usage": map[string]int64{"u1": 5}})

	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("status %d, want 401", recorder.Code)
	}
}

func TestReportedUsageShowsOnTheAccountAndAddsUp(t *testing.T) {
	w := newWorld(t)
	session := w.signIn()
	w.call("POST", "/v1/nodes/usage", testNodeToken, map[string]any{"usage": map[string]int64{"u1": 300}})
	w.call("POST", "/v1/nodes/usage", testNodeToken, map[string]any{"usage": map[string]int64{"u1": 200, "u999": 50}})

	_, body := w.call("GET", "/v1/me", session, nil)

	if body["used_today_bytes"].(float64) != 500 {
		t.Fatalf("used_today_bytes %v", body["used_today_bytes"])
	}
}

func TestAUsageReportSentAgainIsCountedOnce(t *testing.T) {
	w := newWorld(t)
	session := w.signIn()
	report := map[string]any{"batch": "b1", "usage": map[string]int64{"u1": 300}}
	w.call("POST", "/v1/nodes/usage", testNodeToken, report)

	recorder, _ := w.call("POST", "/v1/nodes/usage", testNodeToken, report)

	if recorder.Code != http.StatusNoContent {
		t.Fatalf("resend status %d, want 204", recorder.Code)
	}
	if _, body := w.call("GET", "/v1/me", session, nil); body["used_today_bytes"].(float64) != 300 {
		t.Fatalf("used_today_bytes %v, want 300", body["used_today_bytes"])
	}
}

func TestAUsageReportSentAgainAfterTheAPIRestartsIsCountedOnce(t *testing.T) {
	w := newWorld(t)
	session := w.signIn()
	report := map[string]any{"batch": "b1", "usage": map[string]int64{"u1": 300}}
	w.call("POST", "/v1/nodes/usage", testNodeToken, report)
	w.restart()

	w.call("POST", "/v1/nodes/usage", testNodeToken, report)

	if _, body := w.call("GET", "/v1/me", session, nil); body["used_today_bytes"].(float64) != 300 {
		t.Fatalf("used_today_bytes %v, want 300", body["used_today_bytes"])
	}
}

func TestAUsageReportIsAcceptedEvenWhenSettlingAReferralFails(t *testing.T) {
	w := newWorld(t)
	session := w.signIn()
	if _, err := w.server.Store.db.Exec(`DROP TABLE referrals`); err != nil {
		t.Fatal(err)
	}

	recorder, _ := w.call("POST", "/v1/nodes/usage", testNodeToken, map[string]any{"batch": "b1", "usage": map[string]int64{"u1": 300}})

	if recorder.Code != http.StatusNoContent {
		t.Fatalf("status %d, want 204: the counts were saved, so the node must not send them again", recorder.Code)
	}
	if _, body := w.call("GET", "/v1/me", session, nil); body["used_today_bytes"].(float64) != 300 {
		t.Fatalf("used_today_bytes %v, want 300", body["used_today_bytes"])
	}
}

func TestUsageDelayedFirstDeliveryAndLegacyReport(t *testing.T) {
	w := newWorld(t)
	session := w.signIn()
	send := func(id, date string, want int) {
		t.Helper()
		report := map[string]any{"batch": id, "usage": map[string]int64{"u1": 300}}
		if date != "" {
			report["day"] = date
		}
		rec, _ := w.call("POST", "/v1/nodes/usage", testNodeToken, report)
		if rec.Code != want {
			t.Fatalf("%s: status %d, want %d", date, rec.Code, want)
		}
	}
	send("late", "2027-01-09", 204)
	send("legacy", "", 204)
	if _, body := w.call("GET", "/v1/me", session, nil); body["used_today_bytes"] != float64(300) {
		t.Fatalf("used today = %v, want 300", body["used_today_bytes"])
	}
	if n, err := w.server.Store.UsageOn(1, "2027-01-09"); err != nil || n != 300 {
		t.Fatalf("yesterday = %d, %v", n, err)
	}
	send("invalid", "2027-02-30", 400)
	send("future", "2027-01-11", 400)
}

func TestUsageLateReplayAfterRestart(t *testing.T) {
	w := newWorld(t)
	session := w.signIn()
	send := func(id string) {
		t.Helper()
		rec, _ := w.call("POST", "/v1/nodes/usage", testNodeToken, map[string]any{"batch": id, "usage": map[string]int64{"u1": 300}})
		if rec.Code != http.StatusNoContent {
			t.Fatalf("%s: status %d", id, rec.Code)
		}
	}
	check := func(want float64) {
		t.Helper()
		_, body := w.call("GET", "/v1/me", session, nil)
		if got := body["used_today_bytes"]; got != want {
			t.Fatalf("used today = %v, want %v", got, want)
		}
	}
	send("original")
	check(300)
	w.clock = w.clock.Add(25 * time.Hour)
	w.restart()
	send("distinct")
	send("original")
	check(300)
	w.clock = w.clock.Add(90 * 24 * time.Hour)
	send("original")
	if n, err := w.server.Store.UsageOn(1, day(w.clock)); err != nil || n != 0 {
		t.Fatalf("late replay: got %d, %v", n, err)
	}
}

func TestUsageBatchSurvivesDatabaseReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "usage.db")
	start := time.Date(2027, 1, 10, 23, 59, 0, 0, time.UTC)
	for _, offset := range []time.Duration{0, time.Minute, 25 * time.Hour} {
		store, err := OpenStore(path)
		if err != nil {
			t.Fatal(err)
		}
		now := start.Add(offset)
		if err := store.AddUsage("same", map[int64]int64{1: 300}, now); err != nil {
			t.Fatal(err)
		}
		got, err := store.UsageOn(1, day(now))
		if err != nil {
			t.Fatal(err)
		}
		if err := store.Close(); err != nil {
			t.Fatal(err)
		}
		var want int64
		if offset == 0 {
			want = 300
		}
		if got != want {
			t.Fatalf("after %v got %d, want %d", offset, got, want)
		}
	}
}

func TestUsageReportsWithDifferentIdentifiersAddUp(t *testing.T) {
	w := newWorld(t)
	session := w.signIn()
	w.call("POST", "/v1/nodes/usage", testNodeToken, map[string]any{"batch": "b1", "usage": map[string]int64{"u1": 300}})
	w.call("POST", "/v1/nodes/usage", testNodeToken, map[string]any{"batch": "b2", "usage": map[string]int64{"u1": 300}})

	_, body := w.call("GET", "/v1/me", session, nil)

	if body["used_today_bytes"].(float64) != 600 {
		t.Fatalf("used_today_bytes %v, want 600", body["used_today_bytes"])
	}
}

func TestFreeUserOverTheDailyCapGetsNoCredential(t *testing.T) {
	w := newWorld(t)
	session := w.signIn()
	w.call("POST", "/v1/nodes/usage", testNodeToken, map[string]any{"usage": map[string]int64{"u1": 1000}})

	recorder, body := w.call("POST", "/v1/credentials", session, nil)

	if recorder.Code != http.StatusTooManyRequests || body["error"] != "daily_cap_reached" {
		t.Fatalf("status %d body %v", recorder.Code, body)
	}
}

func TestDailyCapResetsTheNextDay(t *testing.T) {
	w := newWorld(t)
	session := w.signIn()
	w.call("POST", "/v1/nodes/usage", testNodeToken, map[string]any{"usage": map[string]int64{"u1": 1000}})
	w.clock = w.clock.Add(24 * time.Hour)

	recorder, _ := w.call("POST", "/v1/credentials", session, nil)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d, want 200", recorder.Code)
	}
}

func TestMemberIsNotCappedAndGetsAMemberCredential(t *testing.T) {
	w := newWorld(t)
	session := w.signIn()
	if err := w.server.Store.GrantMembership(email, w.clock.Add(30*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	w.call("POST", "/v1/nodes/usage", testNodeToken, map[string]any{"usage": map[string]int64{"u1": 5000}})

	recorder, body := w.call("POST", "/v1/credentials", session, nil)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d", recorder.Code)
	}
	identity, _ := proxy.Verify([]byte(testSecret), body["username"].(string), body["password"].(string), w.clock)
	if identity.Plan != "member" {
		t.Fatalf("plan %q", identity.Plan)
	}
}

func TestLapsedMembershipFallsBackToFree(t *testing.T) {
	w := newWorld(t)
	session := w.signIn()
	w.server.Store.GrantMembership(email, w.clock.Add(time.Hour))
	w.clock = w.clock.Add(2 * time.Hour)

	_, body := w.call("GET", "/v1/me", session, nil)

	if body["plan"] != "free" {
		t.Fatalf("plan %v", body["plan"])
	}
}

// Lose the first acknowledgement after the real store commits, then replay
// both the recovery copy and a stale checkpoint against the same database.
func TestUsageRecoveryAfterLostAcknowledgement(t *testing.T) {
	w := newWorld(t)
	w.signIn()
	path := filepath.Join(t.TempDir(), "pending")
	data := []byte(`[{"day":"2027-01-09","batch":"A","usage":{"u1":17}},{"day":"2027-01-09","batch":"B","usage":{"u1":5}}]`)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.WriteFile(path, data, 0600))
	lost := httptest.NewServer(http.HandlerFunc(func(out http.ResponseWriter, req *http.Request) {
		rec := httptest.NewRecorder()
		w.server.ServeHTTP(rec, req)
		if rec.Code != 204 {
			t.Errorf("commit failed: %d", rec.Code)
		}
		out.WriteHeader(504)
	}))
	r := &proxy.Reporter{Usage: proxy.NewUsage(), Token: testNodeToken, URL: lost.URL + "/v1/nodes/usage", MaxAttempts: 1}
	must(r.Restore(path))
	err := r.Flush(t.Context())
	lost.Close()
	if err == nil {
		t.Fatal("missing lost ack error")
	}
	w.restart()
	up := httptest.NewServer(w.server)
	defer up.Close()
	r.URL = up.URL + "/v1/nodes/usage"
	must(r.Flush(t.Context()))
	files, err := filepath.Glob(path + ".rejected-*")
	must(err)
	if len(files) != 1 {
		t.Fatal(files)
	}
	must(os.WriteFile(path, data, 0600))
	for _, source := range []string{files[0], path} {
		next := &proxy.Reporter{Usage: proxy.NewUsage(), Token: testNodeToken, URL: r.URL}
		must(next.Restore(source))
		must(next.Flush(t.Context()))
		n, err := w.server.Store.UsageOn(1, "2027-01-09")
		must(err)
		if n != 22 {
			t.Fatalf("after replay: %d, want 22", n)
		}
	}
}
