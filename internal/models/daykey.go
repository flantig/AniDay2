package models

import (
	"strconv"
	"time"
)

const leapValidationYear = 2024

// ParseDayKey validates a 5-character zero-padded MM-DD key against leap year
// 2024 (so 02-29 is valid) and returns 1-based (month, day, true). Rejects
// unpadded keys ("2-9"), recurring storage keys ("00-20"), and impossible dates.
func ParseDayKey(dayKey string) (int, int, bool) {
	if len(dayKey) != 5 || dayKey[2] != '-' {
		return 0, 0, false
	}
	if !isTwoDigits(dayKey[0:2]) || !isTwoDigits(dayKey[3:5]) {
		return 0, 0, false
	}

	month, errM := strconv.Atoi(dayKey[0:2])
	day, errD := strconv.Atoi(dayKey[3:5])
	if errM != nil || errD != nil || month < 1 || month > 12 || day < 1 || day > 31 {
		return 0, 0, false
	}

	probe := time.Date(leapValidationYear, time.Month(month), day, 12, 0, 0, 0, time.UTC)
	if int(probe.Month()) != month || probe.Day() != day {
		return 0, 0, false
	}

	return month, day, true
}

// WeekdayForDayKey returns time.Weekday (0=Sunday..6=Saturday) for dayKey in
// year at noon UTC. Guards against time.Date rollover so 02-29 in a non-leap
// year returns (0, false) instead of rolling over to March 1.
func WeekdayForDayKey(dayKey string, year int) (int, bool) {
	if year <= 0 {
		return 0, false
	}

	month, day, ok := ParseDayKey(dayKey)
	if !ok {
		return 0, false
	}

	t := time.Date(year, time.Month(month), day, 12, 0, 0, 0, time.UTC)
	if int(t.Month()) != month || t.Day() != day {
		return 0, false
	}

	return int(t.Weekday()), true
}

func isTwoDigits(s string) bool {
	return len(s) == 2 && s[0] >= '0' && s[0] <= '9' && s[1] >= '0' && s[1] <= '9'
}
