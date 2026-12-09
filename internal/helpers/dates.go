package helpers

import (
	"fmt"
	"regexp"
	"strings"
	"time"
	_ "time/tzdata"

	"github.com/flantig/AniDay2/internal/models"
)

const leapRefYear = "2024"

var (
	ordinalSuffixRe = regexp.MustCompile(`(?i)\b(\d{1,2})(st|nd|rd|th)\b`)
	multiSpaceRe    = regexp.MustCompile(`\s+`)

	numericDateLayouts = []string{
		"2006-1-2",
		"2006/1/2",
	}

	namedDateLayouts = []string{
		"2006 Jan 2",
		"2006 January 2",
		"2006 2 Jan",
		"2006 2 January",
	}
)

// ParseUserDate converts user date input ("", "today", "yesterday", MM-DD, M/D,
// or month-name forms) into a zero-padded MM-DD day key and effective calendar
// year. Steps yesterday at noon UTC to handle Jan 1 -> Dec 31 (year-1) and DST
// boundaries cleanly; explicit dates validate against 2024 so 02-29 stays valid.
func ParseUserDate(input string, now time.Time) (string, int, error) {
	trimmed := strings.TrimSpace(input)

	switch strings.ToLower(trimmed) {
	case "", "today":
		return formatDateParts(now.Month(), now.Day()), now.Year(), nil
	case "yesterday":
		prev := time.Date(now.Year(), now.Month(), now.Day(), 12, 0, 0, 0, time.UTC).AddDate(0, 0, -1)
		return formatDateParts(prev.Month(), prev.Day()), prev.Year(), nil
	}

	if parsed, ok := parseNumericDate(trimmed); ok {
		return formatDateParts(parsed.Month(), parsed.Day()), now.Year(), nil
	}

	if parsed, ok := parseNamedDate(trimmed); ok {
		return formatDateParts(parsed.Month(), parsed.Day()), now.Year(), nil
	}

	return "", 0, fmt.Errorf("invalid date %q: use MM-DD, Dec 08, or yesterday", input)
}

// FormatDayLabel formats an MM-DD day key as "January 02" using leap year 2024
// so 02-29 formats cleanly. Returns dayKey unchanged if parsing fails.
func FormatDayLabel(dayKey string) string {
	parsed, err := time.Parse("2006-01-02", leapRefYear+"-"+strings.TrimSpace(dayKey))
	if err != nil {
		return dayKey
	}

	return parsed.Format("January 02")
}

// IsValidDayKey strictly validates a 5-character MM-DD key against leap year 2024.
// Accepts 02-29 and rejects non-padded forms like "2-9" or recurring "00-20" keys.
func IsValidDayKey(dayKey string) bool {
	_, _, ok := models.ParseDayKey(dayKey)
	return ok
}

// ParseDayKey extracts 1-based (month, day) integers from a valid MM-DD day key.
func ParseDayKey(dayKey string) (int, int, bool) {
	return models.ParseDayKey(dayKey)
}

// parseNumericDate parses M-D and M/D inputs by prepending leap year 2024 with
// the matching separator. Rejects inputs containing a year or invalid calendar dates.
func parseNumericDate(raw string) (time.Time, bool) {
	for _, layout := range numericDateLayouts {
		sep := "-"
		if strings.Contains(layout, "/") {
			sep = "/"
		}

		if parsed, err := time.Parse(layout, leapRefYear+sep+raw); err == nil {
			return parsed, true
		}
	}

	return time.Time{}, false
}

// parseNamedDate replaces commas and periods with spaces, strips English ordinal
// suffixes (1st, 2nd, 3rd, 4th), collapses whitespace, and parses month-name/day
// layouts against leap year 2024.
func parseNamedDate(raw string) (time.Time, bool) {
	cleaned := strings.NewReplacer(",", " ", ".", " ").Replace(raw)
	cleaned = ordinalSuffixRe.ReplaceAllString(cleaned, "$1")
	cleaned = strings.TrimSpace(multiSpaceRe.ReplaceAllString(cleaned, " "))
	if cleaned == "" {
		return time.Time{}, false
	}

	for _, layout := range namedDateLayouts {
		if parsed, err := time.Parse(layout, leapRefYear+" "+cleaned); err == nil {
			return parsed, true
		}
	}

	return time.Time{}, false
}

func formatDateParts(month time.Month, day int) string {
	return fmt.Sprintf("%02d-%02d", int(month), day)
}
