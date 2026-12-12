package api

import (
	"sync"
	"time"
)

// recentTimes remembers, by key, the times something happened within the last window.
type recentTimes struct {
	window time.Duration
	// sweepEvery is how often keys nobody asks about are dropped; zero sweeps on every call.
	sweepEvery time.Duration
	times      map[string][]time.Time
	sweptAt    time.Time
}

func newRecentTimes(window, sweepEvery time.Duration) recentTimes {
	return recentTimes{window: window, sweepEvery: sweepEvery, times: map[string][]time.Time{}}
}

// count gives how many times the key has within the window, and forgets its older ones.
func (r *recentTimes) count(key string, now time.Time) int {
	recent := r.within(key, now)
	if len(recent) == 0 {
		delete(r.times, key)
	} else {
		r.times[key] = recent
	}
	return len(recent)
}

func (r *recentTimes) add(key string, now time.Time) {
	r.times[key] = append(r.within(key, now), now)
}

func (r *recentTimes) within(key string, now time.Time) []time.Time {
	times := r.times[key]
	recent := times[:0]
	for _, at := range times {
		if now.Sub(at) < r.window {
			recent = append(recent, at)
		}
	}
	return recent
}

// sweep drops the keys whose times have all left the window, so a single call costs one lookup and not a pass over everything.
func (r *recentTimes) sweep(now time.Time) {
	if now.Sub(r.sweptAt) < r.sweepEvery {
		return
	}
	r.sweptAt = now
	for key := range r.times {
		r.count(key, now)
	}
}

// signInLimits holds the sign in throttles, which are lost when the API restarts.
// codesTo and wrongCodes are keyed by email; codesFrom and verifiesFrom by caller address.
type signInLimits struct {
	mu           sync.Mutex
	codesTo      recentTimes
	codesFrom    recentTimes
	wrongCodes   recentTimes
	verifiesFrom recentTimes
}

func newSignInLimits() *signInLimits {
	return &signInLimits{
		codesTo:      newRecentTimes(CodeRequestInterval, 0),
		codesFrom:    newRecentTimes(CodeNetworkAddressWindow, 0),
		wrongCodes:   newRecentTimes(WrongCodeWindow, CodeNetworkAddressWindow),
		verifiesFrom: newRecentTimes(CodeNetworkAddressWindow, CodeNetworkAddressWindow),
	}
}

// allowCodeRequest reports whether a code may be sent to the email for this caller now, and notes the send.
func (l *signInLimits) allowCodeRequest(email, callerHost string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.codesTo.sweep(now)
	l.codesFrom.sweep(now)
	if l.codesTo.count(email, now) > 0 {
		return false
	}
	if l.codesFrom.count(callerHost, now) >= CodeRequestsPerNetworkAddress {
		return false
	}
	l.codesTo.add(email, now)
	l.codesFrom.add(callerHost, now)
	return true
}

func (l *signInLimits) sweepAttempts(now time.Time) {
	l.wrongCodes.sweep(now)
	l.verifiesFrom.sweep(now)
}

// allowVerify reports whether this caller may try a sign in code now, and notes the attempt when it may.
func (l *signInLimits) allowVerify(callerHost string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sweepAttempts(now)
	if l.verifiesFrom.count(callerHost, now) >= VerifyAttemptsPerNetworkAddress {
		return false
	}
	l.verifiesFrom.add(callerHost, now)
	return true
}

// tooManyWrongCodes reports whether the email has used up its wrong guesses for the window.
func (l *signInLimits) tooManyWrongCodes(email string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sweepAttempts(now)
	return l.wrongCodes.count(email, now) >= WrongCodesPerEmail
}

func (l *signInLimits) noteWrongCode(email string, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sweepAttempts(now)
	l.wrongCodes.add(email, now)
}
