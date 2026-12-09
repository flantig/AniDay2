package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"mime"
	"path"
	"slices"
	"strings"

	"github.com/flantig/AniDay2/internal/models"
)

// ListPopulatedDayKeys returns sorted unique valid MM-DD keys (01-01..12-31,
// including NSFW-only days) combining fixed weekday IS NULL entries and
// recurring weekday IS NOT NULL entries that fall in year. Non-leap 02-29 is
// excluded for weekday recurrences via models.WeekdayForDayKey.
func (db *DB) ListPopulatedDayKeys(ctx context.Context, year int) ([]string, error) {
	seen := make(map[string]struct{})

	fixedRows, err := db.sql.QueryContext(ctx, `SELECT DISTINCT day_key FROM entries WHERE weekday IS NULL`)
	if err != nil {
		return nil, fmt.Errorf("store: list fixed day keys: %w", err)
	}
	defer fixedRows.Close()

	for fixedRows.Next() {
		var dk string
		if err := fixedRows.Scan(&dk); err != nil {
			return nil, fmt.Errorf("store: scan fixed day key: %w", err)
		}
		if _, _, ok := models.ParseDayKey(dk); ok {
			seen[dk] = struct{}{}
		}
	}
	if err := fixedRows.Err(); err != nil {
		return nil, fmt.Errorf("store: iterate fixed day keys: %w", err)
	}

	recRows, err := db.sql.QueryContext(
		ctx,
		`SELECT DISTINCT month, day, weekday FROM entries WHERE weekday IS NOT NULL`,
	)
	if err != nil {
		return nil, fmt.Errorf("store: list recurring day keys: %w", err)
	}
	defer recRows.Close()

	for recRows.Next() {
		var rMonth, rDay, rWeekday int
		if err := recRows.Scan(&rMonth, &rDay, &rWeekday); err != nil {
			return nil, fmt.Errorf("store: scan recurring day key: %w", err)
		}
		addRecurringDayKeys(seen, rMonth, rDay, rWeekday, year)
	}
	if err := recRows.Err(); err != nil {
		return nil, fmt.Errorf("store: iterate recurring day keys: %w", err)
	}

	out := make([]string, 0, len(seen))
	for dk := range seen {
		out = append(out, dk)
	}
	slices.Sort(out)

	return out, nil
}

func addRecurringDayKeys(seen map[string]struct{}, rMonth, rDay, rWeekday, year int) {
	if rDay < 1 || rDay > 31 || rMonth < 0 || rMonth > 12 {
		return
	}
	startM, endM := 1, 12
	if rMonth > 0 {
		startM, endM = rMonth, rMonth
	}
	for m := startM; m <= endM; m++ {
		mmdd := fmt.Sprintf("%02d-%02d", m, rDay)
		if wd, ok := models.WeekdayForDayKey(mmdd, year); ok && wd == rWeekday {
			seen[mmdd] = struct{}{}
		}
	}
}

// GetEntryBlobMeta looks up an entry's storage_key, sha256, and extension-based
// MIME type by primary key. Returns sql.ErrNoRows when id does not exist.
func (db *DB) GetEntryBlobMeta(ctx context.Context, id int64) (string, string, string, error) {
	var storageKey, sha256 string
	err := db.sql.QueryRowContext(
		ctx,
		`SELECT storage_key, sha256 FROM entries WHERE id = ?`,
		id,
	).Scan(&storageKey, &sha256)
	if err != nil {
		return "", "", "", err
	}

	return storageKey, sha256, mime.TypeByExtension(strings.ToLower(path.Ext(storageKey))), nil
}

// HasEntryWithAniListID reports whether at least one live entry references
// anilistID, guarding cover fetches against unauthenticated arbitrary ID probing.
func (db *DB) HasEntryWithAniListID(ctx context.Context, anilistID int) (bool, error) {
	if anilistID <= 0 {
		return false, nil
	}

	var one int
	err := db.sql.QueryRowContext(
		ctx,
		`SELECT 1 FROM entries WHERE anilist_id = ? LIMIT 1`,
		anilistID,
	).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("store: check entry anilist_id: %w", err)
	}

	return true, nil
}
