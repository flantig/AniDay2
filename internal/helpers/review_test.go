package helpers_test

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/bwmarrin/discordgo"
	"github.com/flantig/AniDay2/internal/helpers"
	"github.com/flantig/AniDay2/internal/models"
	"github.com/flantig/AniDay2/internal/store"
)

func TestBuildEntryPayloadR2QuotaFailoverAndCloudOnlyError(t *testing.T) {
	ctx := context.Background()
	entry := models.Entry{
		DayKey:     "12-08",
		StorageKey: "12-December/08/abcdef012345.png",
		Title:      "Failover Test",
	}

	// Quota exceeded with local copy present falls back to attachment://<basename>.
	fallbackStore := &stubBlobStore{
		publicBaseURL: "https://cdn.example.com",
		tryURLErr:     store.ErrR2QuotaExceeded,
		data: map[string][]byte{
			entry.StorageKey: []byte("local-png-bytes"),
		},
	}

	payload, err := helpers.BuildEntryPayload(ctx, fallbackStore, entry, 0, 1, false)
	if err != nil {
		t.Fatalf("BuildEntryPayload failover: %v", err)
	}
	if payload.File == nil || payload.File.Name != "abcdef012345.png" {
		t.Fatalf("expected attachment abcdef012345.png, got %+v", payload.File)
	}
	raw, err := io.ReadAll(payload.File.Reader)
	if err != nil || string(raw) != "local-png-bytes" {
		t.Fatalf("unexpected attachment body %q err=%v", string(raw), err)
	}
	if payload.Embed.Image == nil || payload.Embed.Image.URL != "attachment://abcdef012345.png" {
		t.Fatalf("expected attachment:// image URL, got %+v", payload.Embed.Image)
	}

	// Cloud-only mode (quota exceeded and local file missing) wraps both causes.
	cloudOnlyStore := &stubBlobStore{
		publicBaseURL: "https://cdn.example.com",
		tryURLErr:     store.ErrR2QuotaExceeded,
	}

	_, err = helpers.BuildEntryPayload(ctx, cloudOnlyStore, entry, 0, 1, false)
	if err == nil {
		t.Fatalf("expected error when both R2 quota exceeded and local file missing")
	}
	if !strings.Contains(err.Error(), "r2 read quota exceeded and local fallback unavailable") {
		t.Fatalf("unexpected cloud-only error message: %v", err)
	}
	if !errors.Is(err, store.ErrR2QuotaExceeded) || !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected wrapped ErrR2QuotaExceeded and os.ErrNotExist, got %v", err)
	}
}

func TestBuildReviewRowAndParseReviewButtonID(t *testing.T) {
	enabled := helpers.BuildReviewRow(42, false)
	if len(enabled.Components) != 4 {
		t.Fatalf("expected 4 review buttons, got %d", len(enabled.Components))
	}

	wantActions := []struct {
		action string
		label  string
		style  discordgo.ButtonStyle
	}{
		{helpers.ReviewActionApprove, "Approve", discordgo.SuccessButton},
		{helpers.ReviewActionEdit, "Edit Details", discordgo.PrimaryButton},
		{helpers.ReviewActionSynopsis, "Edit Synopsis", discordgo.SecondaryButton},
		{helpers.ReviewActionReject, "Reject", discordgo.DangerButton},
	}

	seen := make(map[string]bool)
	for i, want := range wantActions {
		btn, ok := enabled.Components[i].(discordgo.Button)
		if !ok {
			t.Fatalf("component %d is not a Button", i)
		}
		if btn.Disabled {
			t.Fatalf("enabled row button %d should not be disabled", i)
		}
		if btn.Label != want.label || btn.Style != want.style {
			t.Fatalf("button %d = (%q, %v), want (%q, %v)", i, btn.Label, btn.Style, want.label, want.style)
		}
		if seen[btn.CustomID] {
			t.Fatalf("duplicate review button custom_id %q", btn.CustomID)
		}
		seen[btn.CustomID] = true

		state, ok := helpers.ParseReviewButtonID(btn.CustomID)
		if !ok || state.Action != want.action || state.SubmissionID != 42 {
			t.Fatalf("ParseReviewButtonID(%q) = (%+v, %v)", btn.CustomID, state, ok)
		}
	}

	disabled := helpers.BuildReviewRow(42, true)
	for i, comp := range disabled.Components {
		btn, ok := comp.(discordgo.Button)
		if !ok || !btn.Disabled {
			t.Fatalf("disabled row button %d should be disabled: %+v", i, comp)
		}
	}

	invalidIDs := []string{
		"",
		"sub",
		"sub:approve",
		"aniday:approve:42",
		"sub:unknown:42",
		"sub:approve:0",
		"sub:approve:-7",
		"sub:approve:abc",
		"sub:approve:42:extra",
	}
	for _, bad := range invalidIDs {
		if _, ok := helpers.ParseReviewButtonID(bad); ok {
			t.Errorf("ParseReviewButtonID(%q) succeeded, expected false", bad)
		}
	}
}

func TestBuildReviewEmbedStatusesTruncationAndFields(t *testing.T) {
	longDesc := "<b>Intro</b><br>Spoiler ||leak|| " + strings.Repeat("あ", 1200) + "||"

	base := models.Submission{
		ID:            42,
		Status:        models.SubmissionStatusPending,
		DayKey:        "12-08",
		PendingKey:    "pending/abc_123.png",
		Width:         1280,
		Height:        720,
		IsNSFW:        true,
		SubmitterID:   "user-99",
		SubmitterName: "@everyone *mod* [hack](https://bad.test)",
		Title:         "Frieren <@123>",
		MediaType:     models.MediaTypeAnime,
		AniListID:     154587,
		AniListURL:    "https://anilist.co/anime/154587",
		Description:   longDesc,
		Score:         "91%",
		Genres:        []string{"Adventure", "Drama"},
		Episodes:      28,
	}

	pendingEmbed := helpers.BuildReviewEmbed(base, "Reviewed note")
	if pendingEmbed.Color != 0x5865F2 {
		t.Fatalf("pending color = %#x, want 0x5865F2", pendingEmbed.Color)
	}
	if pendingEmbed.Title != "Submission #42 | December 08" {
		t.Fatalf("unexpected title: %q", pendingEmbed.Title)
	}
	if pendingEmbed.Footer == nil || pendingEmbed.Footer.Text != "Status: Pending | 1280x720" {
		t.Fatalf("unexpected pending footer: %+v", pendingEmbed.Footer)
	}
	if pendingEmbed.Image == nil || pendingEmbed.Image.URL != "attachment://abc_123.png" {
		t.Fatalf("unexpected review image URL: %+v", pendingEmbed.Image)
	}
	if len(pendingEmbed.Fields) != 3 {
		t.Fatalf("expected 3 fields (Details, Synopsis, Note), got %d", len(pendingEmbed.Fields))
	}

	details := pendingEmbed.Fields[0].Value
	for _, want := range []string{
		"**Date:** December 08 (12-08)",
		"**Media Type:** ANIME",
		"**NSFW:** Yes",
		"**Score:** 91%",
		"**Genres:** Adventure, Drama",
		"**Episodes:** 28",
		"**AniList:** [Link](https://anilist.co/anime/154587) (#154587)",
		"@\u200beveryone",
	} {
		if !strings.Contains(details, want) {
			t.Fatalf("details missing %q in:\n%s", want, details)
		}
	}
	if strings.Contains(details, "@everyone") || strings.Contains(pendingEmbed.Description, "<@123>") {
		t.Fatalf("review embed failed to sanitize mentions: desc=%q details=%q", pendingEmbed.Description, details)
	}

	synopsis := pendingEmbed.Fields[1].Value
	if !strings.HasPrefix(synopsis, "||") || !strings.HasSuffix(synopsis, "||") {
		t.Fatalf("synopsis missing spoiler wrappers")
	}
	inner := strings.TrimSuffix(strings.TrimPrefix(synopsis, "||"), "||")
	if strings.Contains(inner, "||") || strings.Contains(inner, "<b>") {
		t.Fatalf("synopsis inner contains unsafe spoiler or HTML tags")
	}
	if !utf8.ValidString(synopsis) || utf8.RuneCountInString(synopsis) > 1024 {
		t.Fatalf("invalid or oversized synopsis: valid=%v runes=%d", utf8.ValidString(synopsis), utf8.RuneCountInString(synopsis))
	}
	if pendingEmbed.Fields[2].Name != "Note" || pendingEmbed.Fields[2].Value != "Reviewed note" {
		t.Fatalf("unexpected Note field: %+v", pendingEmbed.Fields[2])
	}

	// Approved manga without note uses green color, Chapters, and omits Note field.
	approved := base
	approved.Status = models.SubmissionStatusApproved
	approved.MediaType = models.MediaTypeManga
	approved.Episodes = 0
	approved.Chapters = 135
	approved.Width = 0
	approved.Height = 0
	approved.AniListURL = ""
	approved.AniListID = 0
	approved.IsNSFW = false

	approvedEmbed := helpers.BuildReviewEmbed(approved, "")
	if approvedEmbed.Color != 0x57F287 {
		t.Fatalf("approved color = %#x, want 0x57F287", approvedEmbed.Color)
	}
	if approvedEmbed.Footer == nil || approvedEmbed.Footer.Text != "Status: Approved" {
		t.Fatalf("unexpected approved footer: %+v", approvedEmbed.Footer)
	}
	if len(approvedEmbed.Fields) != 2 {
		t.Fatalf("expected 2 fields when note empty, got %d", len(approvedEmbed.Fields))
	}
	if !strings.Contains(approvedEmbed.Fields[0].Value, "**Chapters:** 135") ||
		!strings.Contains(approvedEmbed.Fields[0].Value, "**AniList:** Not linked") {
		t.Fatalf("unexpected manga approved details: %s", approvedEmbed.Fields[0].Value)
	}

	// Rejected status uses red color and Rejected footer label.
	rejected := base
	rejected.Status = models.SubmissionStatusRejected
	rejectedEmbed := helpers.BuildReviewEmbed(rejected, strings.Repeat("x", 1500))
	if rejectedEmbed.Color != 0xED4245 {
		t.Fatalf("rejected color = %#x, want 0xED4245", rejectedEmbed.Color)
	}
	if rejectedEmbed.Footer == nil || !strings.HasPrefix(rejectedEmbed.Footer.Text, "Status: Rejected") {
		t.Fatalf("unexpected rejected footer: %+v", rejectedEmbed.Footer)
	}
	if utf8.RuneCountInString(rejectedEmbed.Fields[2].Value) != 1024 {
		t.Fatalf("expected oversized Note clamped to 1024 runes, got %d", utf8.RuneCountInString(rejectedEmbed.Fields[2].Value))
	}
}

func TestBuildEntryPayloadOmitsCommunityCredit(t *testing.T) {
	blobs := &stubBlobStore{
		data: map[string][]byte{
			"12-08/pic.png": []byte("png"),
		},
	}

	entry := models.Entry{
		DayKey:       "12-08",
		StorageKey:   "12-08/pic.png",
		Title:        "Community Pick",
		Method:       models.MethodCommunity,
		SourceAuthor: "secret-submitter",
	}

	payload, err := helpers.BuildEntryPayload(context.Background(), blobs, entry, 0, 1, true)
	if err != nil {
		t.Fatalf("BuildEntryPayload: %v", err)
	}
	if len(payload.Embed.Fields) < 2 {
		t.Fatalf("expected expanded Synopsis and Info fields, got %d", len(payload.Embed.Fields))
	}

	for _, field := range payload.Embed.Fields {
		if strings.Contains(field.Value, "Submitted by") || strings.Contains(field.Value, "secret-submitter") {
			t.Fatalf("public post credits the submitter in %q:\n%s", field.Name, field.Value)
		}
	}
}

// TestReviewCardSubmitterSanitization covers sanitizeCredit, which now only
// renders the submitter on the private review card.
func TestReviewCardSubmitterSanitization(t *testing.T) {
	sub := models.Submission{
		ID:            7,
		DayKey:        "12-08",
		SubmitterID:   "99",
		SubmitterName: "@everyone <@12345> *bold* _it_ `c` [x](y) | ~z~",
	}

	details := helpers.BuildReviewEmbed(sub, "").Fields[0].Value
	for _, forbidden := range []string{"@everyone", "<@12345>", "*bold*", "_it_", "`c`", "[x]"} {
		if strings.Contains(details, forbidden) {
			t.Fatalf("Details contains unsanitized sequence %q:\n%s", forbidden, details)
		}
	}
	for _, escaped := range []string{"@\u200beveryone", "\\<@\u200b12345\\>", "\\*bold\\*", "\\_it\\_", "\\`c\\`", "\\[x\\]"} {
		if !strings.Contains(details, escaped) {
			t.Fatalf("Details missing escaped token %q:\n%s", escaped, details)
		}
	}

	// Multi-byte long submitter name clamps cleanly without invalid UTF-8.
	sub.SubmitterName = strings.Repeat("界", 120)
	clamped := helpers.BuildReviewEmbed(sub, "").Fields[0].Value
	if !utf8.ValidString(clamped) || !strings.Contains(clamped, "...") {
		t.Fatalf("expected valid UTF-8 truncated submitter, got %q", clamped)
	}
}

func TestReviewCardSourceLine(t *testing.T) {
	cases := map[string]string{
		"":                             "**Source:** Discord",
		models.SubmissionSourceDiscord: "**Source:** Discord",
		models.SubmissionSourceWeb:     "**Source:** pelicanhouse.cc",
	}
	for source, want := range cases {
		sub := models.Submission{ID: 1, DayKey: "12-08", Source: source}
		if details := helpers.BuildReviewEmbed(sub, "").Fields[0].Value; !strings.Contains(details, want) {
			t.Fatalf("source %q: details missing %q:\n%s", source, want, details)
		}
	}
}
