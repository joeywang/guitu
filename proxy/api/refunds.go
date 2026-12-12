package api

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"time"
)

const (
	// RefundWindow is how long after paying a payment can be refunded.
	RefundWindow = 7 * 24 * time.Hour
	// PaymentListLimit is how many of an account's newest payments are listed.
	PaymentListLimit = 20
)

// Receipt is one payment as its owner sees it.
type Receipt struct {
	Ref         string `json:"ref"`
	Plan        string `json:"plan"`
	AmountCents int64  `json:"amount_cents"`
	Days        int    `json:"days"`
	Status      string `json:"status"`
	PaidAt      int64  `json:"paid_at"`
	Refundable  bool   `json:"refundable"`
}

// refundable holds for a paid payment inside the window, on an account that was never refunded before.
func refundable(receipt Receipt, refundedBefore bool, now time.Time) bool {
	return receipt.Status == PaymentPaid && !refundedBefore && !now.After(time.Unix(receipt.PaidAt, 0).Add(RefundWindow))
}

func (s *Server) payments(w http.ResponseWriter, user User) {
	receipts, refundedBefore, err := s.Store.Receipts(user.ID, PaymentListLimit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal")
		return
	}
	for i := range receipts {
		receipts[i].Refundable = refundable(receipts[i], refundedBefore, s.Now())
	}
	writeJSON(w, http.StatusOK, map[string]any{"payments": receipts, "refund_days": int(RefundWindow / (24 * time.Hour))})
}

func (s *Server) refund(w http.ResponseWriter, r *http.Request, user User) {
	if s.Payments == nil {
		writeError(w, http.StatusServiceUnavailable, "payments_unavailable")
		return
	}
	var body struct{ Ref string }
	json.NewDecoder(r.Body).Decode(&body)
	begun, found, err := s.Store.BeginRefund(user.ID, body.Ref, s.Now())
	switch {
	case err != nil:
		writeError(w, http.StatusInternalServerError, "internal")
		return
	case !found:
		writeError(w, http.StatusNotFound, "not_found")
		return
	case !begun:
		writeError(w, http.StatusConflict, "not_refundable")
		return
	}
	// Only undo the reservation on an explicit refusal. A lost response or a
	// failed local commit must not invite another provider request.
	err = s.Payments.Refund(body.Ref)
	if errors.Is(err, ErrRefundRejected) {
		if cancelErr := s.Store.CancelRefund(body.Ref); cancelErr != nil {
			log.Print("refund rejection could not be recorded; reconciliation required")
			writeError(w, http.StatusInternalServerError, "internal")
			return
		}
		writeError(w, http.StatusBadGateway, "refund_failed")
		return
	}
	if err != nil || s.Store.FinishRefund(body.Ref) != nil {
		log.Print("refund awaiting provider confirmation or local reconciliation")
		writeJSON(w, http.StatusAccepted, map[string]string{"status": PaymentRefunding})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": PaymentRefunded})
}
