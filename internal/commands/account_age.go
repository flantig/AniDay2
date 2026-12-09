package commands

import (
	"strconv"
	"time"
)

const (
	discordEpochMs   = 1420070400000
	minAccountMonths = 3
)

// snowflakeTime decodes the creation time embedded in a Discord snowflake ID:
// the top 42 bits are milliseconds since the Discord epoch (2015-01-01 UTC).
// The result is in UTC. Non-numeric or empty IDs return an error.
func snowflakeTime(id string) (time.Time, error) {
	n, err := strconv.ParseUint(id, 10, 64)
	if err != nil {
		return time.Time{}, err
	}

	return time.UnixMilli(int64(n>>22) + discordEpochMs).UTC(), nil
}

// accountOldEnough reports whether the account behind id is at least
// minAccountMonths calendar months old at now, adding months in UTC with
// AddDate (so Nov 30 + 3 months normalizes to Mar 2). An unparsable ID fails
// closed and reports false.
func accountOldEnough(id string, now time.Time) bool {
	created, err := snowflakeTime(id)
	if err != nil {
		return false
	}

	return !now.Before(created.AddDate(0, minAccountMonths, 0))
}
