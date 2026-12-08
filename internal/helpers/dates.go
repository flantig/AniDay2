package helpers

import (
	"fmt"
	"regexp"
	"strings"
	"time"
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

// ParseUserDate converts user date input into an MM-DD day key and readable label.
// Dates are validated against leap year 2024 so February 29 is always accepted.
func ParseUserDate(input string, nowUTC time.Time) (string, string, error) {
	trimmed := strings.TrimSpace(input)
	now := nowUTC.UTC()

	switch strings.ToLower(trimmed) {
	case "", "today":
		return formatDateParts(now.Month(), now.Day()), now.Format("January 02"), nil
	case "yesterday":
		prev := now.AddDate(0, 0, -1)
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

func FormatDayLabel(dayKey string) string {
	parsed, err := time.Parse("2006-01-02", leapRefYear+"-"+strings.TrimSpace(dayKey))
	if err != nil {
		return dayKey
	}

	return parsed.Format("January 02")
}

func IsValidDayKey(dayKey string) bool {
	if len(dayKey) != 5 || dayKey[2] != '-' {
		return false
	}

	_, err := time.Parse("2006-01-02", leapRefYear+"-"+dayKey)
	return err == nil
}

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
