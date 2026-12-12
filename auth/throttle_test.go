package auth

import (
	"sync"
	"testing"
	"time"
)

type fakeClock struct{ t time.Time }

func (c *fakeClock) now() time.Time      { return c.t }
func (c *fakeClock) add(d time.Duration) { c.t = c.t.Add(d) }
func newClockedThrottle(max int, decay time.Duration) (*MemoryThrottle, *fakeClock) {
	c := &fakeClock{t: time.Unix(1_700_000_000, 0)}
	th := NewMemoryThrottle(max, decay)
	th.now = c.now
	return th, c
}

func TestMemoryThrottleCountsAndDecays(t *testing.T) {
	th, clock := newClockedThrottle(5, time.Minute)
	for i := 1; i <= 4; i++ {
		if n, _ := th.Hit("k"); n != i {
			t.Fatalf("hit %d counted %d", i, n)
		}
		if too, _ := th.TooMany("k"); too {
			t.Fatalf("too many after %d hits", i)
		}
	}
	clock.add(20 * time.Second)
	n, retry := th.Hit("k")
	if n != 5 || retry != 40*time.Second {
		t.Fatalf("5th hit: %d %v (the window starts at the first hit)", n, retry)
	}
	too, retry := th.TooMany("k")
	if !too || retry != 40*time.Second {
		t.Fatalf("TooMany after 5: %v %v", too, retry)
	}
	if too, _ := th.TooMany("other"); too {
		t.Error("keys must be independent")
	}
	clock.add(40 * time.Second)
	if too, _ := th.TooMany("k"); too {
		t.Error("still blocked after the decay")
	}
	if n, retry := th.Hit("k"); n != 1 || retry != time.Minute {
		t.Errorf("hit after decay: %d %v", n, retry)
	}
}

func TestMemoryThrottleClear(t *testing.T) {
	th, _ := newClockedThrottle(2, time.Minute)
	th.Hit("k")
	th.Hit("k")
	if too, _ := th.TooMany("k"); !too {
		t.Fatal("expected too many")
	}
	th.Clear("k")
	if too, _ := th.TooMany("k"); too {
		t.Error("Clear did not reset the key")
	}
}

func TestMemoryThrottleSweepsExpired(t *testing.T) {
	th, clock := newClockedThrottle(5, time.Minute)
	for _, k := range []string{"a", "b", "c"} {
		th.Hit(k)
	}
	clock.add(2 * time.Minute)
	th.Hit("d") // triggers the sweep: a, b and c expired
	th.mu.Lock()
	n := len(th.entries)
	th.mu.Unlock()
	if n != 1 {
		t.Errorf("%d entries after sweep, want 1", n)
	}
}

func TestMemoryThrottleConcurrent(t *testing.T) {
	th := NewMemoryThrottle(1000, time.Minute)
	var wg sync.WaitGroup
	for range 50 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 10 {
				th.Hit("k")
				th.TooMany("k")
			}
		}()
	}
	wg.Wait()
	if n, _ := th.Hit("k"); n != 501 {
		t.Errorf("count %d, want 501", n)
	}
}
