package ratelimit_test

import (
	"testing"
	"time"

	"github.com/samirahafezi/corkboard/api/internal/ratelimit"
)

type clock struct{ now time.Time }

func (c *clock) Now() time.Time { return c.now }

func newLimiter(limit int) (*ratelimit.Limiter, *clock) {
	c := &clock{now: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)}
	return ratelimit.New(limit, time.Minute, c.Now), c
}

func TestAllowsUpToTheLimitInAWindow(t *testing.T) {
	l, c := newLimiter(3)

	for i := range 3 {
		if ok, _ := l.Allow("a"); !ok {
			t.Fatalf("request %d was refused, want allowed", i+1)
		}
	}

	c.now = c.now.Add(20 * time.Second)
	ok, retryAfter := l.Allow("a")
	if ok {
		t.Fatal("request 4 was allowed, want refused")
	}
	if retryAfter != 40*time.Second {
		t.Errorf("retryAfter = %v, want 40s", retryAfter)
	}
}

func TestWindowResets(t *testing.T) {
	l, c := newLimiter(1)
	l.Allow("a")

	c.now = c.now.Add(time.Minute - time.Nanosecond)
	if ok, _ := l.Allow("a"); ok {
		t.Error("allowed just before the window ends, want refused")
	}

	c.now = c.now.Add(time.Nanosecond)
	if ok, _ := l.Allow("a"); !ok {
		t.Error("refused when the window ended, want allowed")
	}
}

func TestKeysAreCountedSeparately(t *testing.T) {
	l, _ := newLimiter(1)
	l.Allow("a")

	if ok, _ := l.Allow("b"); !ok {
		t.Error("key b was refused because of key a")
	}
}

// Run with -race: many goroutines share one limiter.
func TestConcurrentUse(t *testing.T) {
	l, _ := newLimiter(50)
	results := make(chan bool, 100)
	for range 100 {
		go func() {
			ok, _ := l.Allow("a")
			results <- ok
		}()
	}

	allowed := 0
	for range 100 {
		if <-results {
			allowed++
		}
	}
	if allowed != 50 {
		t.Errorf("%d of 100 requests allowed, want exactly 50", allowed)
	}
}
