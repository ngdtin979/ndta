package llm

import (
	"context"
	"sync"
	"time"
)

// RateLimiter bounds request rate across parallel orchestrator and swarm workers.
type RateLimiter struct {
	mu         sync.Mutex
	maxPerMin  int
	window     time.Duration
	timestamps []time.Time
}

// NewRateLimiter creates a sliding-window RPM limiter (non-positive disables limiting).
func NewRateLimiter(rpm int) *RateLimiter {
	return &RateLimiter{
		maxPerMin: rpm,
		window:    time.Minute,
	}
}

// Wait blocks until a request slot is available or ctx is canceled.
func (r *RateLimiter) Wait(ctx context.Context) error {
	if r == nil || r.maxPerMin <= 0 {
		return nil
	}

	for {
		r.mu.Lock()
		now := time.Now()
		cutoff := now.Add(-r.window)
		pruned := r.timestamps[:0]
		for _, ts := range r.timestamps {
			if ts.After(cutoff) {
				pruned = append(pruned, ts)
			}
		}
		r.timestamps = pruned

		if len(r.timestamps) < r.maxPerMin {
			r.timestamps = append(r.timestamps, now)
			r.mu.Unlock()
			return nil
		}

		waitFor := r.timestamps[0].Add(r.window).Sub(now) + 25*time.Millisecond
		r.mu.Unlock()

		if waitFor < 10*time.Millisecond {
			waitFor = 10 * time.Millisecond
		}
		timer := time.NewTimer(waitFor)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}
