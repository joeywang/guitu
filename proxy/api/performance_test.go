package api

import (
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"guitu/proxy"
)

func perfStore(t *testing.T) *Store {
	t.Helper()
	s, err := OpenStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func checkSearch(t *testing.T, s *Store, want, query string, args ...any) {
	t.Helper()
	rows, err := s.db.Query("EXPLAIN QUERY PLAN "+query, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var plan string
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		plan += detail + "\n"
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(plan, want) || strings.Contains(plan, "TEMP B-TREE") {
		t.Errorf("want %s without sorting; got %s", want, plan)
	}
}

func TestNodeHistoryRange(t *testing.T) {
	s := perfStore(t)
	now := time.Unix(2000, 0)
	cutoff := now.Add(-NodeFailureWindow)
	b := NewStatusBoard(s)
	if b.unreachable("a", now) {
		t.Fatal("missing history excluded node")
	}
	if _, err := s.db.Exec(`WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<10000)
 INSERT INTO probes SELECT 'svc','other','ok',0,i FROM n`); err != nil {
		t.Fatal(err)
	}
	for i, status := range []string{proxy.ProbeUnlocked, proxy.ProbeError} {
		if err := s.RecordProbe("svc", "a", ProbeRecord{Status: status, CheckedAt: cutoff.Add(time.Duration(i) * time.Second)}); err != nil {
			t.Fatal(err)
		}
	}
	if !b.unreachable("a", now) {
		t.Fatal("included probe at exact cutoff")
	}
	checkSearch(t, s, "SEARCH probes USING COVERING INDEX probes_by_node (node=? AND checked_at>?)", `SELECT COALESCE(SUM(status = ?), 0), COUNT(*) FROM probes WHERE node = ? AND checked_at > ?`, proxy.ProbeError, "a", cutoff.Unix())
}

func TestAccountHistoryRange(t *testing.T) {
	s := perfStore(t)
	if _, err := s.db.Exec(`INSERT INTO users(id,email,created_at) VALUES(1,'a',0),(2,'b',0);
 INSERT INTO time_ledger(user_id,seconds,reason,ref,created_at) VALUES (1,10,'ad','a',5),(2,99,'ad','b',6),(1,20,'report','c',5),(1,5,'ad','d',4)`); err != nil {
		t.Fatal(err)
	}
	total, list, err := s.Earned(1, 1)
	if err != nil || total != 35 || len(list) != 1 || list[0].Seconds != 20 {
		t.Fatalf("earned: %d %v %v", total, list, err)
	}
	if n, err := s.AdRewardsSince(1, time.Unix(5, 0)); err != nil || n != 1 {
		t.Fatalf("ads: %d %v", n, err)
	}
	const want = "SEARCH time_ledger USING INDEX ledger_by_user (user_id=?"
	checkSearch(t, s, want, `SELECT COALESCE(SUM(seconds), 0) FROM time_ledger WHERE user_id = ?`, 1)
	checkSearch(t, s, want, `SELECT reason, seconds, created_at FROM time_ledger WHERE user_id = ? ORDER BY created_at DESC, id DESC LIMIT ?`, 1, 20)
	checkSearch(t, s, want+" AND created_at", `SELECT COUNT(*) FROM time_ledger WHERE user_id = ? AND reason = ? AND created_at >= ?`, 1, "ad", 5)
}

func TestHistoryIndexesOnReopen(t *testing.T) {
	path := t.TempDir() + "/old.db"
	for i := 0; i < 3; i++ {
		s, err := OpenStore(path)
		if err != nil {
			t.Fatal(err)
		}
		var n int
		err = s.db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type='index' AND name IN ('ledger_by_user','probes_by_node')`).Scan(&n)
		if err != nil || n != 2 {
			t.Fatalf("open %d: indexes %d %v", i, n, err)
		}
		if i == 0 {
			if _, err := s.db.Exec(`DROP INDEX ledger_by_user; DROP INDEX probes_by_node`); err != nil {
				t.Fatal(err)
			}
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSharedUptime(t *testing.T) {
	s := perfStore(t)
	b := NewStatusBoard(s)
	now := time.Unix(1000000, 0)
	var calls atomic.Int64
	b.countProbes = func(service, node, status string, since time.Time) (int64, int64, error) {
		calls.Add(1)
		return s.ProbeCounts(service, node, status, since)
	}
	b.record("svc", "a", ProbeRecord{Status: proxy.ProbeUnlocked, CheckedAt: now.Add(-UptimeWindow + time.Second)})
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			v, ok := b.latest("svc", "a", now)
			if !ok || v.Uptime == nil || *v.Uptime != 1 {
				t.Errorf("first: %+v", v)
			}
		})
	}
	wg.Wait()
	if calls.Load() != 1 {
		t.Errorf("cold queries: %d", calls.Load())
	}
	b.record("svc", "a", ProbeRecord{Status: proxy.ProbeError, CheckedAt: now})
	b.record("svc", "b", ProbeRecord{Status: proxy.ProbeError, CheckedAt: now})
	check := func(node string, at time.Time, n int64, ratio float64) {
		t.Helper()
		v, ok := b.latest("svc", node, at)
		if !ok || v.Status != proxy.ProbeError || v.Probes != n || v.Uptime == nil || *v.Uptime != ratio {
			t.Errorf("%s: %+v want %d %f", node, v, n, ratio)
		}
	}
	check("a", now, 2, 0.5)
	check("b", now, 1, 0)
	check("a", now.Add(29*time.Second), 2, 0.5)
	check("a", now.Add(30*time.Second), 1, 0)
	if calls.Load() != 4 {
		t.Errorf("queries: %d", calls.Load())
	}
}
func TestUptimeRetriesAfterError(t *testing.T) {
	s := perfStore(t)
	b := NewStatusBoard(s)
	now := time.Unix(1000000, 0)
	b.record("svc", "a", ProbeRecord{Status: proxy.ProbeUnlocked, CheckedAt: now})
	b.countProbes = func(string, string, string, time.Time) (int64, int64, error) {
		return 0, 0, errors.New("temporary failure")
	}
	if v, ok := b.latest("svc", "a", now); !ok || v.Status != proxy.ProbeUnlocked || v.Uptime != nil {
		t.Fatalf("failed aggregation: %+v", v)
	}
	b.countProbes = s.ProbeCounts
	if v, ok := b.latest("svc", "a", now); !ok || v.Uptime == nil || *v.Uptime != 1 {
		t.Fatalf("retry: %+v", v)
	}
}
