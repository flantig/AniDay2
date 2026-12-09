package commands

import (
	"sync"
	"time"

	"github.com/flantig/AniDay2/submitapi"
)

const (
	maxFailedAttempts   = 5
	failedAttemptWindow = time.Hour
	maxAttemptKeys      = 10_000
)

// attemptCounted lists the outcomes that use up a failed attempt: each one
// cost a download, a decode or a DB write. daily_limit, account_too_new and
// busy are cheap to answer, so they never count.
var attemptCounted = map[string]bool{
	submitapi.StatusInvalidImage:     true,
	submitapi.StatusUnsupportedImage: true,
	submitapi.StatusTooLarge:         true,
	submitapi.StatusDuplicate:        true,
	submitapi.StatusError:            true,
}

// failedAttempts is an in-memory rolling window of failed submissions per
// submitter ID, shared by Discord and the web through SubmitImage. The zero
// value is ready to use. Memory is bounded: idle IDs are swept at least once
// per window, and at maxAttemptKeys the ID with the oldest failure goes.
type failedAttempts struct {
	mu        sync.Mutex
	byID      map[string][]time.Time
	lastSweep time.Time
}

// blocked reports whether id already has maxFailedAttempts failures inside
// the window ending at now.
func (f *failedAttempts) blocked(id string, now time.Time) bool {
	f.mu.Lock()
	defer f.mu.Unlock()

	return len(recent(f.byID[id], now)) >= maxFailedAttempts
}

// record notes one failure for id at now when status is in attemptCounted.
// It prunes id's old entries, sweeps every idle ID once per window, and
// evicts the stalest ID when a new one would pass maxAttemptKeys.
func (f *failedAttempts) record(id, status string, now time.Time) {
	if !attemptCounted[status] {
		return
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	if f.byID == nil || now.Sub(f.lastSweep) >= failedAttemptWindow {
		f.sweep(now)
	}
	if _, known := f.byID[id]; !known && len(f.byID) >= maxAttemptKeys {
		f.evictStalest()
	}
	f.byID[id] = append(recent(f.byID[id], now), now)
}

// sweep drops every ID whose failures have all left the window. Caller
// holds f.mu.
func (f *failedAttempts) sweep(now time.Time) {
	if f.byID == nil {
		f.byID = make(map[string][]time.Time)
	}
	for id, ts := range f.byID {
		if len(recent(ts, now)) == 0 {
			delete(f.byID, id)
		}
	}
	f.lastSweep = now
}

// evictStalest removes the ID whose latest failure is oldest. It is O(IDs)
// but only runs when the map is full of IDs failing within the last hour.
// Caller holds f.mu.
func (f *failedAttempts) evictStalest() {
	var stalest string
	var at time.Time
	for id, ts := range f.byID {
		if last := ts[len(ts)-1]; stalest == "" || last.Before(at) {
			stalest, at = id, last
		}
	}
	delete(f.byID, stalest)
}

// recent returns the suffix of ts (ascending) still inside the window.
func recent(ts []time.Time, now time.Time) []time.Time {
	cutoff := now.Add(-failedAttemptWindow)
	for len(ts) > 0 && !ts[0].After(cutoff) {
		ts = ts[1:]
	}

	return ts
}
