package providers

import (
	"context"
	"sync"
	"time"
)

// rateLimiter enforces a minimum spacing between calls to Wait. It's a
// simple process-wide throttle, not a true token bucket, but that's enough
// to stay under each provider's documented ceiling without an external
// dependency (AniList's degraded 30 req/min, MangaDex's ~5 req/sec,
// MangaUpdates' unspecified-but-please-be-nice limit).
type rateLimiter struct {
	mu       sync.Mutex
	minGap   time.Duration
	lastCall time.Time
}

func newRateLimiter(perMinute int) *rateLimiter {
	return &rateLimiter{minGap: time.Minute / time.Duration(perMinute)}
}

func (r *rateLimiter) Wait(ctx context.Context) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if !r.lastCall.IsZero() {
		if wait := r.minGap - time.Since(r.lastCall); wait > 0 {
			t := time.NewTimer(wait)
			defer t.Stop()
			select {
			case <-t.C:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
	}
	r.lastCall = time.Now()
	return nil
}
