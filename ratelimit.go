package main

import (
	"sync"
	"time"
)

// rateLimiter tracks per-key hits within a rolling window using a simple
// bucketed counter. Memory bound: entries idle for > 2× window are evicted on
// the next Allow call for any key (opportunistic GC).
type rateLimiter struct {
	max    int
	window time.Duration

	mu      sync.Mutex
	hits    map[string][]time.Time
	lastGC  time.Time
}

func newRateLimiter(max int, window time.Duration) *rateLimiter {
	return &rateLimiter{
		max:    max,
		window: window,
		hits:   make(map[string][]time.Time),
		lastGC: time.Now(),
	}
}

// Allow returns (ok, retryAfter). If ok is false, retryAfter is the duration
// until the oldest hit in the window falls out and the caller can try again.
func (r *rateLimiter) Allow(key string) (bool, time.Duration) {
	now := time.Now()
	cutoff := now.Add(-r.window)

	r.mu.Lock()
	defer r.mu.Unlock()

	// Opportunistic sweep: every 5 minutes, drop stale buckets.
	if now.Sub(r.lastGC) > 5*time.Minute {
		for k, ts := range r.hits {
			if len(ts) == 0 || ts[len(ts)-1].Before(cutoff) {
				delete(r.hits, k)
			}
		}
		r.lastGC = now
	}

	// Trim this key's hits to the window.
	ts := r.hits[key]
	trimmed := ts[:0]
	for _, t := range ts {
		if t.After(cutoff) {
			trimmed = append(trimmed, t)
		}
	}

	if len(trimmed) >= r.max {
		wait := trimmed[0].Sub(cutoff)
		r.hits[key] = trimmed
		return false, wait
	}

	trimmed = append(trimmed, now)
	r.hits[key] = trimmed
	return true, 0
}
