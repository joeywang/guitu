// Package api is the Guitu control plane: sign in, accounts, node credentials and usage.
package api

import (
	"database/sql"
	"errors"
	"time"

	_ "modernc.org/sqlite"
)

const maxCodeAttempts = 5

const schema = `
CREATE TABLE IF NOT EXISTS users (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  email TEXT NOT NULL UNIQUE,
  member_until INTEGER NOT NULL DEFAULT 0,
  created_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS login_codes (
  email TEXT PRIMARY KEY,
  code_hash TEXT NOT NULL,
  expires_at INTEGER NOT NULL,
  attempts INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS sessions (
  token_hash TEXT PRIMARY KEY,
  user_id INTEGER NOT NULL REFERENCES users(id),
  expires_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS usage_daily (
  user_id INTEGER NOT NULL,
  day TEXT NOT NULL,
  bytes INTEGER NOT NULL,
  PRIMARY KEY (user_id, day)
);
CREATE TABLE IF NOT EXISTS usage_batches (
  batch TEXT PRIMARY KEY,
  saved_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS probes (
  service_id TEXT NOT NULL,
  node TEXT NOT NULL,
  status TEXT NOT NULL,
  millis INTEGER NOT NULL,
  checked_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS probes_by_target ON probes (service_id, node, checked_at);
CREATE INDEX IF NOT EXISTS probes_by_node ON probes (node, checked_at, status);
CREATE TABLE IF NOT EXISTS payments (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  user_id INTEGER NOT NULL REFERENCES users(id),
  provider_ref TEXT NOT NULL UNIQUE,
  plan TEXT NOT NULL,
  amount_cents INTEGER NOT NULL,
  days INTEGER NOT NULL,
  status TEXT NOT NULL,
  created_at INTEGER NOT NULL,
  paid_at INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS outage_credits (
  day TEXT PRIMARY KEY,
  services TEXT NOT NULL,
  members INTEGER NOT NULL,
  created_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS referrals (
  invitee_id INTEGER PRIMARY KEY REFERENCES users(id),
  inviter_id INTEGER NOT NULL REFERENCES users(id),
  created_at INTEGER NOT NULL,
  activated_at INTEGER NOT NULL DEFAULT 0,
  inviter_rewarded INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS referrals_by_inviter ON referrals (inviter_id);
CREATE TABLE IF NOT EXISTS user_reports (
  user_id INTEGER NOT NULL REFERENCES users(id),
  day TEXT NOT NULL,
  service_id TEXT NOT NULL,
  via_node INTEGER NOT NULL,
  status TEXT NOT NULL,
  millis INTEGER NOT NULL,
  reported_at INTEGER NOT NULL,
  PRIMARY KEY (user_id, day, service_id)
);
CREATE INDEX IF NOT EXISTS user_reports_by_time ON user_reports (reported_at);
CREATE TABLE IF NOT EXISTS time_ledger (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  user_id INTEGER NOT NULL REFERENCES users(id),
  seconds INTEGER NOT NULL,
  reason TEXT NOT NULL,
  ref TEXT NOT NULL UNIQUE,
  created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS ledger_by_user ON time_ledger (user_id, created_at, id);`

type User struct {
	ID          int64
	Email       string
	MemberUntil time.Time
}

func (u User) Plan(now time.Time) string {
	if now.Before(u.MemberUntil) {
		return "member"
	}
	return "free"
}

type Store struct {
	db *sql.DB
}

func OpenStore(path string) (*Store, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	// One connection keeps SQLite writes serialized without busy errors.
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, err
	}
	return &Store{db: db}, nil
}

func (s *Store) Close() error { return s.db.Close() }

const secondsPerDay = 24 * 60 * 60

// inTx commits what work wrote only when it returns no error.
func (s *Store) inTx(work func(tx *sql.Tx) error) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := work(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// extendMembership adds time to the end of the membership, or to now when it has already ended.
func extendMembership(tx *sql.Tx, userID, seconds int64, now time.Time) error {
	_, err := tx.Exec(`UPDATE users SET member_until = MAX(member_until, ?) + ? WHERE id = ?`, now.Unix(), seconds, userID)
	return err
}

// SaveLoginCode replaces any earlier code for the email, so only the newest one works.
func (s *Store) SaveLoginCode(email, codeHash string, expiresAt time.Time) error {
	_, err := s.db.Exec(
		`INSERT INTO login_codes (email, code_hash, expires_at, attempts) VALUES (?, ?, ?, 0)
		 ON CONFLICT(email) DO UPDATE SET code_hash = excluded.code_hash, expires_at = excluded.expires_at, attempts = 0`,
		email, codeHash, expiresAt.Unix())
	return err
}

// ConsumeLoginCode reports whether the code is right, and spends it when it is.
// awaited says an unexpired code exists for the email, so a wrong one was a guess at something.
func (s *Store) ConsumeLoginCode(email, codeHash string, now time.Time) (matched, awaited bool, err error) {
	err = s.inTx(func(tx *sql.Tx) error {
		var storedHash string
		var expiresAt int64
		var attempts int
		err := tx.QueryRow(`SELECT code_hash, expires_at, attempts FROM login_codes WHERE email = ?`, email).
			Scan(&storedHash, &expiresAt, &attempts)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if now.Unix() >= expiresAt {
			return nil
		}
		awaited = true
		if attempts >= maxCodeAttempts {
			return nil
		}
		if storedHash != codeHash {
			_, err := tx.Exec(`UPDATE login_codes SET attempts = attempts + 1 WHERE email = ?`, email)
			return err
		}
		if _, err := tx.Exec(`DELETE FROM login_codes WHERE email = ?`, email); err != nil {
			return err
		}
		matched = true
		return nil
	})
	return matched, awaited, err
}

func (s *Store) FindOrCreateUser(email string, now time.Time) (user User, created bool, err error) {
	inserted, err := s.db.Exec(`INSERT INTO users (email, created_at) VALUES (?, ?) ON CONFLICT(email) DO NOTHING`,
		email, now.Unix())
	if err != nil {
		return User{}, false, err
	}
	added, _ := inserted.RowsAffected()
	user, err = s.scanUser(s.db.QueryRow(`SELECT id, email, member_until FROM users WHERE email = ?`, email))
	return user, added == 1, err
}

func (s *Store) GrantMembership(email string, until time.Time) error {
	result, err := s.db.Exec(`UPDATE users SET member_until = ? WHERE email = ?`, until.Unix(), email)
	if err != nil {
		return err
	}
	if changed, _ := result.RowsAffected(); changed == 0 {
		return errors.New("no user with that email")
	}
	return nil
}

func (s *Store) CreateSession(userID int64, tokenHash string, expiresAt time.Time) error {
	_, err := s.db.Exec(`INSERT INTO sessions (token_hash, user_id, expires_at) VALUES (?, ?, ?)`,
		tokenHash, userID, expiresAt.Unix())
	return err
}

func (s *Store) DeleteSession(tokenHash string) error {
	_, err := s.db.Exec(`DELETE FROM sessions WHERE token_hash = ?`, tokenHash)
	return err
}

func (s *Store) UserBySession(tokenHash string, now time.Time) (User, bool, error) {
	user, err := s.scanUser(s.db.QueryRow(
		`SELECT users.id, users.email, users.member_until FROM sessions
		 JOIN users ON users.id = sessions.user_id
		 WHERE sessions.token_hash = ? AND sessions.expires_at > ?`, tokenHash, now.Unix()))
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, false, nil
	}
	return user, err == nil, err
}

// AddUsage saves one node report whole or not at all, and only once per identifier, so a report
// the node sends again is never counted twice. A report without an identifier is always saved.
func (s *Store) AddUsage(batch string, bytesByUser map[int64]int64, now time.Time) error {
	return s.addUsageOn(batch, bytesByUser, day(now), now)
}

func (s *Store) addUsageOn(batch string, bytesByUser map[int64]int64, usageDay string, now time.Time) error {
	return s.inTx(func(tx *sql.Tx) error {
		// A node can retry a saved report after an arbitrarily long outage.
		// Keep its opaque ID for the lifetime of the totals it protects.
		if batch != "" {
			result, err := tx.Exec(`INSERT INTO usage_batches (batch, saved_at) VALUES (?, ?) ON CONFLICT(batch) DO NOTHING`, batch, now.Unix())
			if err != nil {
				return err
			}
			if n, err := result.RowsAffected(); err != nil || n == 0 {
				return err
			}
		}
		for userID, bytes := range bytesByUser {
			if _, err := tx.Exec(
				`INSERT INTO usage_daily (user_id, day, bytes) VALUES (?, ?, ?)
				 ON CONFLICT(user_id, day) DO UPDATE SET bytes = bytes + excluded.bytes`, userID, usageDay, bytes); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Store) UsageOn(userID int64, day string) (int64, error) {
	var bytes int64
	err := s.db.QueryRow(`SELECT bytes FROM usage_daily WHERE user_id = ? AND day = ?`, userID, day).Scan(&bytes)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return bytes, err
}

func (s *Store) scanUser(row *sql.Row) (User, error) {
	var user User
	var memberUntil int64
	if err := row.Scan(&user.ID, &user.Email, &memberUntil); err != nil {
		return User{}, err
	}
	user.MemberUntil = time.Unix(memberUntil, 0)
	return user, nil
}
