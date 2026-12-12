package api

import (
	"database/sql"
	"errors"
	"strings"
	"time"
)

type ProbeRecord struct {
	Status    string
	Millis    int64
	CheckedAt time.Time
}

// ProbeCountsBetween is ProbeCounts for probes checked from one time up to, not including, another.
func (s *Store) ProbeCountsBetween(serviceID, node, status string, from, to time.Time) (matching, total int64, err error) {
	err = s.db.QueryRow(
		`SELECT COALESCE(SUM(status = ?), 0), COUNT(*) FROM probes
		 WHERE service_id = ? AND node = ? AND checked_at >= ? AND checked_at < ?`,
		status, serviceID, node, from.Unix(), to.Unix()).
		Scan(&matching, &total)
	return matching, total, err
}

// CreditOutageDay gives everyone whose membership ran through the end of that day the credit, once however often it is called.
func (s *Store) CreditOutageDay(day string, services []string, dayStart, now time.Time) error {
	return s.inTx(func(tx *sql.Tx) error {
		inserted, err := tx.Exec(`INSERT OR IGNORE INTO outage_credits (day, services, members, created_at) VALUES (?, ?, 0, ?)`,
			day, strings.Join(services, ","), now.Unix())
		if err != nil {
			return err
		}
		if added, _ := inserted.RowsAffected(); added == 0 {
			return nil
		}
		dayEnd := dayStart.Add(24 * time.Hour)
		credited, err := tx.Exec(`UPDATE users SET member_until = member_until + ? WHERE member_until >= ?`,
			int64(CreditPerOutageDay/time.Second), dayEnd.Unix())
		if err != nil {
			return err
		}
		members, _ := credited.RowsAffected()
		_, err = tx.Exec(`UPDATE outage_credits SET members = ? WHERE day = ?`, members, day)
		return err
	})
}

func (s *Store) OutageCredits(limit int) ([]outageCredit, error) {
	rows, err := s.db.Query(`SELECT day, services FROM outage_credits ORDER BY day DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var credits []outageCredit
	for rows.Next() {
		var credit outageCredit
		var services string
		if err := rows.Scan(&credit.Day, &services); err != nil {
			return nil, err
		}
		credit.Services = strings.Split(services, ",")
		credits = append(credits, credit)
	}
	return credits, rows.Err()
}

func (s *Store) RecordProbe(serviceID, node string, record ProbeRecord) error {
	_, err := s.db.Exec(`INSERT INTO probes (service_id, node, status, millis, checked_at) VALUES (?, ?, ?, ?, ?)`,
		serviceID, node, record.Status, record.Millis, record.CheckedAt.Unix())
	return err
}

func (s *Store) DeleteProbesBefore(cutoff time.Time) error {
	_, err := s.db.Exec(`DELETE FROM probes WHERE checked_at < ?`, cutoff.Unix())
	return err
}

func (s *Store) LatestProbe(serviceID, node string) (ProbeRecord, bool, error) {
	var record ProbeRecord
	var checkedAt int64
	err := s.db.QueryRow(
		`SELECT status, millis, checked_at FROM probes WHERE service_id = ? AND node = ?
		 ORDER BY checked_at DESC, rowid DESC LIMIT 1`, serviceID, node).
		Scan(&record.Status, &record.Millis, &checkedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return ProbeRecord{}, false, nil
	}
	record.CheckedAt = time.Unix(checkedAt, 0)
	return record, err == nil, err
}

// ProbeCounts returns how many probes ran since the given time and how many of them had the wanted status.
func (s *Store) ProbeCounts(serviceID, node, status string, since time.Time) (matching, total int64, err error) {
	err = s.db.QueryRow(
		`SELECT COALESCE(SUM(status = ?), 0), COUNT(*) FROM probes
		 WHERE service_id = ? AND node = ? AND checked_at > ?`, status, serviceID, node, since.Unix()).
		Scan(&matching, &total)
	return matching, total, err
}

// NodeProbeCounts is ProbeCounts across every service probed through one node.
func (s *Store) NodeProbeCounts(node, status string, since time.Time) (matching, total int64, err error) {
	err = s.db.QueryRow(
		`SELECT COALESCE(SUM(status = ?), 0), COUNT(*) FROM probes WHERE node = ? AND checked_at > ?`,
		status, node, since.Unix()).
		Scan(&matching, &total)
	return matching, total, err
}
