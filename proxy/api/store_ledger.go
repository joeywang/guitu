package api

import (
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// RecordReferral links a new account to the one that invited it. An account is invited at most once.
func (s *Store) RecordReferral(inviterID, inviteeID int64, now time.Time) error {
	_, err := s.db.Exec(
		`INSERT OR IGNORE INTO referrals (invitee_id, inviter_id, created_at)
		 SELECT ?, id, ? FROM users WHERE id = ? AND id != ?`,
		inviteeID, now.Unix(), inviterID, inviteeID)
	return err
}

type ReferralTerms struct {
	ActivationBytes int64
	Reward          time.Duration
	// The inviter is rewarded for at most RewardsPerWindow friends within Window; the friend always is.
	RewardsPerWindow int
	Window           time.Duration
}

// SettleReferral rewards an invited account and its inviter once the invited one has used enough, once however often it is called.
func (s *Store) SettleReferral(inviteeID int64, terms ReferralTerms, now time.Time) error {
	return s.inTx(func(tx *sql.Tx) error {
		var inviterID int64
		err := tx.QueryRow(`SELECT inviter_id FROM referrals WHERE invitee_id = ? AND activated_at = 0`, inviteeID).Scan(&inviterID)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		var used int64
		if err := tx.QueryRow(`SELECT COALESCE(SUM(bytes), 0) FROM usage_daily WHERE user_id = ?`, inviteeID).Scan(&used); err != nil {
			return err
		}
		if used < terms.ActivationBytes {
			return nil
		}
		var recentRewards int
		if err := tx.QueryRow(
			`SELECT COUNT(*) FROM referrals WHERE inviter_id = ? AND inviter_rewarded = 1 AND activated_at > ?`,
			inviterID, now.Add(-terms.Window).Unix()).Scan(&recentRewards); err != nil {
			return err
		}
		rewardInviter := recentRewards < terms.RewardsPerWindow
		if _, err := tx.Exec(`UPDATE referrals SET activated_at = ?, inviter_rewarded = ? WHERE invitee_id = ?`,
			now.Unix(), rewardInviter, inviteeID); err != nil {
			return err
		}
		if err := earnTime(tx, inviteeID, terms.Reward, "referral_friend", fmt.Sprintf("referral:%d:friend", inviteeID), now); err != nil {
			return err
		}
		if !rewardInviter {
			return nil
		}
		return earnTime(tx, inviterID, terms.Reward, "referral_inviter", fmt.Sprintf("referral:%d:inviter", inviteeID), now)
	})
}

// earnTime adds membership time to the end of what the account has and writes the ledger row for it.
func earnTime(tx *sql.Tx, userID int64, amount time.Duration, reason, ref string, now time.Time) error {
	seconds := int64(amount / time.Second)
	if _, err := tx.Exec(`INSERT INTO time_ledger (user_id, seconds, reason, ref, created_at) VALUES (?, ?, ?, ?, ?)`,
		userID, seconds, reason, ref, now.Unix()); err != nil {
		return err
	}
	return extendMembership(tx, userID, seconds, now)
}

func (s *Store) ReportedOn(userID int64, day string) (bool, error) {
	var rows int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM user_reports WHERE user_id = ? AND day = ?`, userID, day).Scan(&rows)
	return rows > 0, err
}

// SaveReport adds an account's one report for the day to the totals and rewards it; a second one that day is left out.
func (s *Store) SaveReport(userID int64, day string, viaNode bool, reports []UserReport, reward time.Duration, now time.Time) (stored bool, err error) {
	err = s.inTx(func(tx *sql.Tx) error {
		var already int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM user_reports WHERE user_id = ? AND day = ?`, userID, day).Scan(&already); err != nil {
			return err
		}
		if already > 0 {
			return nil
		}
		for _, report := range reports {
			if _, err := tx.Exec(
				`INSERT INTO user_reports (user_id, day, service_id, via_node, status, millis, reported_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
				userID, day, report.ServiceID, viaNode, report.Status, report.Millis, now.Unix()); err != nil {
				return err
			}
		}
		if err := earnTime(tx, userID, reward, "report", fmt.Sprintf("report:%d:%s", userID, day), now); err != nil {
			return err
		}
		stored = true
		return nil
	})
	return stored, err
}

// ReportTotals counts the user reports made after the given time, by service.
func (s *Store) ReportTotals(since time.Time) (map[string]ReportTotals, error) {
	rows, err := s.db.Query(
		`SELECT service_id,
		        COALESCE(SUM(via_node = 0), 0), COALESCE(SUM(via_node = 0 AND status = 'blocked'), 0),
		        COALESCE(SUM(via_node = 1), 0), COALESCE(SUM(via_node = 1 AND status = 'unlocked'), 0)
		 FROM user_reports WHERE reported_at > ? GROUP BY service_id`, since.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	totals := map[string]ReportTotals{}
	for rows.Next() {
		var entry ReportTotals
		if err := rows.Scan(&entry.ServiceID, &entry.Direct, &entry.DirectBlocked, &entry.ViaNode, &entry.ViaNodeUnlocked); err != nil {
			return nil, err
		}
		totals[entry.ServiceID] = entry
	}
	return totals, rows.Err()
}

const ledgerReasonAd = "ad"

func (s *Store) AdRewardsSince(userID int64, since time.Time) (int, error) {
	var count int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM time_ledger WHERE user_id = ? AND reason = ? AND created_at >= ?`,
		userID, ledgerReasonAd, since.Unix()).Scan(&count)
	return count, err
}

// RewardAdView adds the reward for one view, once however often it is called, unless the account has had its share since the given time.
func (s *Store) RewardAdView(userID int64, ref string, reward time.Duration, limit int, since, now time.Time) (rewarded bool, err error) {
	err = s.inTx(func(tx *sql.Tx) error {
		var already, count int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM time_ledger WHERE ref = ?`, ref).Scan(&already); err != nil {
			return err
		}
		if already > 0 {
			rewarded = true
			return nil
		}
		if err := tx.QueryRow(`SELECT COUNT(*) FROM time_ledger WHERE user_id = ? AND reason = ? AND created_at >= ?`,
			userID, ledgerReasonAd, since.Unix()).Scan(&count); err != nil {
			return err
		}
		if count >= limit {
			return nil
		}
		if err := earnTime(tx, userID, reward, ledgerReasonAd, ref, now); err != nil {
			return err
		}
		rewarded = true
		return nil
	})
	return rewarded, err
}

// Earned gives everything the account has earned in seconds, and its newest ledger entries up to the limit.
func (s *Store) Earned(userID int64, limit int) (total int64, entries []EarnedEntry, err error) {
	if err := s.db.QueryRow(`SELECT COALESCE(SUM(seconds), 0) FROM time_ledger WHERE user_id = ?`, userID).Scan(&total); err != nil {
		return 0, nil, err
	}
	rows, err := s.db.Query(
		`SELECT reason, seconds, created_at FROM time_ledger WHERE user_id = ? ORDER BY created_at DESC, id DESC LIMIT ?`, userID, limit)
	if err != nil {
		return 0, nil, err
	}
	defer rows.Close()
	entries = []EarnedEntry{}
	for rows.Next() {
		var entry EarnedEntry
		if err := rows.Scan(&entry.Reason, &entry.Seconds, &entry.At); err != nil {
			return 0, nil, err
		}
		entries = append(entries, entry)
	}
	return total, entries, rows.Err()
}

type ReferralSummary struct {
	Invited       int64
	Rewarded      int64
	EarnedSeconds int64
}

func (s *Store) ReferralSummary(userID int64) (ReferralSummary, error) {
	var summary ReferralSummary
	err := s.db.QueryRow(
		`SELECT COUNT(*), COALESCE(SUM(inviter_rewarded), 0),
		        (SELECT COALESCE(SUM(seconds), 0) FROM time_ledger WHERE user_id = ?)
		 FROM referrals WHERE inviter_id = ?`, userID, userID).
		Scan(&summary.Invited, &summary.Rewarded, &summary.EarnedSeconds)
	return summary, err
}
