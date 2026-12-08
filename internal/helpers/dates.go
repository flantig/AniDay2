package helpers

import (
	"fmt"
	"regexp"
	"strings"
	"time"
	_ "time/tzdata"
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
// or month-name forms) into a zero-padded MM-DD day key and "January 02" label.
// Relative keywords use refTime's calendar date in its own location (normalizing
// yesterday via noon UTC to avoid DST shifts); explicit dates validate against
// leap year 2024 so February 29 is always accepted.
func ParseUserDate(input string, refTime time.Time) (string, string, error) {
	trimmed := strings.TrimSpace(input)

	switch strings.ToLower(trimmed) {
	case "", "today":
		return formatDateParts(refTime.Month(), refTime.Day()), refTime.Format("January 02"), nil
	case "yesterday":
		prev := time.Date(refTime.Year(), refTime.Month(), refTime.Day()-1, 12, 0, 0, 0, time.UTC)
		return formatDateParts(prev.Month(), prev.Day()), prev.Format("January 02"), nil
	}

	if parsed, ok := parseNumericDate(trimmed); ok {
		return formatDateParts(parsed.Month(), parsed.Day()), parsed.Format("January 02"), nil
	}

	if parsed, ok := parseNamedDate(trimmed); ok {
		return formatDateParts(parsed.Month(), parsed.Day()), parsed.Format("January 02"), nil
	}

	return "", "", fmt.Errorf("invalid date %q: use MM-DD, Dec 08, or yesterday", input)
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
// Accepts 02-29 and rejects non-padded forms like "2-9" or impossible dates like "02-30".
func IsValidDayKey(dayKey string) bool {
	if len(dayKey) != 5 || dayKey[2] != '-' {
		return false
	}

	_, err := time.Parse("2006-01-02", leapRefYear+"-"+dayKey)
	return err == nil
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
