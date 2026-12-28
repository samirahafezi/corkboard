// Package ratelimit counts requests per key, such as an IP address, in fixed
// time windows. Counts live in memory, so each server process keeps its own.
package ratelimit

import (
	"sync"
	"time"
)

// pruneAt is how many keys the limiter holds before it deletes expired ones,
// so memory stays bounded.
const pruneAt = 10_000

// Limiter allows up to a set number of requests per key in each window.
// It is safe to use from many goroutines.
type Limiter struct {
	limit  int
	window time.Duration
	now    func() time.Time

	mu      sync.Mutex
	windows map[string]window
}

type window struct {
	start time.Time
	count int
}

// New returns a Limiter that allows limit requests per key in each period.
// now returns the current time; pass time.Now outside tests.
func New(limit int, period time.Duration, now func() time.Time) *Limiter {
	return &Limiter{limit: limit, window: period, now: now, windows: map[string]window{}}
}

// Allow counts a request for key. It reports whether the request is within
// the limit and, if it isn't, how long until the key's window resets.
func (l *Limiter) Allow(key string) (ok bool, retryAfter time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.now()
	w, found := l.windows[key]
	if !found || !now.Before(w.start.Add(l.window)) {
		if len(l.windows) >= pruneAt {
			l.pruneExpired(now)
		}
		w = window{start: now}
	}

	if w.count >= l.limit {
		return false, w.start.Add(l.window).Sub(now)
	}
	w.count++
	l.windows[key] = w
	return true, 0
}

// pruneExpired deletes windows that have ended. The caller holds l.mu.
func (l *Limiter) pruneExpired(now time.Time) {
	for key, w := range l.windows {
		if !now.Before(w.start.Add(l.window)) {
			delete(l.windows, key)
		}
	}
}
