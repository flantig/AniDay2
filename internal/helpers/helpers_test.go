package helpers_test

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/bwmarrin/discordgo"
	"github.com/flantig/AniDay2/internal/helpers"
	"github.com/flantig/AniDay2/internal/models"
)

type stubBlobStore struct {
	data          map[string][]byte
	pending       map[string][]byte
	publicBaseURL string
	tryURLErr     error
}

func (s *stubBlobStore) Read(_ context.Context, key string) ([]byte, error) {
	b, ok := s.data[key]
	if !ok {
		return nil, os.ErrNotExist
	}
	return b, nil
}

func (s *stubBlobStore) Put(_ context.Context, key string, data []byte) (bool, error) {
	if s.data == nil {
		s.data = make(map[string][]byte)
	}
	_, existed := s.data[key]
	s.data[key] = append([]byte(nil), data...)
	return !existed, nil
}

func (s *stubBlobStore) Delete(_ context.Context, key string) error {
	delete(s.data, key)
	return nil
}

func (s *stubBlobStore) Exists(_ context.Context, key string) (bool, error) {
	_, ok := s.data[key]
	return ok, nil
}

func (s *stubBlobStore) PutPending(_ context.Context, key string, data []byte) error {
	if s.pending == nil {
		s.pending = make(map[string][]byte)
	}
	s.pending[key] = append([]byte(nil), data...)
	return nil
}

func (s *stubBlobStore) ReadPending(_ context.Context, key string) ([]byte, error) {
	return s.pending[key], nil
}

func (s *stubBlobStore) DeletePending(_ context.Context, key string) error {
	delete(s.pending, key)
	return nil
}

func (s *stubBlobStore) PublicURL(key string) string {
	return strings.TrimRight(s.publicBaseURL, "/") + "/" + strings.TrimLeft(key, "/")
}

func (s *stubBlobStore) TryPublicURL(_ context.Context, key string) (string, error) {
	if s.tryURLErr != nil {
		return "", s.tryURLErr
	}
	if s.publicBaseURL == "" {
		return "", nil
	}
	return s.PublicURL(key), nil
}

func (s *stubBlobStore) UsesPublicURL() bool {
	return s.publicBaseURL != ""
}

func TestParseUserDate(t *testing.T) {
	// Non-leap reference year confirms Feb 29 is always valid.
	now := time.Date(2025, time.December, 8, 12, 0, 0, 0, time.UTC)

	tests := []struct {
		input     string
		refTime   time.Time
		wantKey   string
		wantLabel string
		wantErr   bool
	}{
		{input: "", refTime: now, wantKey: "12-08", wantLabel: "December 08"},
		{input: "today", refTime: now, wantKey: "12-08", wantLabel: "December 08"},
		{input: "yesterday", refTime: now, wantKey: "12-07", wantLabel: "December 07"},
		{input: "YESTERDAY", refTime: now, wantKey: "12-07", wantLabel: "December 07"},
		{input: "12-08", refTime: now, wantKey: "12-08", wantLabel: "December 08"},
		{input: "2/29", refTime: now, wantKey: "02-29", wantLabel: "February 29"},
		{input: "02-29", refTime: now, wantKey: "02-29", wantLabel: "February 29"},
		{input: "Feb 29", refTime: now, wantKey: "02-29", wantLabel: "February 29"},
		{input: "Dec 8", refTime: now, wantKey: "12-08", wantLabel: "December 08"},
		{input: "Dec 08", refTime: now, wantKey: "12-08", wantLabel: "December 08"},
		{input: "December 8th", refTime: now, wantKey: "12-08", wantLabel: "December 08"},
		{input: "8 December", refTime: now, wantKey: "12-08", wantLabel: "December 08"},
		{input: "02-30", refTime: now, wantErr: true},
		{input: "04-31", refTime: now, wantErr: true},
		{input: "13-01", refTime: now, wantErr: true},
		{input: "not a date", refTime: now, wantErr: true},
	}

	nyLoc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatalf("LoadLocation America/New_York: %v", err)
	}
	// 2026-12-08 23:30:00 America/New_York equals 2026-12-09 04:30:00 UTC.
	nyLate := time.Date(2026, time.December, 8, 23, 30, 0, 0, nyLoc)
	nySpringAfter := time.Date(2026, time.March, 9, 0, 15, 0, 0, nyLoc)
	tests = append(tests,
		struct {
			input     string
			refTime   time.Time
			wantKey   string
			wantLabel string
			wantErr   bool
		}{input: "", refTime: nyLate, wantKey: "12-08", wantLabel: "December 08"},
		struct {
			input     string
			refTime   time.Time
			wantKey   string
			wantLabel string
			wantErr   bool
		}{input: "today", refTime: nyLate, wantKey: "12-08", wantLabel: "December 08"},
		struct {
			input     string
			refTime   time.Time
			wantKey   string
			wantLabel string
			wantErr   bool
		}{input: "yesterday", refTime: nyLate, wantKey: "12-07", wantLabel: "December 07"},
		struct {
			input     string
			refTime   time.Time
			wantKey   string
			wantLabel string
			wantErr   bool
		}{input: "yesterday", refTime: nySpringAfter, wantKey: "03-08", wantLabel: "March 08"},
	)

	for _, tc := range tests {
		key, year, err := helpers.ParseUserDate(tc.input, tc.refTime)
		if tc.wantErr {
			if err == nil {
				t.Errorf("ParseUserDate(%q): expected error, got (%q, %d)", tc.input, key, year)
			}
			continue
		}

		if err != nil {
			t.Errorf("ParseUserDate(%q): unexpected error: %v", tc.input, err)
			continue
		}
		label := helpers.FormatDayLabel(key)
		if key != tc.wantKey || label != tc.wantLabel || year != tc.refTime.Year() {
			t.Errorf("ParseUserDate(%q) = (%q, %d) label=%q, want (%q, %d) label=%q", tc.input, key, year, label, tc.wantKey, tc.refTime.Year(), tc.wantLabel)
		}
	}
}

func TestBuildActionRowUniqueIDsAndParse(t *testing.T) {
	// Even on a 1-entry day, every button must have a unique custom_id.
	row := helpers.BuildActionRow("12-08", 0, 1, false)
	if len(row.Components) != 3 {
		t.Fatalf("expected 3 buttons, got %d", len(row.Components))
	}

	seen := make(map[string]bool)
	for idx, comp := range row.Components {
		btn, ok := comp.(discordgo.Button)
		if !ok {
			t.Fatalf("component %d is not a Button", idx)
		}
		if seen[btn.CustomID] {
			t.Fatalf("duplicate button custom_id %q on 1-entry day", btn.CustomID)
		}
		seen[btn.CustomID] = true

		state, ok := helpers.ParseButtonID(btn.CustomID)
		if !ok {
			t.Fatalf("ParseButtonID failed for %q", btn.CustomID)
		}
		if state.DayKey != "12-08" {
			t.Fatalf("unexpected parsed DayKey %q", state.DayKey)
		}
	}

	backBtn := row.Components[1].(discordgo.Button)
	nextBtn := row.Components[2].(discordgo.Button)
	if !backBtn.Disabled || !nextBtn.Disabled {
		t.Fatalf("expected Back and Next disabled on 1-entry day")
	}

	// Multi-entry middle page expanded state.
	midRow := helpers.BuildActionRow("02-29", 1, 3, true)
	toggle := midRow.Components[0].(discordgo.Button)
	back := midRow.Components[1].(discordgo.Button)
	next := midRow.Components[2].(discordgo.Button)

	if toggle.Label != "Less" || back.Disabled || next.Disabled {
		t.Fatalf("unexpected mid-page buttons: toggle=%+v back=%+v next=%+v", toggle, back, next)
	}

	toggleState, ok := helpers.ParseButtonID(toggle.CustomID)
	if !ok || toggleState.Action != helpers.ActionToggle || toggleState.Index != 1 || toggleState.Expanded {
		t.Fatalf("unexpected toggle state: %+v ok=%v", toggleState, ok)
	}

	invalidIDs := []string{
		"",
		"other:t:12-08:0:1",
		"aniday:x:12-08:0:1",
		"aniday:t:02-30:0:1",
		"aniday:t:12-08:-1:1",
		"aniday:t:12-08:0:2",
	}
	for _, bad := range invalidIDs {
		if _, ok := helpers.ParseButtonID(bad); ok {
			t.Errorf("ParseButtonID(%q) succeeded, expected false", bad)
		}
	}
}

func TestBuildEntryPayloadExpandedSanitizationAndModes(t *testing.T) {
	longDesc := "<i>Intro</i><br>Spoiler ||secret|| " + strings.Repeat("あ", 1200) + "||"

	entry := models.Entry{
		DayKey:          "12-08",
		StorageKey:      "12-08/pic.png",
		IsNSFW:          true,
		Title:           "Sample Manga",
		MediaType:       models.MediaTypeManga,
		AniListURL:      "https://anilist.co/manga/1",
		SourcePermalink: "/r/AnimeCalendar/comments/abc/december_8th/",
		SourceAuthor:    "poster1",
		Description:     longDesc,
		Score:           "84%",
		Genres:          []string{"Comedy", "Slice of Life"},
		Chapters:        42,
	}

	localBlobs := &stubBlobStore{
		data: map[string][]byte{"12-08/pic.png": []byte("img-data")},
	}

	payload, err := helpers.BuildEntryPayload(context.Background(), localBlobs, entry, 0, 2, true)
	if err != nil {
		t.Fatalf("BuildEntryPayload local: %v", err)
	}

	if payload.File == nil || payload.File.Name != "pic.png" {
		t.Fatalf("expected local file attachment pic.png, got %+v", payload.File)
	}
	if payload.Embed.Image == nil || payload.Embed.Image.URL != "attachment://pic.png" {
		t.Fatalf("unexpected local embed image: %+v", payload.Embed.Image)
	}
	if payload.Embed.Footer == nil || !strings.Contains(payload.Embed.Footer.Text, "Page 1/2") || !strings.Contains(payload.Embed.Footer.Text, "NSFW") {
		t.Fatalf("unexpected footer: %+v", payload.Embed.Footer)
	}
	if len(payload.Embed.Fields) != 2 {
		t.Fatalf("expected 2 expanded fields, got %d", len(payload.Embed.Fields))
	}

	synopsis := payload.Embed.Fields[0].Value
	if !strings.HasPrefix(synopsis, "||") || !strings.HasSuffix(synopsis, "||") {
		t.Fatalf("synopsis not wrapped in spoiler tags: %q", synopsis[:min(30, len(synopsis))])
	}
	inner := strings.TrimSuffix(strings.TrimPrefix(synopsis, "||"), "||")
	if strings.Contains(inner, "||") {
		t.Fatalf("synopsis inner still contains literal spoiler delimiters")
	}
	if strings.Contains(inner, "<i>") || strings.Contains(inner, "<br>") {
		t.Fatalf("synopsis inner still contains HTML tags")
	}
	if !utf8.ValidString(synopsis) {
		t.Fatalf("truncated synopsis is not valid UTF-8")
	}
	if utf8.RuneCountInString(synopsis) > 1024 {
		t.Fatalf("synopsis exceeds Discord 1024 limit: %d runes", utf8.RuneCountInString(synopsis))
	}

	info := payload.Embed.Fields[1].Value
	if !strings.Contains(info, "**Chapters:** 42") {
		t.Fatalf("expected Chapters in manga info, got %q", info)
	}
	if !strings.Contains(info, "[AniList](https://anilist.co/manga/1)") {
		t.Fatalf("expected AniList link in info, got %q", info)
	}
	if strings.Contains(info, "reddit.com") || strings.Contains(info, "Reddit") || strings.Contains(info, "poster1") {
		t.Fatalf("unexpected Reddit link or non-community author in info: %q", info)
	}

	// Community entry shows only the AniList link: submitters are never credited publicly.
	communityEntry := entry
	communityEntry.Method = models.MethodCommunity
	communityEntry.SourceAuthor = "kurisu"
	communityPayload, err := helpers.BuildEntryPayload(context.Background(), localBlobs, communityEntry, 0, 1, true)
	if err != nil {
		t.Fatalf("BuildEntryPayload community: %v", err)
	}
	communityInfo := communityPayload.Embed.Fields[1].Value
	if !strings.Contains(communityInfo, "[AniList](https://anilist.co/manga/1)") ||
		strings.Contains(communityInfo, "Submitted by") || strings.Contains(communityInfo, "kurisu") {
		t.Fatalf("expected AniList link without community credit, got %q", communityInfo)
	}

	// R2 public URL mode omits local attachment and links directly.
	r2Blobs := &stubBlobStore{publicBaseURL: "https://cdn.example.com"}
	r2Payload, err := helpers.BuildEntryPayload(context.Background(), r2Blobs, entry, 0, 2, false)
	if err != nil {
		t.Fatalf("BuildEntryPayload r2: %v", err)
	}
	if r2Payload.File != nil {
		t.Fatalf("expected nil File in R2 URL mode")
	}
	if r2Payload.Embed.Image == nil || r2Payload.Embed.Image.URL != "https://cdn.example.com/12-08/pic.png" {
		t.Fatalf("unexpected R2 image URL: %+v", r2Payload.Embed.Image)
	}
	if len(r2Payload.Embed.Fields) != 0 {
		t.Fatalf("expected no fields when collapsed")
	}
}
