package api

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
)

type Plan struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	PriceCents int64  `json:"price_cents"`
	Days       int    `json:"days"`
}

var Plans = []Plan{
	{ID: "monthly", Name: "月度会员", PriceCents: 399, Days: 30},
	{ID: "yearly", Name: "年度会员", PriceCents: 3499, Days: 365},
}

func planByID(id string) (Plan, bool) {
	for _, plan := range Plans {
		if plan.ID == id {
			return plan, true
		}
	}
	return Plan{}, false
}

func (p Plan) Price() string {
	return fmt.Sprintf("$%d.%02d", p.PriceCents/100, p.PriceCents%100)
}

// PaymentEvent is what a provider's webhook says about one checkout.
type PaymentEvent struct {
	Ref      string
	Paid     bool
	Refunded bool
}

var ErrBadWebhookSignature = errors.New("webhook signature does not match")

// ErrRefundRejected is only for a definitive refusal. Transport errors are ambiguous.
var ErrRefundRejected = errors.New("refund rejected")

// PaymentProvider is the only thing the server knows about whoever takes the money.
type PaymentProvider interface {
	// CheckoutURL returns the page where the user pays for the checkout named by ref.
	CheckoutURL(ref string, plan Plan, email string) (string, error)
	// ParseWebhook checks that the call came from the provider and reads it.
	ParseWebhook(header http.Header, body []byte) (PaymentEvent, error)
	// Refund returns the money of the paid checkout named by ref.
	Refund(ref string) error
}

const FakeSignatureHeader = "X-Guitu-Fake-Signature"

// FakeProvider stands in for a payment company: its pay page is served by this API and takes no money.
type FakeProvider struct {
	Secret []byte
	// BaseURL is where a browser reaches this API, such as http://127.0.0.1:8787.
	BaseURL string
}

func (p *FakeProvider) CheckoutURL(ref string, _ Plan, _ string) (string, error) {
	return p.BaseURL + "/fake-pay?ref=" + url.QueryEscape(ref), nil
}

func (p *FakeProvider) Refund(string) error { return nil }

func (p *FakeProvider) Sign(body []byte) string {
	mac := hmac.New(sha256.New, p.Secret)
	mac.Write(body)
	return hex.EncodeToString(mac.Sum(nil))
}

func (p *FakeProvider) ParseWebhook(header http.Header, body []byte) (PaymentEvent, error) {
	if !hmac.Equal([]byte(header.Get(FakeSignatureHeader)), []byte(p.Sign(body))) {
		return PaymentEvent{}, ErrBadWebhookSignature
	}
	var event struct{ Ref, Status string }
	if err := json.Unmarshal(body, &event); err != nil {
		return PaymentEvent{}, err
	}
	return PaymentEvent{Ref: event.Ref, Paid: event.Status == "paid", Refunded: event.Status == "refunded"}, nil
}

func (s *Server) plans(w http.ResponseWriter) {
	writeJSON(w, http.StatusOK, map[string]any{"plans": Plans})
}

func (s *Server) checkout(w http.ResponseWriter, r *http.Request, user User) {
	if s.Payments == nil {
		writeError(w, http.StatusServiceUnavailable, "payments_unavailable")
		return
	}
	var body struct{ Plan string }
	json.NewDecoder(r.Body).Decode(&body)
	plan, known := planByID(body.Plan)
	if !known {
		writeError(w, http.StatusBadRequest, "unknown_plan")
		return
	}
	ref, err := randomToken()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal")
		return
	}
	if err := s.Store.CreatePayment(user.ID, ref, plan, s.Now()); err != nil {
		writeError(w, http.StatusInternalServerError, "internal")
		return
	}
	checkoutURL, err := s.Payments.CheckoutURL(ref, plan, user.Email)
	if err != nil {
		writeError(w, http.StatusBadGateway, "payments_unavailable")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"url": checkoutURL})
}

// settle applies one webhook call and returns the HTTP status that answers it.
func (s *Server) settle(header http.Header, body []byte) int {
	if s.Payments == nil {
		return http.StatusNotFound
	}
	event, err := s.Payments.ParseWebhook(header, body)
	if err != nil {
		return http.StatusUnauthorized
	}
	if event.Refunded {
		// Only an existing pending refund can settle. Duplicate callbacks are harmless.
		if err := s.Store.FinishRefund(event.Ref); err != nil {
			return http.StatusInternalServerError
		}
		return http.StatusNoContent
	}
	if !event.Paid {
		return http.StatusNoContent
	}
	found, err := s.Store.SettlePayment(event.Ref, s.Now())
	if err != nil {
		return http.StatusInternalServerError
	}
	if !found {
		return http.StatusNotFound
	}
	return http.StatusNoContent
}

func (s *Server) paymentWebhook(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	w.WriteHeader(s.settle(r.Header, body))
}

func (s *Server) fakePay(w http.ResponseWriter, r *http.Request, confirm bool) {
	provider, isFake := s.Payments.(*FakeProvider)
	payment, found, err := Payment{}, false, error(nil)
	if isFake {
		payment, found, err = s.Store.PaymentByRef(r.URL.Query().Get("ref"))
	}
	if err != nil || !found {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	plan, _ := planByID(payment.Plan)
	if confirm {
		body := []byte(`{"ref":"` + payment.Ref + `","status":"paid"}`)
		if status := s.settle(http.Header{FakeSignatureHeader: {provider.Sign(body)}}, body); status != http.StatusNoContent {
			w.WriteHeader(status)
			return
		}
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if confirm {
		fmt.Fprintf(w, fakePayDoneHTML, html.EscapeString(plan.Name))
		return
	}
	fmt.Fprintf(w, fakePayHTML, html.EscapeString(plan.Name), plan.Price(), plan.Days, url.QueryEscape(payment.Ref))
}

const fakePayStyle = `<meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<style>body{font:16px/1.5 -apple-system,"PingFang SC",sans-serif;max-width:420px;margin:48px auto;padding:0 16px}
button{font:inherit;padding:10px 20px;border-radius:8px;border:0;background:#c2410c;color:#fff}
button:disabled{opacity:.6}
small{color:#667085}</style>`

const fakePayHTML = `<!doctype html><html lang="zh-Hans"><head>` + fakePayStyle + `<title>测试支付</title></head><body>
<h1>测试支付</h1>
<p id="order">%s，%s，%d 天</p>
<form method="post" action="/fake-pay/confirm?ref=%s"><button id="pay" type="submit">支付（测试，不扣款）</button></form>
<p><small>这是替身支付页，不会收取任何费用。</small></p>
</body></html>`

const fakePayDoneHTML = `<!doctype html><html lang="zh-Hans"><head>` + fakePayStyle + `<title>支付成功</title></head><body>
<h1 id="done">支付成功</h1>
<p>%s 已开通。回到扩展即可看到会员状态。</p>
</body></html>`
