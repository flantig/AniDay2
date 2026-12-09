package commands

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/flantig/AniDay2/internal/media"
	"github.com/flantig/AniDay2/submitapi"
)

// snowflakeAt builds a Discord ID whose embedded creation time is t.
func snowflakeAt(t time.Time) string {
	return strconv.FormatUint(uint64(t.UnixMilli()-discordEpochMs)<<22, 10)
}

// serviceInput is a valid web-style submission of img for dayKey by charUser.
func serviceInput(img []byte, dayKey string) SubmitInput {
	return SubmitInput{
		DayKey:        dayKey,
		Image:         img,
		SubmitterID:   charUser,
		SubmitterName: "Tester",
		Source:        "web",
		Title:         "Frieren",
		MediaType:     "anime",
	}
}

func TestSnowflakeAndAccountAgeBoundary(t *testing.T) {
	got, err := snowflakeTime("175928847299117063")
	if err != nil || !got.Equal(time.Date(2016, time.April, 30, 11, 18, 25, 796e6, time.UTC)) {
		t.Fatalf("snowflakeTime = %v, %v", got, err)
	}

	created := time.Date(2026, time.September, 8, 15, 4, 5, 0, time.UTC)
	id := snowflakeAt(created)
	threeMonths := created.AddDate(0, 3, 0)
	if accountOldEnough(id, threeMonths.Add(-time.Second)) {
		t.Fatalf("3 months minus 1s should be too new")
	}
	if !accountOldEnough(id, threeMonths) {
		t.Fatalf("exactly 3 months should be old enough")
	}
	for _, bad := range []string{"", "u1", "-5", "99999999999999999999999"} {
		if accountOldEnough(bad, threeMonths) {
			t.Fatalf("unparsable id %q should fail closed", bad)
		}
	}
}

func TestSubmitImageRejectsNewAccount(t *testing.T) {
	sh := newSubmitHarness(t)
	in := serviceInput(charPNG(t), "12-08")
	in.SubmitterID = snowflakeAt(sh.h.Now().AddDate(0, -2, 0))

	if res := sh.h.SubmitImage(context.Background(), in); res.Status != submitapi.StatusAccountTooNew {
		t.Fatalf("status = %q, want account_too_new", res.Status)
	}
}

func TestSubmitImageDailyLimitResetsAtEasternMidnight(t *testing.T) {
	sh := newSubmitHarness(t)
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatalf("LoadLocation: %v", err)
	}
	now := time.Date(2026, time.December, 8, 23, 59, 59, 0, loc)
	sh.h.Location = loc
	sh.h.Now = func() time.Time { return now }

	first := sh.h.SubmitImage(context.Background(), serviceInput(charPNG(t), "12-08"))
	if first.Status != submitapi.StatusOK {
		t.Fatalf("first submit = %+v", first)
	}
	sub, _ := sh.db.GetSubmission(context.Background(), first.SubmissionID)
	if sub == nil || sub.SubmitDay != "2026-12-08" || sub.Source != "web" {
		t.Fatalf("stored submission = %+v", sub)
	}

	again := sh.h.SubmitImage(context.Background(), serviceInput(charPNG(t), "12-09"))
	if again.Status != submitapi.StatusDailyLimit || again.Message != submitMessage(submitapi.StatusDailyLimit, "", 0) {
		t.Fatalf("second submit same day = %+v", again)
	}

	now = now.Add(time.Second)
	if next := sh.h.SubmitImage(context.Background(), serviceInput(charPNG(t), "12-09")); next.Status != submitapi.StatusOK {
		t.Fatalf("submit after midnight = %+v", next)
	}
}

// TestSubmitImageCleansUpAfterParentCancel cancels the caller's context from
// inside a failing card post. SubmitImage must still delete the row and the
// staged file, because it works on WithoutCancel and cleans up on a fresh ctx.
func TestSubmitImageCleansUpAfterParentCancel(t *testing.T) {
	sh := newSubmitHarness(t)
	parent, cancel := context.WithCancel(context.Background())
	defer cancel()
	sh.h.ReviewPoster = func(string, *discordgo.MessageSend) (*discordgo.Message, error) {
		cancel()
		return nil, errors.New("discord down")
	}

	res := sh.h.SubmitImage(parent, serviceInput(charPNG(t), "12-08"))
	if res.Status != submitapi.StatusError {
		t.Fatalf("status = %q, want error", res.Status)
	}
	assertNoNewSubmission(t, sh, 0)
	if n := sh.pendingFiles(t); n != 0 {
		t.Fatalf("pending files = %d, want 0", n)
	}
}

func TestSubmitImageWaitsForDecodeSlot(t *testing.T) {
	sh := newSubmitHarness(t)
	release, ok := acquireDecodeSlot(context.Background())
	if !ok {
		t.Fatalf("could not take the free decode slot")
	}

	done := make(chan submitapi.Result, 1)
	go func() { done <- sh.h.SubmitImage(context.Background(), serviceInput(charPNG(t), "12-08")) }()

	select {
	case res := <-done:
		t.Fatalf("SubmitImage finished while the decode slot was held: %+v", res)
	case <-time.After(200 * time.Millisecond):
	}

	release()
	select {
	case res := <-done:
		if res.Status != submitapi.StatusOK {
			t.Fatalf("status after release = %+v", res)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("SubmitImage did not finish after the slot was released")
	}
}

func TestAcquireDecodeSlotGivesUpWhenContextEnds(t *testing.T) {
	release, _ := acquireDecodeSlot(context.Background())
	defer release()

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, ok := acquireDecodeSlot(ctx); ok {
		t.Fatalf("second acquire should fail while the slot is held")
	}
}

func TestEverySubmitStatusHasOneMessage(t *testing.T) {
	statuses := []string{
		submitapi.StatusOK, submitapi.StatusDisabled, submitapi.StatusInvalidDate,
		submitapi.StatusInvalidImage, submitapi.StatusUnsupportedImage, submitapi.StatusTooLarge,
		submitapi.StatusAccountTooNew, submitapi.StatusDailyLimit, submitapi.StatusDuplicate,
		submitapi.StatusQueueFull, submitapi.StatusUserPendingLimit, submitapi.StatusTooManyAttempts, submitapi.StatusBusy,
		submitapi.StatusError,
	}

	seen := map[string]string{}
	for _, st := range statuses {
		msg := submitMessage(st, "December 08", 7)
		if msg == "" {
			t.Fatalf("status %q has no message", st)
		}
		if prev, dup := seen[msg]; dup {
			t.Fatalf("statuses %q and %q share message %q", prev, st, msg)
		}
		seen[msg] = st
	}
}

func TestMediaRejectionMapping(t *testing.T) {
	cases := []struct {
		err     error
		status  string
		wantMsg string
	}{
		{media.ErrAnimatedWebP, submitapi.StatusUnsupportedImage, "Animated WebP isn't supported; please upload a still image."},
		{fmt.Errorf("%w: 9000x9000", media.ErrAnimationTooLarge), submitapi.StatusTooLarge, msgAnimTooLarge},
		{media.ErrOutputTooLarge, submitapi.StatusTooLarge, msgOutputTooLarge},
		{media.ErrInvalidImage, submitapi.StatusInvalidImage, submitMessage(submitapi.StatusInvalidImage, "", 0)},
		{fmt.Errorf("convert: %w", context.DeadlineExceeded), submitapi.StatusError, submitMessage(submitapi.StatusError, "", 0)},
	}
	for _, tc := range cases {
		res := mediaRejection(tc.err, "")
		if res.Status != tc.status || res.Message != tc.wantMsg {
			t.Fatalf("mediaRejection(%v) = %+v", tc.err, res)
		}
	}
}

// TestDecodeSlotFreedWhenConversionCancelled converts the reviewer's 25 KB
// APNG (300 1x1 frames on a 707x707 canvas, about 10 s of full-canvas work)
// under a 100 ms deadline: the slot must come back within one frame or so,
// and the cut-short conversion reports StatusError.
func TestDecodeSlotFreedWhenConversionCancelled(t *testing.T) {
	raw, err := os.ReadFile("testdata/slot_hog.png")
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	sh := newSubmitHarness(t)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()

	start := time.Now()
	_, _, res := sh.h.processImage(ctx, raw, "December 08")
	held := time.Since(start)
	t.Logf("decode slot held %v", held)

	if res.Status != submitapi.StatusError || held > 2*time.Second {
		t.Fatalf("status %q after %v, want error well under 2s", res.Status, held)
	}
	release, ok := acquireDecodeSlot(context.Background())
	if !ok {
		t.Fatalf("decode slot still held")
	}
	release()
}

// TestSweepOrphanedSubmissions ages one card-less pending row past orphanAge
// and checks the startup sweep removes both the row and its staged file.
func TestSweepOrphanedSubmissions(t *testing.T) {
	sh := newSubmitHarness(t)
	ctx := context.Background()
	sh.seed(t, "u-orphan", "sha-orphan", "12-08", "")
	if err := sh.h.Blobs.PutPending(ctx, "seed_sha-orphan", []byte("staged")); err != nil {
		t.Fatalf("PutPending: %v", err)
	}
	old := sh.h.Now().Add(-orphanAge - time.Minute).UTC().Format(time.RFC3339Nano)
	if _, err := sh.db.SQL().Exec(`UPDATE submissions SET created_at = ?`, old); err != nil {
		t.Fatalf("age row: %v", err)
	}

	if n, err := sh.h.SweepOrphanedSubmissions(ctx); err != nil || n != 1 {
		t.Fatalf("sweep = %d, %v; want 1", n, err)
	}
	if pending, _ := sh.db.ListPendingByDayKey(ctx, "12-08"); len(pending) != 0 || sh.pendingFiles(t) != 0 {
		t.Fatalf("left %d rows and %d files", len(pending), sh.pendingFiles(t))
	}
}

// TestDailyLimitAcrossDSTChanges walks the one-per-day boundary over the
// 23-hour spring-forward day and the 25-hour fall-back day in New York: the
// slot follows the local calendar date, not 24-hour spans.
func TestDailyLimitAcrossDSTChanges(t *testing.T) {
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatalf("LoadLocation: %v", err)
	}

	for _, day := range []time.Time{
		time.Date(2026, time.March, 8, 0, 0, 0, 0, loc),
		time.Date(2026, time.November, 1, 0, 0, 0, 0, loc),
	} {
		sh := newSubmitHarness(t)
		sh.h.Location = loc
		var now time.Time
		sh.h.Now = func() time.Time { return now }

		steps := []struct {
			at      time.Time
			dayKey  string
			want    string
			wantDay string
		}{
			{day.Add(-time.Second), "01-01", submitapi.StatusOK, day.AddDate(0, 0, -1).Format("2006-01-02")},
			{day, "01-02", submitapi.StatusOK, day.Format("2006-01-02")},
			{day.AddDate(0, 0, 1).Add(-time.Second), "01-03", submitapi.StatusDailyLimit, ""},
			{day.AddDate(0, 0, 1), "01-03", submitapi.StatusOK, day.AddDate(0, 0, 1).Format("2006-01-02")},
		}
		for _, st := range steps {
			now = st.at
			res := sh.h.SubmitImage(context.Background(), serviceInput(charPNG(t), st.dayKey))
			if res.Status != st.want {
				t.Fatalf("%s: status %q, want %q", st.at, res.Status, st.want)
			}
			if st.wantDay == "" {
				continue
			}
			if sub, _ := sh.db.GetSubmission(context.Background(), res.SubmissionID); sub == nil || sub.SubmitDay != st.wantDay {
				t.Fatalf("%s: stored submit_day %+v, want %s", st.at, sub, st.wantDay)
			}
		}
		if hours := day.AddDate(0, 0, 1).Sub(day).Hours(); hours == 24 {
			t.Fatalf("%s is not a DST transition day", day.Format("2006-01-02"))
		}
	}
}

// failReviewSaves makes the next n review message ID saves fail. RAISE(FAIL)
// keeps the counter update made earlier in the same statement, so each
// failed save uses up one.
func failReviewSaves(t *testing.T, sh *submitHarness, n int) {
	t.Helper()
	for _, stmt := range []string{
		`CREATE TABLE fail_review (n INTEGER NOT NULL)`,
		fmt.Sprintf(`INSERT INTO fail_review (n) VALUES (%d)`, n),
		`CREATE TRIGGER fail_review_save BEFORE UPDATE OF review_message_id ON submissions
		WHEN (SELECT n FROM fail_review) > 0
		BEGIN
			UPDATE fail_review SET n = n - 1;
			SELECT RAISE(FAIL, 'injected review save failure');
		END`,
	} {
		if _, err := sh.db.SQL().Exec(stmt); err != nil {
			t.Fatalf("inject failure: %v", err)
		}
	}
}

// TestReviewCardSaveRetry posts a card whose message ID save fails once (the
// retry records it and the submission stands) or twice (the card is deleted,
// the row and file are rolled back and the result is error).
func TestReviewCardSaveRetry(t *testing.T) {
	cases := []struct {
		failures   int
		want       string
		wantDelete bool
	}{
		{1, submitapi.StatusOK, false},
		{2, submitapi.StatusError, true},
	}
	for _, tc := range cases {
		sh := newSubmitHarness(t)
		failReviewSaves(t, sh, tc.failures)

		res := sh.h.SubmitImage(context.Background(), serviceInput(charPNG(t), "12-08"))
		if res.Status != tc.want {
			t.Fatalf("%d failures: status %q, want %q", tc.failures, res.Status, tc.want)
		}

		deleted := false
		for _, r := range sh.tr.snapshot() {
			deleted = deleted || (r.Method == http.MethodDelete && strings.HasSuffix(r.Path, "/channels/rev-ch/messages/msg-1"))
		}
		pending, _ := sh.db.ListPendingByDayKey(context.Background(), "12-08")
		if deleted != tc.wantDelete || (len(pending) == 0) != tc.wantDelete || (sh.pendingFiles(t) == 0) != tc.wantDelete {
			t.Fatalf("%d failures: card deleted %v, rows %d, files %d", tc.failures, deleted, len(pending), sh.pendingFiles(t))
		}
		if !tc.wantDelete && pending[0].ReviewMessageID != "msg-1" {
			t.Fatalf("retry did not record the message ID: %+v", pending[0])
		}
	}
}
