package commands

import (
	"sync"
	"time"
)

const (
	DefaultSubmitRateLimit  = 5
	DefaultSubmitRateWindow = time.Hour
	defaultMaxTrackedUsers  = 10_000
)

// RateLimiter enforces a bounded in-memory sliding-window limit per user ID.
// Expired user buckets are swept periodically and whenever tracked users reach
// maxUsers so a Sybil flood of unique IDs cannot leak unbounded memory.
type RateLimiter struct {
	mu        sync.Mutex
	limit     int
	window    time.Duration
	maxUsers  int
	now       func() time.Time
	buckets   map[string][]time.Time
	lastSweep time.Time
}

// NewRateLimiter constructs a sliding-window limiter with limit calls per window.
// Non-positive limit or window fall back to DefaultSubmitRateLimit (5) and
// DefaultSubmitRateWindow (1 hour).
func NewRateLimiter(limit int, window time.Duration) *RateLimiter {
	if limit <= 0 {
		limit = DefaultSubmitRateLimit
	}
	if window <= 0 {
		window = DefaultSubmitRateWindow
	}

	return &RateLimiter{
		limit:    limit,
		window:   window,
		maxUsers: defaultMaxTrackedUsers,
		now:      time.Now,
		buckets:  make(map[string][]time.Time),
	}
}

// SetClock overrides the wall-clock source used by Allow for deterministic tests.
func (r *RateLimiter) SetClock(now func() time.Time) {
	if now == nil {
		return
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.now = now
}

// SetMaxUsers overrides the maximum tracked user cap (used in memory-bound tests).
func (r *RateLimiter) SetMaxUsers(maxUsers int) {
	if maxUsers <= 0 {
		return
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.maxUsers = maxUsers
}

// Len returns the number of user buckets currently retained in memory.
func (r *RateLimiter) Len() int {
	r.mu.Lock()
	defer r.mu.Unlock()

	return len(r.buckets)
}

// Allow checks whether userID may proceed under the sliding window. When allowed,
// records the attempt and returns (true, 0); otherwise returns (false, retryAfter)
// without consuming quota. Safe for concurrent use across goroutines.
func (r *RateLimiter) Allow(userID string) (bool, time.Duration) {
	r.mu.Lock()
	defer r.mu.Unlock()

	now := r.now().UTC()
	cutoff := now.Add(-r.window)

	if r.shouldSweep(now) {
		r.pruneAllLocked(cutoff)
		r.lastSweep = now
	}

	ts := pruneTimestamps(r.buckets[userID], cutoff)
	if len(ts) >= r.limit {
		r.buckets[userID] = ts
		retryAfter := ts[0].Add(r.window).Sub(now)
		if retryAfter < 0 {
			retryAfter = 0
		}
		return false, retryAfter
	}

	if _, exists := r.buckets[userID]; !exists && len(r.buckets) >= r.maxUsers {
		r.pruneAllLocked(cutoff)
		r.lastSweep = now
		if len(r.buckets) >= r.maxUsers {
			r.evictOldestLocked()
		}
	}

	if len(r.buckets) == 0 && r.lastSweep.IsZero() {
		r.lastSweep = now
	}
	ts = append(ts, now)
	r.buckets[userID] = ts
	return true, 0
}

// shouldSweep triggers a full bucket prune at least once every window/2 or
// immediately when tracked users reach maxUsers. Caller must hold r.mu.
func (r *RateLimiter) shouldSweep(now time.Time) bool {
	if len(r.buckets) == 0 {
		return false
	}
	if len(r.buckets) >= r.maxUsers {
		return true
	}
	if r.lastSweep.IsZero() {
		return false
	}

	return now.Sub(r.lastSweep) >= r.window/2
}

func (r *RateLimiter) pruneAllLocked(cutoff time.Time) {
	for uid, ts := range r.buckets {
		kept := pruneTimestamps(ts, cutoff)
		if len(kept) == 0 {
			delete(r.buckets, uid)
			continue
		}
		r.buckets[uid] = kept
	}
}

// evictOldestLocked removes the single bucket whose most recent event is oldest
// so tracked buckets stay strictly bounded even during an active Sybil flood.
func (r *RateLimiter) evictOldestLocked() {
	var (
		oldestUID string
		oldestAt  time.Time
		found     bool
	)

	for uid, ts := range r.buckets {
		if len(ts) == 0 {
			delete(r.buckets, uid)
			return
		}
		latest := ts[len(ts)-1]
		if !found || latest.Before(oldestAt) {
			oldestUID = uid
			oldestAt = latest
			found = true
		}
	}

	if found {
		delete(r.buckets, oldestUID)
	}
}

// pruneTimestamps drops leading entries at or before cutoff and copies survivors
// into a fresh slice so expired timestamps release backing-array memory.
// Assumes ts is sorted ascending because Allow appends monotonic UTC timestamps.
func pruneTimestamps(ts []time.Time, cutoff time.Time) []time.Time {
	if len(ts) == 0 {
		return nil
	}

	firstValid := 0
	for firstValid < len(ts) && !ts[firstValid].After(cutoff) {
		firstValid++
	}
	if firstValid == 0 {
		return ts
	}
	if firstValid >= len(ts) {
		return nil
	}

	kept := make([]time.Time, len(ts)-firstValid)
	copy(kept, ts[firstValid:])
	return kept
}
