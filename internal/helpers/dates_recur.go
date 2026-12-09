package helpers

import (
	"time"

	"github.com/flantig/AniDay2/internal/models"
)

const maxRecurrenceLookaheadYears = 11

// WeekdayForDayKey returns time.Weekday (0=Sunday..6=Saturday) for dayKey in
// year at noon UTC. Returns (0, false) when dayKey is invalid or does not exist
// in year (such as 02-29 in a non-leap year).
func WeekdayForDayKey(dayKey string, year int) (int, bool) {
	return models.WeekdayForDayKey(dayKey, year)
}

// ResolveRecurringDayKey finds a concrete calendar date (MM-DD, month, year)
// matching day-of-month and weekday (0=Sunday..6=Saturday). Searches year first
// (across 1..12 when month == 0, or fixed month when month > 0), scanning up to
// year+11 only when year has zero matches, and skipping time.Date rollovers.
func ResolveRecurringDayKey(
	month int,
	day int,
	weekday int,
	year int,
) (string, int, int, bool) {
	if weekday < 0 || weekday > 6 || day < 1 || day > 31 || month < 0 || month > 12 || year <= 0 {
		return "", 0, 0, false
	}

	startMonth, endMonth := 1, 12
	if month > 0 {
		startMonth, endMonth = month, month
	}

	for y := year; y <= year+maxRecurrenceLookaheadYears; y++ {
		for m := startMonth; m <= endMonth; m++ {
			t := time.Date(y, time.Month(m), day, 12, 0, 0, 0, time.UTC)
			if int(t.Month()) != m || t.Day() != day {
				continue
			}
			if int(t.Weekday()) == weekday {
				return formatDateParts(time.Month(m), day), m, y, true
			}
		}
	}

	return "", 0, 0, false
}
