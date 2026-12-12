package auth

import (
	"context"
	"sync"
	"testing"
	"time"
)

var ctx = context.Background()

type fakeClock struct{ t time.Time }

func (c *fakeClock) now() time.Time      { return c.t }
func (c *fakeClock) add(d time.Duration) { c.t = c.t.Add(d) }
func newClockedThrottle(max int, decay time.Duration) (*MemoryThrottle, *fakeClock) {
	c := &fakeClock{t: time.Unix(1_700_000_000, 0)}
	th := NewMemoryThrottle(max, decay)
	th.setClock(c.now)
	return th, c
}

func hit(t *testing.T, th *MemoryThrottle, key string) (int, time.Duration) {
	t.Helper()
	n, retry, err := th.Hit(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	return n, retry
}

func tooMany(t *testing.T, th *MemoryThrottle, key string) (bool, time.Duration) {
	t.Helper()
	too, retry, err := th.TooMany(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	return too, retry
}

func TestMemoryThrottleCountsAndDecays(t *testing.T) {
	th, clock := newClockedThrottle(5, time.Minute)
	for i := 1; i <= 4; i++ {
		if n, _ := hit(t, th, "k"); n != i {
			t.Fatalf("hit %d counted %d", i, n)
		}
		if too, _ := tooMany(t, th, "k"); too {
			t.Fatalf("too many after %d hits", i)
		}
	}
	clock.add(20 * time.Second)
	n, retry := hit(t, th, "k")
	if n != 5 || retry != 40*time.Second {
		t.Fatalf("5th hit: %d %v (the window starts at the first hit)", n, retry)
	}
	too, retry := tooMany(t, th, "k")
	if !too || retry != 40*time.Second {
		t.Fatalf("TooMany after 5: %v %v", too, retry)
	}
	if too, _ := tooMany(t, th, "other"); too {
		t.Error("keys must be independent")
	}
	clock.add(40 * time.Second)
	if too, _ := tooMany(t, th, "k"); too {
		t.Error("still blocked after the decay")
	}
	if n, retry := hit(t, th, "k"); n != 1 || retry != time.Minute {
		t.Errorf("hit after decay: %d %v", n, retry)
	}
}

func TestMemoryThrottleClear(t *testing.T) {
	th, _ := newClockedThrottle(2, time.Minute)
	hit(t, th, "k")
	hit(t, th, "k")
	if too, _ := tooMany(t, th, "k"); !too {
		t.Fatal("expected too many")
	}
	if err := th.Clear(ctx, "k"); err != nil {
		t.Fatal(err)
	}
	if too, _ := tooMany(t, th, "k"); too {
		t.Error("Clear did not reset the key")
	}
}

func TestMemoryThrottleSweepsExpired(t *testing.T) {
	th, clock := newClockedThrottle(5, time.Minute)
	for _, k := range []string{"a", "b", "c"} {
		hit(t, th, k)
	}
	clock.add(2 * time.Minute)
	hit(t, th, "d") // triggers the sweep: a, b and c expired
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
				_, _, _ = th.Hit(ctx, "k")
				_, _, _ = th.TooMany(ctx, "k")
			}
		}()
	}
	wg.Wait()
	if n, _ := hit(t, th, "k"); n != 501 {
		t.Errorf("count %d, want 501", n)
	}
}

// MemoryThrottle satisfies Throttle.
var _ Throttle = (*MemoryThrottle)(nil)
