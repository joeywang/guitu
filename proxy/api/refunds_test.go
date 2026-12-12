package api

import (
	"errors"
	"net/http"
	"sync/atomic"
	"testing"
	"time"
)

type listedPayment struct {
	ref        string
	plan       string
	status     string
	cents      float64
	paidAt     float64
	refundable bool
}

func (w *world) payments(session string) []listedPayment {
	w.t.Helper()
	recorder, body := w.call("GET", "/v1/payments", session, nil)
	if recorder.Code != http.StatusOK {
		w.t.Fatalf("payments status %d: %s", recorder.Code, recorder.Body)
	}
	list, isList := body["payments"].([]any)
	if !isList {
		w.t.Fatalf("payments is not a list: %s", recorder.Body)
	}
	var payments []listedPayment
	for _, raw := range list {
		entry := raw.(map[string]any)
		payments = append(payments, listedPayment{
			ref: entry["ref"].(string), plan: entry["plan"].(string), status: entry["status"].(string),
			cents: entry["amount_cents"].(float64), paidAt: entry["paid_at"].(float64), refundable: entry["refundable"].(bool),
		})
	}
	return payments
}

func (w *world) refund(session, ref string) (int, any) {
	recorder, body := w.call("POST", "/v1/payments/refund", session, map[string]string{"ref": ref})
	return recorder.Code, body["error"]
}

func (w *world) paidMonthly(provider *FakeProvider, session string) string {
	w.t.Helper()
	ref := w.checkout(session, "monthly")
	if status := w.paid(provider, ref); status != http.StatusNoContent {
		w.t.Fatalf("webhook status %d", status)
	}
	return ref
}

type uncertainRefund struct {
	*FakeProvider
	calls int
}

func (p *uncertainRefund) Refund(string) error {
	p.calls++
	return errors.New("reply lost")
}

func TestRefundUncertainOrLocalWriteFailureReconcilesOnce(t *testing.T) {
	for _, mode := range []string{"lost-reply", "local-write"} {
		t.Run(mode, func(t *testing.T) {
			w := newWorld(t)
			fake := withPayments(w)
			session := w.signIn()
			ref := w.paidMonthly(fake, session)
			w.report(session, false, bilibiliBlocked)
			uncertain := &uncertainRefund{FakeProvider: fake}
			if mode == "lost-reply" {
				w.server.Payments = uncertain
			} else {
				if _, err := w.server.Store.db.Exec(`CREATE TRIGGER reject_finish BEFORE UPDATE ON users BEGIN SELECT RAISE(ABORT, 'offline'); END`); err != nil {
					t.Fatal(err)
				}
			}
			if status, _ := w.refund(session, ref); status != http.StatusAccepted {
				t.Fatalf("want pending 202, got %d", status)
			}
			if mode == "local-write" {
				if _, err := w.server.Store.db.Exec(`DROP TRIGGER reject_finish`); err != nil {
					t.Fatal(err)
				}
			}
			if status, _ := w.refund(session, ref); status != http.StatusConflict {
				t.Fatalf("resubmission got %d", status)
			}
			if mode == "lost-reply" && uncertain.calls != 1 {
				t.Fatalf("provider calls %d", uncertain.calls)
			}
			if got := w.payments(session)[0]; got.status != PaymentRefunding || got.refundable {
				t.Fatalf("receipt %+v", got)
			}
			if plan, _ := w.memberUntil(session); plan != "member" {
				t.Fatal("lost days before confirmation")
			}
			w.restart()
			withPayments(w)
			body := `{"ref":"` + ref + `","status":"refunded"}`
			if status := w.webhook(body, fake.Sign([]byte(body))); status != 204 {
				t.Fatalf("confirmation %d", status)
			}
			if got := w.payments(session)[0].status; got != PaymentRefunded {
				t.Fatalf("got %s", got)
			}
			plan, until := w.memberUntil(session)
			if plan != "member" || !until.Equal(w.clock.Add(ReportReward)) {
				t.Fatal("expected only earned time after reconciliation")
			}
			if status := w.webhook(body, fake.Sign([]byte(body))); status != 204 {
				t.Fatal(status)
			}
			if _, after := w.memberUntil(session); !after.Equal(until) {
				t.Fatal("duplicate changed membership")
			}
		})
	}
}

type refusingProvider struct{ *FakeProvider }

func (refusingProvider) Refund(string) error { return ErrRefundRejected }

// slowProvider holds its first refund until released, and counts every refund it is asked for.
type slowProvider struct {
	*FakeProvider
	entered chan struct{}
	release chan struct{}
	asked   atomic.Int32
}

func (p *slowProvider) Refund(string) error {
	if p.asked.Add(1) == 1 {
		close(p.entered)
		<-p.release
	}
	return nil
}

const thirtyDays = 30 * 24 * time.Hour

func TestAPaidWebhookArrivingAgainAfterARefundDoesNotBringThePaymentBack(t *testing.T) {
	w := newWorld(t)
	provider := withPayments(w)
	session := w.signIn()
	ref := w.paidMonthly(provider, session)
	w.refund(session, ref)

	webhook := w.paid(provider, ref)
	again, _ := w.refund(session, ref)

	plan, _ := w.memberUntil(session)
	listed := w.payments(session)[0]
	if webhook != http.StatusNoContent || plan != "free" || listed.status != PaymentRefunded {
		t.Fatalf("webhook %d plan %q payment %v, want 204, free and still refunded", webhook, plan, listed)
	}
	if again != http.StatusConflict {
		t.Fatalf("second refund status %d, want 409", again)
	}
}

func TestTwoRefundsAtTheSameMomentReturnMoneyOnce(t *testing.T) {
	w := newWorld(t)
	fake := withPayments(w)
	session := w.signIn()
	first := w.paidMonthly(fake, session)
	second := w.paidMonthly(fake, session)
	provider := &slowProvider{FakeProvider: fake, entered: make(chan struct{}), release: make(chan struct{})}
	w.server.Payments = provider

	firstStatus := make(chan int)
	go func() {
		recorder, _ := w.call("POST", "/v1/payments/refund", session, map[string]string{"ref": first})
		firstStatus <- recorder.Code
	}()
	<-provider.entered
	secondStatus, code := w.refund(session, second)
	close(provider.release)

	if got := <-firstStatus; got != http.StatusOK {
		t.Fatalf("first refund status %d, want 200", got)
	}
	if secondStatus != http.StatusConflict || code != "not_refundable" {
		t.Fatalf("second refund status %d code %v, want 409 not_refundable", secondStatus, code)
	}
	if asked := provider.asked.Load(); asked != 1 {
		t.Fatalf("the provider was asked to return money %d times, want once", asked)
	}
	_, until := w.memberUntil(session)
	if !until.Equal(w.clock.Add(thirtyDays)) {
		t.Fatalf("until %v, want the 30 days of the payment that was not refunded", until)
	}
}

func TestWhileARefundIsInProgressThePaymentIsListedAsSuchAndKeepsItsDays(t *testing.T) {
	w := newWorld(t)
	fake := withPayments(w)
	session := w.signIn()
	ref := w.paidMonthly(fake, session)
	provider := &slowProvider{FakeProvider: fake, entered: make(chan struct{}), release: make(chan struct{})}
	w.server.Payments = provider

	done := make(chan struct{})
	go func() {
		w.call("POST", "/v1/payments/refund", session, map[string]string{"ref": ref})
		close(done)
	}()
	<-provider.entered
	listed := w.payments(session)[0]
	plan, _ := w.memberUntil(session)
	close(provider.release)
	<-done

	if listed.status != PaymentRefunding || listed.refundable || plan != "member" {
		t.Fatalf("payment %v plan %q while the provider works, want refunding, not refundable, still a member", listed, plan)
	}
	if after := w.payments(session)[0]; after.status != PaymentRefunded {
		t.Fatalf("payment %v afterwards, want refunded", after)
	}
}

func TestPaymentsAndRefundsNeedASession(t *testing.T) {
	w := newWorld(t)
	withPayments(w)

	list, _ := w.call("GET", "/v1/payments", "", nil)
	status, _ := w.refund("", "anything")

	if list.Code != http.StatusUnauthorized || status != http.StatusUnauthorized {
		t.Fatalf("list %d refund %d, want 401 for both", list.Code, status)
	}
}

func TestAPaidCheckoutIsListedAsAReceiptAndAnUnpaidOneIsNot(t *testing.T) {
	w := newWorld(t)
	provider := withPayments(w)
	session := w.signIn()
	ref := w.paidMonthly(provider, session)
	w.checkout(session, "yearly")

	payments := w.payments(session)

	want := listedPayment{ref: ref, plan: "monthly", status: PaymentPaid, cents: 399, paidAt: float64(w.clock.Unix()), refundable: true}
	if len(payments) != 1 || payments[0] != want {
		t.Fatalf("payments %v, want only %v", payments, want)
	}
}

func TestARefundInsideSevenDaysTakesThePaidDaysBack(t *testing.T) {
	w := newWorld(t)
	provider := withPayments(w)
	session := w.signIn()
	ref := w.paidMonthly(provider, session)
	w.clock = w.clock.Add(6 * 24 * time.Hour)

	status, _ := w.refund(session, ref)

	plan, _ := w.memberUntil(session)
	payments := w.payments(session)
	if status != http.StatusOK || plan != "free" {
		t.Fatalf("status %d plan %q, want 200 and free", status, plan)
	}
	if len(payments) != 1 || payments[0].status != PaymentRefunded || payments[0].refundable {
		t.Fatalf("payments %v, want one refunded and not refundable", payments)
	}
}

func TestARefundLeavesEarnedTimeInPlace(t *testing.T) {
	w := newWorld(t)
	provider := withPayments(w)
	session := w.signIn()
	ref := w.paidMonthly(provider, session)
	w.report(session, false, bilibiliBlocked)

	w.refund(session, ref)

	plan, until := w.memberUntil(session)
	if want := w.clock.Add(ReportReward); plan != "member" || !until.Equal(want) {
		t.Fatalf("plan %q until %v, want member until %v: the 10 earned minutes stay", plan, until, want)
	}
}

func TestAfterSevenDaysAPaymentCannotBeRefunded(t *testing.T) {
	w := newWorld(t)
	provider := withPayments(w)
	session := w.signIn()
	ref := w.paidMonthly(provider, session)
	paidAt := w.clock
	w.clock = w.clock.Add(RefundWindow + time.Minute)

	status, code := w.refund(session, ref)

	_, until := w.memberUntil(session)
	if status != http.StatusConflict || code != "not_refundable" || !until.Equal(paidAt.Add(thirtyDays)) {
		t.Fatalf("status %d code %v until %v, want 409 not_refundable and the membership untouched", status, code, until)
	}
	if w.payments(session)[0].refundable {
		t.Fatal("listed as refundable after the window")
	}
}

func TestAnAccountIsRefundedOnce(t *testing.T) {
	w := newWorld(t)
	provider := withPayments(w)
	session := w.signIn()
	w.refund(session, w.paidMonthly(provider, session))
	second := w.paidMonthly(provider, session)

	listed := w.payments(session)[0]
	status, code := w.refund(session, second)

	plan, _ := w.memberUntil(session)
	if listed.ref != second || listed.refundable {
		t.Fatalf("newest payment %v, want the second one, not refundable", listed)
	}
	if status != http.StatusConflict || code != "not_refundable" || plan != "member" {
		t.Fatalf("status %d code %v plan %q, want 409 not_refundable and still a member", status, code, plan)
	}
}

func TestTheSameRefundTwiceTakesTheDaysBackOnce(t *testing.T) {
	w := newWorld(t)
	provider := withPayments(w)
	session := w.signIn()
	ref := w.paidMonthly(provider, session)
	w.report(session, false, bilibiliBlocked)
	w.refund(session, ref)

	status, _ := w.refund(session, ref)

	_, until := w.memberUntil(session)
	if status != http.StatusConflict || !until.Equal(w.clock.Add(ReportReward)) {
		t.Fatalf("status %d until %v, want 409 and the days taken back once", status, until)
	}
}

func TestOnlyTheAccountsOwnPaidCheckoutCanBeRefunded(t *testing.T) {
	w := newWorld(t)
	provider := withPayments(w)
	session := w.signIn()
	other := w.signUp("grace@example.com", "")
	othersRef := w.paidMonthly(provider, other)
	unpaid := w.checkout(session, "monthly")

	someoneElses, _ := w.refund(session, othersRef)
	unknown, _ := w.refund(session, "no-such-reference")
	pending, _ := w.refund(session, unpaid)

	plan, _ := w.memberUntil(other)
	if someoneElses != http.StatusNotFound || unknown != http.StatusNotFound || pending != http.StatusConflict || plan != "member" {
		t.Fatalf("someone else's %d unknown %d pending %d, other's plan %q; want 404, 404, 409, member",
			someoneElses, unknown, pending, plan)
	}
}

func TestWhenTheProviderCannotReturnTheMoneyNothingChanges(t *testing.T) {
	w := newWorld(t)
	provider := withPayments(w)
	session := w.signIn()
	ref := w.paidMonthly(provider, session)
	w.server.Payments = refusingProvider{provider}

	status, code := w.refund(session, ref)

	plan, _ := w.memberUntil(session)
	if status != http.StatusBadGateway || code != "refund_failed" || plan != "member" {
		t.Fatalf("status %d code %v plan %q, want 502 refund_failed and still a member", status, code, plan)
	}
	if listed := w.payments(session)[0]; listed.status != PaymentPaid || !listed.refundable {
		t.Fatalf("payment %v, want still paid and refundable", listed)
	}
}
