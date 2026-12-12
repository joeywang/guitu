package proxy

import (
	"sync"
	"time"
)

// Usage groups writes by UTC day at observation, not when the API becomes available.
type Usage struct {
	now  func() time.Time
	mu   sync.Mutex
	days map[time.Time]map[string]int64
}

func NewUsage() *Usage {
	return &Usage{now: time.Now, days: make(map[time.Time]map[string]int64)}
}

func (u *Usage) Add(userID string, n int64) {
	date := u.now().UTC().Truncate(24 * time.Hour)
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.days[date] == nil {
		u.days[date] = make(map[string]int64)
	}
	u.days[date][userID] += n
}

func totals(days map[time.Time]map[string]int64) map[string]int64 {
	counts := make(map[string]int64)
	for _, users := range days {
		for userID, n := range users {
			counts[userID] += n
		}
	}
	return counts
}

func (u *Usage) Snapshot() map[string]int64 {
	u.mu.Lock()
	defer u.mu.Unlock()
	return totals(u.days)
}

func (u *Usage) Drain() map[string]int64 { return totals(u.drainDays()) }

func (u *Usage) drainDays() map[time.Time]map[string]int64 {
	u.mu.Lock()
	defer u.mu.Unlock()
	drained := u.days
	u.days = make(map[time.Time]map[string]int64)
	return drained
}
