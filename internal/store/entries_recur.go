package store

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/flantig/AniDay2/internal/models"
)

const dayRecurrenceWhere = `
	WHERE (
		(weekday IS NULL AND day_key = ?)
		OR (? = 1 AND weekday = ? AND day = ? AND (month = 0 OR month = ?))
	)
	AND (is_nsfw = 0 OR ? = 1)
	ORDER BY id ASC`

// ListByDayKey returns fixed entries for dayKey plus any weekday-recurring rows
// matching (dayKey, year), ordered by id ASC and filtered by includeNSFW.
// Gotcha: normalizes each returned Entry's DayKey and Month in memory to the
// queried dayKey so recurring rows (e.g. 00-20) render valid MM-DD labels/buttons.
func (db *DB) ListByDayKey(
	ctx context.Context,
	dayKey string,
	year int,
	includeNSFW bool,
) ([]models.Entry, error) {
	month, day, validKey := models.ParseDayKey(dayKey)
	weekday, hasWeekday := models.WeekdayForDayKey(dayKey, year)

	rows, err := db.sql.QueryContext(
		ctx,
		`SELECT `+entrySelectCols+` FROM entries `+dayRecurrenceWhere,
		dayKey,
		boolToInt(hasWeekday),
		weekday,
		day,
		month,
		boolToInt(includeNSFW),
	)
	if err != nil {
		return nil, fmt.Errorf("store: list entries by day key: %w", err)
	}
	defer rows.Close()

	entries, err := scanEntries(rows)
	if err != nil {
		return nil, err
	}

	if validKey {
		for i := range entries {
			entries[i].DayKey = dayKey
			entries[i].Month = month
		}
	}

	return entries, nil
}

// EntryIndexInDay finds the 0-based position of entryID and total count within
// (dayKey, year) using the exact same recurrence predicate, NSFW filter, and
// id ASC ordering as ListByDayKey. Returns sql.ErrNoRows if entryID is absent.
func (db *DB) EntryIndexInDay(
	ctx context.Context,
	entryID int64,
	dayKey string,
	year int,
	includeNSFW bool,
) (int, int, error) {
	month, day, _ := models.ParseDayKey(dayKey)
	weekday, hasWeekday := models.WeekdayForDayKey(dayKey, year)

	rows, err := db.sql.QueryContext(
		ctx,
		`SELECT id FROM entries `+dayRecurrenceWhere,
		dayKey,
		boolToInt(hasWeekday),
		weekday,
		day,
		month,
		boolToInt(includeNSFW),
	)
	if err != nil {
		return 0, 0, fmt.Errorf("store: entry index in day: %w", err)
	}
	defer rows.Close()

	idx, total := -1, 0
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return 0, 0, fmt.Errorf("store: scan entry id: %w", err)
		}
		if id == entryID {
			idx = total
		}
		total++
	}

	if err := rows.Err(); err != nil {
		return 0, 0, fmt.Errorf("store: iterate entry ids: %w", err)
	}
	if idx < 0 {
		return 0, total, sql.ErrNoRows
	}

	return idx, total, nil
}

// ListPotentialDuplicatesForDay returns fixed entries for dayKey plus any
// weekday-recurring entries matching dayKey's day-of-month (month = 0 or same
// month), always including NSFW rows independent of calendar year.
func (db *DB) ListPotentialDuplicatesForDay(
	ctx context.Context,
	dayKey string,
) ([]models.Entry, error) {
	month, day, validKey := models.ParseDayKey(dayKey)

	rows, err := db.sql.QueryContext(
		ctx,
		`SELECT `+entrySelectCols+`
		FROM entries
		WHERE day_key = ?
			OR (? = 1 AND weekday IS NOT NULL AND day = ? AND (month = 0 OR month = ?))
		ORDER BY id ASC`,
		dayKey,
		boolToInt(validKey),
		day,
		month,
	)
	if err != nil {
		return nil, fmt.Errorf("store: list potential duplicates: %w", err)
	}
	defer rows.Close()

	return scanEntries(rows)
}
