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

const paymentSecret = "payment-secret"

func withPayments(w *world) *FakeProvider {
	provider := &FakeProvider{Secret: []byte(paymentSecret), BaseURL: "http://api.test"}
	w.server.Payments = provider
	return provider
}

func (w *world) checkout(session, plan string) string {
	w.t.Helper()
	recorder, body := w.call("POST", "/v1/checkout", session, map[string]string{"plan": plan})
	if recorder.Code != http.StatusOK {
		w.t.Fatalf("checkout status %d: %s", recorder.Code, recorder.Body)
	}
	checkout, err := url.Parse(body["url"].(string))
	if err != nil {
		w.t.Fatal(err)
	}
	return checkout.Query().Get("ref")
}

func (w *world) webhook(body, signature string) int {
	request := httptest.NewRequest("POST", "/v1/payments/webhook", bytes.NewBufferString(body))
	request.Header.Set(FakeSignatureHeader, signature)
	recorder := httptest.NewRecorder()
	w.server.ServeHTTP(recorder, request)
	return recorder.Code
}

func (w *world) paid(provider *FakeProvider, ref string) int {
	body := `{"ref":"` + ref + `","status":"paid"}`
	return w.webhook(body, provider.Sign([]byte(body)))
}

func (w *world) memberUntil(session string) (string, time.Time) {
	w.t.Helper()
	_, body := w.call("GET", "/v1/me", session, nil)
	until, _ := body["member_until"].(float64)
	return body["plan"].(string), time.Unix(int64(until), 0)
}

func TestPlansAreListedWithPriceAndLength(t *testing.T) {
	w := newWorld(t)

	recorder, body := w.call("GET", "/v1/plans", "", nil)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d", recorder.Code)
	}
	monthly := body["plans"].([]any)[0].(map[string]any)
	if monthly["id"] != "monthly" || monthly["price_cents"].(float64) != 399 || monthly["days"].(float64) != 30 {
		t.Fatalf("first plan %v", monthly)
	}
}

func TestCheckoutNeedsASessionAndAKnownPlan(t *testing.T) {
	w := newWorld(t)
	withPayments(w)

	signedOut, _ := w.call("POST", "/v1/checkout", "", map[string]string{"plan": "monthly"})
	unknownPlan, body := w.call("POST", "/v1/checkout", w.signIn(), map[string]string{"plan": "lifetime"})

	if signedOut.Code != http.StatusUnauthorized {
		t.Fatalf("signed out status %d, want 401", signedOut.Code)
	}
	if unknownPlan.Code != http.StatusBadRequest || body["error"] != "unknown_plan" {
		t.Fatalf("unknown plan status %d body %v", unknownPlan.Code, body)
	}
}

func TestCheckoutIsRefusedWhenNoProviderIsConfigured(t *testing.T) {
	w := newWorld(t)

	recorder, body := w.call("POST", "/v1/checkout", w.signIn(), map[string]string{"plan": "monthly"})

	if recorder.Code != http.StatusServiceUnavailable || body["error"] != "payments_unavailable" {
		t.Fatalf("status %d body %v", recorder.Code, body)
	}
}

func TestCheckoutAloneDoesNotMakeAMember(t *testing.T) {
	w := newWorld(t)
	withPayments(w)
	session := w.signIn()

	ref := w.checkout(session, "monthly")

	if ref == "" {
		t.Fatal("checkout link carries no reference")
	}
	if plan, _ := w.memberUntil(session); plan != "free" {
		t.Fatalf("plan %q before paying, want free", plan)
	}
}

func TestAPaidWebhookMakesTheUserAMemberForThePlanLength(t *testing.T) {
	w := newWorld(t)
	provider := withPayments(w)
	session := w.signIn()
	ref := w.checkout(session, "monthly")

	status := w.paid(provider, ref)

	plan, until := w.memberUntil(session)
	if status != http.StatusNoContent || plan != "member" || !until.Equal(w.clock.Add(30*24*time.Hour)) {
		t.Fatalf("status %d plan %q until %v, want 204, member, 30 days from now", status, plan, until)
	}
}

func TestTheSameWebhookTwiceExtendsOnce(t *testing.T) {
	w := newWorld(t)
	provider := withPayments(w)
	session := w.signIn()
	ref := w.checkout(session, "monthly")
	w.paid(provider, ref)

	status := w.paid(provider, ref)

	_, until := w.memberUntil(session)
	if status != http.StatusNoContent || !until.Equal(w.clock.Add(30*24*time.Hour)) {
		t.Fatalf("status %d until %v, want 204 and still 30 days", status, until)
	}
}

func TestPayingAgainExtendsFromTheEndOfTheCurrentMembership(t *testing.T) {
	w := newWorld(t)
	provider := withPayments(w)
	session := w.signIn()
	w.paid(provider, w.checkout(session, "monthly"))
	w.clock = w.clock.Add(10 * 24 * time.Hour)

	w.paid(provider, w.checkout(session, "yearly"))

	_, until := w.memberUntil(session)
	if want := w.clock.Add((20 + 365) * 24 * time.Hour); !until.Equal(want) {
		t.Fatalf("until %v, want %v: the 20 days left are kept", until, want)
	}
}

func TestAWebhookWithAWrongSignatureIsRefused(t *testing.T) {
	w := newWorld(t)
	withPayments(w)
	session := w.signIn()
	ref := w.checkout(session, "monthly")

	status := w.webhook(`{"ref":"`+ref+`","status":"paid"}`, "not-the-signature")

	if plan, _ := w.memberUntil(session); status != http.StatusUnauthorized || plan != "free" {
		t.Fatalf("status %d plan %q, want 401 and free", status, plan)
	}
}

func TestAWebhookForAnUnknownOrUnpaidCheckoutChangesNothing(t *testing.T) {
	w := newWorld(t)
	provider := withPayments(w)
	session := w.signIn()
	ref := w.checkout(session, "monthly")

	unknown := w.paid(provider, "no-such-reference")
	failedBody := `{"ref":"` + ref + `","status":"failed"}`
	failed := w.webhook(failedBody, provider.Sign([]byte(failedBody)))

	if plan, _ := w.memberUntil(session); unknown != http.StatusNotFound || failed != http.StatusNoContent || plan != "free" {
		t.Fatalf("unknown %d failed %d plan %q, want 404, 204 and free", unknown, failed, plan)
	}
}

func TestTheFakePayPageConfirmsThroughTheSameWebhook(t *testing.T) {
	w := newWorld(t)
	withPayments(w)
	session := w.signIn()
	ref := w.checkout(session, "monthly")

	page, _ := w.call("GET", "/fake-pay?ref="+ref, "", nil)
	confirm, _ := w.call("POST", "/fake-pay/confirm?ref="+ref, "", nil)

	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), "$3.99") {
		t.Fatalf("pay page status %d, price missing", page.Code)
	}
	if plan, _ := w.memberUntil(session); confirm.Code != http.StatusOK || plan != "member" {
		t.Fatalf("confirm status %d plan %q, want 200 and member", confirm.Code, plan)
	}
}

func TestTheFakePayPageDoesNotExistWithAnotherProvider(t *testing.T) {
	w := newWorld(t)

	recorder, _ := w.call("GET", "/fake-pay?ref=anything", "", nil)

	if recorder.Code != http.StatusNotFound {
		t.Fatalf("status %d, want 404", recorder.Code)
	}
}
