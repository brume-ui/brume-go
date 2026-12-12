package auth

import (
	"sync"
	"time"
)

// Throttle limits failed sign-in attempts per key (Laravel's RateLimiter as
// brume-laravel's login uses it). Brume checks TooMany before trying the
// password, calls Hit after a failure and Clear after a success.
//
// The default, NewMemoryThrottle, keeps the counters in the process: a
// deployment with several instances should supply one backed by shared
// storage (Redis, the database) so the limit holds across instances.
//
// Keys are "brume-login:" + sha256 hex of the lowercased login + "|" + client
// IP, so every key has a fixed size. Lowercasing is the only normalisation:
// logins differing in other ways (Unicode forms, say) count separately.
type Throttle interface {
	// TooMany reports whether key has used up its attempts, and how long
	// until it may try again.
	TooMany(key string) (bool, time.Duration)
	// Hit counts one failure for key and returns the count in the current
	// window and the time until the window ends. Brume itself ignores the
	// return values (it asks TooMany before each attempt); they are there for
	// custom limiters and their callers.
	Hit(key string) (count int, retryAfter time.Duration)
	// Clear forgets key.
	Clear(key string)
}

// MemoryThrottle is an in-process Throttle: max failures per key within a
// window of decay that starts at the first failure. Expired keys are swept
// at most once per decay period. It is safe for concurrent use.
type MemoryThrottle struct {
	max   int
	decay time.Duration
	now   func() time.Time

	mu        sync.Mutex
	entries   map[string]throttleEntry
	lastSweep time.Time
}

type throttleEntry struct {
	count   int
	resetAt time.Time
}

// NewMemoryThrottle allows max failures per key every decay.
func NewMemoryThrottle(max int, decay time.Duration) *MemoryThrottle {
	return &MemoryThrottle{max: max, decay: decay, now: time.Now, entries: map[string]throttleEntry{}}
}

// TooMany implements Throttle.
func (t *MemoryThrottle) TooMany(key string) (bool, time.Duration) {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.now()
	e, ok := t.entries[key]
	if !ok || !now.Before(e.resetAt) {
		return false, 0
	}
	if e.count < t.max {
		return false, 0
	}
	return true, e.resetAt.Sub(now)
}

// Hit implements Throttle.
func (t *MemoryThrottle) Hit(key string) (int, time.Duration) {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.now()
	t.sweep(now)
	e, ok := t.entries[key]
	if !ok || !now.Before(e.resetAt) {
		e = throttleEntry{resetAt: now.Add(t.decay)}
	}
	e.count++
	t.entries[key] = e
	return e.count, e.resetAt.Sub(now)
}

// Clear implements Throttle.
func (t *MemoryThrottle) Clear(key string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.entries, key)
}

// sweep drops expired entries, at most once per decay period. t.mu is held.
func (t *MemoryThrottle) sweep(now time.Time) {
	if now.Sub(t.lastSweep) < t.decay {
		return
	}
	t.lastSweep = now
	for k, e := range t.entries {
		if !now.Before(e.resetAt) {
			delete(t.entries, k)
		}
	}
}

// SetClock replaces the clock (time.Now by default); for tests. Call it
// before the throttle is in use.
func (t *MemoryThrottle) SetClock(now func() time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.now = now
}
