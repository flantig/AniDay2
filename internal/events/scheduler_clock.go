package events

import (
	"context"
	"log"
	"time"
)

// Start executes one immediate tick and then wakes via NextTickDelay (postDelay
// plus a 25ms cushion past each minute boundary) until ctx is canceled. Each
// tick runs under a 45-second timeout (schedulerTickCap) to avoid overlap.
func (s *Scheduler) Start(ctx context.Context) {
	s.runTick(ctx)

	timer := time.NewTimer(NextTickDelay(s.nowLocal(), s.PostDelay))
	defer timer.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			s.runTick(ctx)
			timer.Reset(NextTickDelay(s.nowLocal(), s.PostDelay))
		}
	}
}

func (s *Scheduler) runTick(parent context.Context) {
	ctx, cancel := context.WithTimeout(parent, schedulerTickCap)
	defer cancel()

	s.Tick(ctx)
}

// NextTickDelay computes the wait duration until the next postDelay boundary
// plus a 25ms wake cushion. Anchors minuteStart via instant arithmetic (Add) so
// fall-back DST passes stay monotonic, and compares uncushioned targets before
// adding schedulerWakeCushion so wakeups inside [offset, offset+25ms) advance.
func NextTickDelay(now time.Time, postDelay time.Duration) time.Duration {
	offset := clampSubMinuteDelay(postDelay)
	minuteStart := now.Add(-time.Duration(now.Second())*time.Second - time.Duration(now.Nanosecond()))
	baseTarget := minuteStart.Add(offset)

	for !baseTarget.After(now) {
		baseTarget = baseTarget.Add(time.Minute)
	}

	delay := baseTarget.Add(schedulerWakeCushion).Sub(now)
	if delay < schedulerMinDelay {
		return schedulerMinDelay
	}

	return delay
}

func clampSubMinuteDelay(d time.Duration) time.Duration {
	if d < 0 || d >= time.Minute {
		return 0
	}

	return d
}

// effectivePostHour resolves configuredHour in now.Location, advancing to the
// post-transition hour when spring-forward DST skips that wall-clock hour.
func effectivePostHour(now time.Time, configuredHour int) int {
	probe := time.Date(now.Year(), now.Month(), now.Day(), configuredHour, 0, 0, 0, now.Location())
	if probe.Hour() != configuredHour {
		return probe.Add(time.Hour).Hour()
	}

	return configuredHour
}

func (s *Scheduler) nowLocal() time.Time {
	now := time.Now()
	if s.Now != nil {
		now = s.Now()
	}
	if s.Location != nil {
		return now.In(s.Location)
	}

	return now.UTC()
}

func (s *Scheduler) logf(format string, args ...any) {
	if s.Logger != nil {
		s.Logger.Printf(format, args...)
		return
	}

	log.Printf(format, args...)
}
