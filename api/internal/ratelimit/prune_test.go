package ratelimit

import (
	"fmt"
	"testing"
	"time"
)

// This test is inside the package so it can check how many keys are held.
func TestExpiredKeysAreDeleted(t *testing.T) {
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	l := New(1, time.Minute, func() time.Time { return now })
	for i := range pruneAt {
		l.Allow(fmt.Sprint(i))
	}

	now = now.Add(time.Minute)
	l.Allow("new")

	if n := len(l.windows); n != 1 {
		t.Errorf("limiter holds %d keys after their windows ended, want 1", n)
	}
}
