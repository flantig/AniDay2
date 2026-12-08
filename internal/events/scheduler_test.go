package events_test

import (
	"testing"
	"time"
	_ "time/tzdata"

	"github.com/flantig/AniDay2/internal/events"
)

func TestNextTickDelayAndDSTTransitions(t *testing.T) {
	nyLoc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatalf("LoadLocation America/New_York: %v", err)
	}

	const delay10s = 10 * time.Second

	// 1. Before delay within the minute: 00:00:03 -> 00:00:10.025 (7.025s).
	before := time.Date(2026, time.December, 9, 0, 0, 3, 0, nyLoc)
	if got := events.NextTickDelay(before, delay10s); got != 7*time.Second+25*time.Millisecond {
		t.Fatalf("NextTickDelay(00:00:03) = %v, want 7.025s", got)
	}

	// 2. Inside wake cushion [10.000s, 10.025s): advances to next minute (>60s).
	for _, nsec := range []int{0, 10_000_000, 24_000_000} {
		inCushion := time.Date(2026, time.December, 9, 0, 0, 10, nsec, nyLoc)
		got := events.NextTickDelay(inCushion, delay10s)
		if got <= time.Minute {
			t.Fatalf("NextTickDelay(00:00:10.%09d) = %v, want > 60s", nsec, got)
		}
	}

	// 3. DST spring-forward: 2026-03-08 01:59:10.025 EST -> 60s later is 03:00:10.025 EDT.
	springNow := time.Date(2026, time.March, 8, 1, 59, 10, 25_000_000, nyLoc)
	springDelay := events.NextTickDelay(springNow, delay10s)
	if springDelay != time.Minute {
		t.Fatalf("NextTickDelay spring-forward = %v, want 1m0s", springDelay)
	}
	springTarget := springNow.Add(springDelay)
	if springTarget.Hour() != 3 || springTarget.Minute() != 0 || springTarget.Second() != 10 {
		t.Fatalf("spring-forward wakeup = %v, want 03:00:10.025 EDT", springTarget)
	}

	// 4. DST fall-back second pass: 2026-11-01 01:15:10.025 EST (-05:00) stays ~60s positive.
	fallSecondPass := time.Date(2026, time.November, 1, 0, 15, 10, 25_000_000, nyLoc).Add(2 * time.Hour)
	zoneName, offsetSec := fallSecondPass.Zone()
	if zoneName != "EST" || offsetSec != -5*3600 {
		t.Fatalf("expected EST (-05:00) on second 1 AM pass, got %s (%d)", zoneName, offsetSec)
	}
	fallDelay := events.NextTickDelay(fallSecondPass, delay10s)
	if fallDelay != time.Minute || fallDelay <= 0 {
		t.Fatalf("NextTickDelay fall-back second pass = %v, want 1m0s", fallDelay)
	}
}
