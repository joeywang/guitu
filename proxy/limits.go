package proxy

import (
	"sync"
	"time"
)

// Throttle paces bytes to a steady rate. Idle time earns no credit, so a user
// cannot save up allowance and then burst.
type Throttle struct {
	mu          sync.Mutex
	bytesPerSec int64
	nextFree    time.Time
	now         func() time.Time
	sleep       func(time.Duration)
}

func NewThrottle(bytesPerSec int64, now func() time.Time, sleep func(time.Duration)) *Throttle {
	return &Throttle{bytesPerSec: bytesPerSec, now: now, sleep: sleep}
}

// Wait blocks until n more bytes may be sent.
func (t *Throttle) Wait(n int) {
	t.mu.Lock()
	now := t.now()
	if t.nextFree.Before(now) {
		t.nextFree = now
	}
	delay := t.nextFree.Sub(now)
	t.nextFree = t.nextFree.Add(time.Duration(n) * time.Second / time.Duration(t.bytesPerSec))
	t.mu.Unlock()
	if delay > 0 {
		t.sleep(delay)
	}
}

type slotRefusal int

const (
	slotGranted slotRefusal = iota
	nodeFull
	userFull
)

// tunnelSlots tracks open tunnels so the node can cap them overall and per user.
type tunnelSlots struct {
	mu     sync.Mutex
	open   int
	byUser map[string]int
}

func (s *tunnelSlots) acquire(userID string, maxTotal, maxPerUser int) slotRefusal {
	s.mu.Lock()
	defer s.mu.Unlock()
	if maxTotal > 0 && s.open >= maxTotal {
		return nodeFull
	}
	if maxPerUser > 0 && s.byUser[userID] >= maxPerUser {
		return userFull
	}
	if s.byUser == nil {
		s.byUser = map[string]int{}
	}
	s.open++
	s.byUser[userID]++
	return slotGranted
}

func (s *tunnelSlots) release(userID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.open--
	if s.byUser[userID]--; s.byUser[userID] <= 0 {
		delete(s.byUser, userID)
	}
}
