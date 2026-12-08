package anilist

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const maxRetryWait = 5 * time.Minute

type requestPacer struct {
	minInterval time.Duration
	disabled    bool

	mu     sync.Mutex
	nextAt time.Time
}

func newRequestPacer(minInterval time.Duration, disabled bool) *requestPacer {
	return &requestPacer{
		minInterval: minInterval,
		disabled:    disabled,
	}
}

// wait reserves the next non-overlapping send slot under mutex and sleeps
// outside the lock until that slot arrives, honoring context cancellation.
func (p *requestPacer) wait(ctx context.Context) error {
	if p.disabled || p.minInterval <= 0 {
		return nil
	}

	p.mu.Lock()
	now := time.Now()
	slot := p.nextAt
	if slot.Before(now) {
		slot = now
	}
	p.nextAt = slot.Add(p.minInterval)
	p.mu.Unlock()

	wait := time.Until(slot)
	if wait <= 0 {
		return nil
	}

	return sleepContext(ctx, wait)
}

// deferUntil advances nextAt monotonically to target when upstream rate-limit
// headers require a cooldown; never pulls an already-later deadline earlier.
func (p *requestPacer) deferUntil(target time.Time) {
	if p.disabled {
		return
	}

	p.mu.Lock()
	if target.After(p.nextAt) {
		p.nextAt = target
	}
	p.mu.Unlock()
}

// parseRateLimitWait extracts a cooldown from Retry-After (seconds or HTTP-date)
// or X-RateLimit-Reset when X-RateLimit-Remaining is "0". Reset values > 1e9
// are treated as Unix epoch seconds, smaller ones as relative seconds, clamped.
func parseRateLimitWait(h http.Header, now time.Time) time.Duration {
	if raw := strings.TrimSpace(h.Get("Retry-After")); raw != "" {
		if secs, err := strconv.Atoi(raw); err == nil {
			return clampWait(time.Duration(secs) * time.Second)
		}
		if ts, err := http.ParseTime(raw); err == nil {
			return clampWait(ts.Sub(now))
		}
	}

	if rem := strings.TrimSpace(h.Get("X-RateLimit-Remaining")); rem == "0" {
		if reset := strings.TrimSpace(h.Get("X-RateLimit-Reset")); reset != "" {
			if val, err := strconv.ParseInt(reset, 10, 64); err == nil {
				if val > 1_000_000_000 {
					return clampWait(time.Unix(val, 0).Sub(now))
				}
				return clampWait(time.Duration(val) * time.Second)
			}
		}
	}

	return 0
}

func clampWait(d time.Duration) time.Duration {
	if d < 0 {
		return 0
	}
	if d > maxRetryWait {
		return maxRetryWait
	}

	return d
}

func sleepContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}

	timer := time.NewTimer(d)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
