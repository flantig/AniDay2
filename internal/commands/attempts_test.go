package commands

import (
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/flantig/AniDay2/submitapi"
)

func TestFailedAttemptsWindowAndCountedStatuses(t *testing.T) {
	var f failedAttempts
	t0 := time.Date(2026, time.December, 8, 12, 0, 0, 0, time.UTC)

	for _, cheap := range []string{submitapi.StatusDailyLimit, submitapi.StatusAccountTooNew, submitapi.StatusBusy, submitapi.StatusOK} {
		for range maxFailedAttempts {
			f.record("u1", cheap, t0)
		}
	}
	if f.blocked("u1", t0) {
		t.Fatalf("cheap or successful outcomes must not count")
	}

	counted := []string{
		submitapi.StatusInvalidImage, submitapi.StatusUnsupportedImage, submitapi.StatusTooLarge,
		submitapi.StatusDuplicate, submitapi.StatusError,
	}
	for i, st := range counted {
		if f.blocked("u1", t0) {
			t.Fatalf("blocked after only %d failures", i)
		}
		f.record("u1", st, t0.Add(time.Duration(i)*time.Minute))
	}
	if !f.blocked("u1", t0.Add(59*time.Minute)) || f.blocked("u2", t0) {
		t.Fatalf("u1 should be blocked within the hour, u2 never")
	}
	if f.blocked("u1", t0.Add(time.Hour)) {
		t.Fatalf("the first failure leaves the window after one hour")
	}

	f.record("u3", submitapi.StatusError, t0.Add(3*time.Hour))
	if len(f.byID) != 1 {
		t.Fatalf("sweep kept %d IDs, want only u3", len(f.byID))
	}
}

func TestFailedAttemptsKeyCap(t *testing.T) {
	var f failedAttempts
	t0 := time.Date(2026, time.December, 8, 12, 0, 0, 0, time.UTC)
	for i := range maxAttemptKeys + 50 {
		f.record(strconv.Itoa(i), submitapi.StatusError, t0.Add(time.Duration(i)*time.Millisecond))
	}
	if len(f.byID) != maxAttemptKeys {
		t.Fatalf("tracked %d IDs, want cap %d", len(f.byID), maxAttemptKeys)
	}
	if _, ok := f.byID["0"]; ok {
		t.Fatalf("the stalest ID should have been evicted")
	}
}

// TestFailedAttemptsShareDiscordAndWeb fails five web submissions, then
// checks that both the web path and Discord /submit refuse the sixth with
// too_many_attempts, Discord before touching the CDN.
func TestFailedAttemptsShareDiscordAndWeb(t *testing.T) {
	sh := newSubmitHarness(t)
	bad := []byte("\x89PNG\r\n\x1a\nnot really a png at all")
	for i := range maxFailedAttempts {
		if res := sh.h.SubmitImage(context.Background(), serviceInput(bad, "12-08")); res.Status != submitapi.StatusInvalidImage {
			t.Fatalf("attempt %d status %q, want invalid_image", i+1, res.Status)
		}
	}

	if res := sh.h.SubmitImage(context.Background(), serviceInput(charPNG(t), "12-08")); res.Status != submitapi.StatusTooManyAttempts {
		t.Fatalf("web status %q, want too_many_attempts", res.Status)
	}

	cdn := &fakeCDN{body: charPNG(t)}
	useFakeCDN(t, cdn)
	if got, want := sh.submit(t, charUser, len(cdn.body)), submitMessage(submitapi.StatusTooManyAttempts, "", 0); got != want {
		t.Fatalf("Discord reply %q, want %q", got, want)
	}
	if cdn.hits.Load() != 0 {
		t.Fatalf("Discord path downloaded despite the attempt limit")
	}
}
