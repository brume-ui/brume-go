package auth

import "time"

// setClock replaces the throttle's clock (time.Now by default). Test-only:
// it is not part of the exported API.
func (t *MemoryThrottle) setClock(now func() time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.now = now
}
