package helpers_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/flantig/AniDay2/internal/helpers"
	"github.com/flantig/AniDay2/internal/models"
)

func TestYesterdayCrossYearWeekdayAndRecurrenceResolution(t *testing.T) {
	jan1 := time.Date(2027, time.January, 1, 0, 5, 0, 0, time.UTC)
	if key, year, err := helpers.ParseUserDate("yesterday", jan1); err != nil || key != "12-31" || year != 2026 {
		t.Fatalf("ParseUserDate(yesterday, Jan 1 2027) = (%q, %d, %v), want (12-31, 2026, nil)", key, year, err)
	}
	if !helpers.IsValidDayKey("02-29") || helpers.IsValidDayKey("00-20") {
		t.Fatalf("expected 02-29 valid and 00-20 invalid for concrete day keys")
	}

	weekdayCases := []struct {
		dayKey string
		year   int
		wantWD int
		wantOK bool
	}{
		{"08-20", 2026, 4, true},
		{"05-20", 2027, 4, true},
		{"02-29", 2026, 0, false},
		{"02-29", 2028, 2, true},
	}
	for _, tc := range weekdayCases {
		wd, ok := helpers.WeekdayForDayKey(tc.dayKey, tc.year)
		if wd != tc.wantWD || ok != tc.wantOK {
			t.Fatalf("WeekdayForDayKey(%q, %d) = (%d, %v), want (%d, %v)", tc.dayKey, tc.year, wd, ok, tc.wantWD, tc.wantOK)
		}
	}

	recurCases := []struct {
		month, day, wd, year int
		wantKey              string
		wantMonth, wantYear  int
	}{
		{0, 20, 4, 2026, "08-20", 8, 2026},
		{0, 20, 4, 2027, "05-20", 5, 2027},
		{0, 20, 4, 2028, "01-20", 1, 2028},
		{8, 20, 4, 2027, "08-20", 8, 2037},
	}
	for _, tc := range recurCases {
		rk, rm, ry, ok := helpers.ResolveRecurringDayKey(tc.month, tc.day, tc.wd, tc.year)
		if !ok || rk != tc.wantKey || rm != tc.wantMonth || ry != tc.wantYear {
			t.Fatalf("ResolveRecurringDayKey(%d,%d,%d,%d) = (%q,%d,%d,%v)", tc.month, tc.day, tc.wd, tc.year, rk, rm, ry, ok)
		}
	}
}

func TestBuildEntryPayloadGameAndOtherCleanFormatting(t *testing.T) {
	blobs := &stubBlobStore{publicBaseURL: "https://cdn.example.com"}

	for _, tc := range []struct {
		mediaType string
		wantLabel string
	}{
		{models.MediaTypeGame, "Game"},
		{models.MediaTypeOther, "Other"},
	} {
		entry := models.Entry{
			DayKey:     "08-20",
			StorageKey: "08-August/20/sample.png",
			Title:      "Persona 3",
			MediaType:  tc.mediaType,
		}
		payload, err := helpers.BuildEntryPayload(context.Background(), blobs, entry, 0, 1, true)
		if err != nil {
			t.Fatalf("BuildEntryPayload(%s): %v", tc.mediaType, err)
		}
		if !strings.Contains(payload.Embed.Footer.Text, tc.wantLabel) {
			t.Fatalf("expected footer %q to contain %q", payload.Embed.Footer.Text, tc.wantLabel)
		}
		if len(payload.Embed.Fields) != 1 || payload.Embed.Fields[0].Name != "Info" {
			t.Fatalf("expected single clean Info field on empty-synopsis %s, got %+v", tc.mediaType, payload.Embed.Fields)
		}
		info := payload.Embed.Fields[0].Value
		if info != "**Type:** "+tc.wantLabel || strings.Contains(info, "AniList") || strings.Contains(info, "N/A") {
			t.Fatalf("unexpected Info field for %s: %q", tc.mediaType, info)
		}
	}
}
