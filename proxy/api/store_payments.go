package api

import (
	"database/sql"
	"errors"
	"time"
)

const (
	PaymentPending = "pending"
	PaymentPaid    = "paid"
	// PaymentRefunded means the money went back and the paid days were taken off the membership.
	PaymentRefunded = "refunded"
	// PaymentRefunding means a refund was accepted and the provider has not yet confirmed returning the money.
	PaymentRefunding = "refunding"
)

type Payment struct {
	Ref    string
	UserID int64
	Plan   string
	Status string
}

func (s *Store) CreatePayment(userID int64, ref string, plan Plan, now time.Time) error {
	_, err := s.db.Exec(
		`INSERT INTO payments (user_id, provider_ref, plan, amount_cents, days, status, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		userID, ref, plan.ID, plan.PriceCents, plan.Days, PaymentPending, now.Unix())
	return err
}

func (s *Store) PaymentByRef(ref string) (Payment, bool, error) {
	payment := Payment{Ref: ref}
	err := s.db.QueryRow(`SELECT user_id, plan, status FROM payments WHERE provider_ref = ?`, ref).
		Scan(&payment.UserID, &payment.Plan, &payment.Status)
	if errors.Is(err, sql.ErrNoRows) {
		return Payment{}, false, nil
	}
	return payment, err == nil, err
}

// SettlePayment marks a checkout paid and adds its days to the membership, once however often it is called.
func (s *Store) SettlePayment(ref string, now time.Time) (found bool, err error) {
	err = s.inTx(func(tx *sql.Tx) error {
		var userID int64
		var days int
		var status string
		err := tx.QueryRow(`SELECT user_id, days, status FROM payments WHERE provider_ref = ?`, ref).Scan(&userID, &days, &status)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		// Only a checkout that was never paid can be settled, so a webhook that arrives again cannot revive a refunded payment.
		if status != PaymentPending {
			found = true
			return nil
		}
		if _, err := tx.Exec(`UPDATE payments SET status = ?, paid_at = ? WHERE provider_ref = ?`, PaymentPaid, now.Unix(), ref); err != nil {
			return err
		}
		if err := extendMembership(tx, userID, int64(days)*secondsPerDay, now); err != nil {
			return err
		}
		found = true
		return nil
	})
	return found, err
}

// Receipts lists the account's newest payments that were paid, and says whether any was ever refunded or is being refunded.
func (s *Store) Receipts(userID int64, limit int) (receipts []Receipt, refundedBefore bool, err error) {
	if err := s.db.QueryRow(`SELECT COUNT(*) > 0 FROM payments WHERE user_id = ? AND status IN (?, ?)`,
		userID, PaymentRefunded, PaymentRefunding).Scan(&refundedBefore); err != nil {
		return nil, false, err
	}
	rows, err := s.db.Query(
		`SELECT provider_ref, plan, amount_cents, days, status, paid_at FROM payments
		 WHERE user_id = ? AND status != ? ORDER BY paid_at DESC, id DESC LIMIT ?`, userID, PaymentPending, limit)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	receipts = []Receipt{}
	for rows.Next() {
		var receipt Receipt
		if err := rows.Scan(&receipt.Ref, &receipt.Plan, &receipt.AmountCents, &receipt.Days, &receipt.Status, &receipt.PaidAt); err != nil {
			return nil, false, err
		}
		receipts = append(receipts, receipt)
	}
	return receipts, refundedBefore, rows.Err()
}

// BeginRefund claims the account's one refund for this payment when the rule allows it, before any money moves.
func (s *Store) BeginRefund(userID int64, ref string, now time.Time) (begun, found bool, err error) {
	err = s.inTx(func(tx *sql.Tx) error {
		var status string
		var paidAt int64
		var refundedBefore bool
		err := tx.QueryRow(
			`SELECT status, paid_at, (SELECT COUNT(*) > 0 FROM payments WHERE user_id = ? AND status IN (?, ?))
			 FROM payments WHERE provider_ref = ? AND user_id = ?`, userID, PaymentRefunded, PaymentRefunding, ref, userID).
			Scan(&status, &paidAt, &refundedBefore)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if !refundable(Receipt{Status: status, PaidAt: paidAt}, refundedBefore, now) {
			found = true
			return nil
		}
		if _, err := tx.Exec(`UPDATE payments SET status = ? WHERE provider_ref = ?`, PaymentRefunding, ref); err != nil {
			return err
		}
		begun, found = true, true
		return nil
	})
	return begun, found, err
}

// FinishRefund records that the money went back and takes the payment's days off the membership, once.
func (s *Store) FinishRefund(ref string) error {
	return s.inTx(func(tx *sql.Tx) error {
		marked, err := tx.Exec(`UPDATE payments SET status = ? WHERE provider_ref = ? AND status = ?`, PaymentRefunded, ref, PaymentRefunding)
		if err != nil {
			return err
		}
		if changed, _ := marked.RowsAffected(); changed == 0 {
			return nil
		}
		_, err = tx.Exec(
			`UPDATE users SET member_until = member_until - (SELECT days FROM payments WHERE provider_ref = ?) * ?
			 WHERE id = (SELECT user_id FROM payments WHERE provider_ref = ?)`, ref, secondsPerDay, ref)
		return err
	})
}

// CancelRefund gives the payment back its paid state when the provider could not return the money.
func (s *Store) CancelRefund(ref string) error {
	_, err := s.db.Exec(`UPDATE payments SET status = ? WHERE provider_ref = ? AND status = ?`, PaymentPaid, ref, PaymentRefunding)
	return err
}
