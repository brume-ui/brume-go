package auth

import (
	"context"
	"sync"
	"time"
)

// Throttle limits failed sign-in attempts per key (Laravel's RateLimiter as
// brume-laravel's login uses it). Brume checks TooMany before trying the
// password, calls Hit after a refusal and Clear after a success.
//
// The default, NewMemoryThrottle, keeps the counters in the process: a
// deployment with several instances should supply one backed by shared
// storage (Redis, the database) so the limit holds across instances.
//
// Keys are "brume-login:" + sha256 hex of the lowercased login + "|" + client
// IP, so every key has a fixed size. Lowercasing is the only normalisation:
// logins differing in other ways (Unicode forms, say) count separately.
//
// Errors fail closed: when TooMany or Hit returns an error Brume logs it and
// answers the 500 page instead of the login result (Attempt is not called
// after a TooMany error). An error from Clear is only logged.
type Throttle interface {
	// TooMany reports whether key has used up its attempts, and how long
	// until it may try again.
	TooMany(ctx context.Context, key string) (bool, time.Duration, error)
	// Hit counts one failure for key and returns the count in the current
	// window and the time until the window ends. Brume itself ignores the
	// count and duration (it asks TooMany before each attempt); they are there
	// for custom limiters and their callers.
	Hit(ctx context.Context, key string) (count int, retryAfter time.Duration, err error)
	// Clear forgets key.
	Clear(ctx context.Context, key string) error
}

// MemoryThrottle is an in-process Throttle: max failures per key within a
// window of decay that starts at the first failure. Expired keys are swept
// at most once per decay period. It is safe for concurrent use, and its
// methods never return an error.
type MemoryThrottle struct {
	max   int
	decay time.Duration
	now   func() time.Time // replaced by this package's tests only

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
func (t *MemoryThrottle) TooMany(_ context.Context, key string) (bool, time.Duration, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.now()
	e, ok := t.entries[key]
	if !ok || !now.Before(e.resetAt) || e.count < t.max {
		return false, 0, nil
	}
	return true, e.resetAt.Sub(now), nil
}

// Hit implements Throttle.
func (t *MemoryThrottle) Hit(_ context.Context, key string) (int, time.Duration, error) {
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
	return e.count, e.resetAt.Sub(now), nil
}

// Clear implements Throttle.
func (t *MemoryThrottle) Clear(_ context.Context, key string) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.entries, key)
	return nil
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
