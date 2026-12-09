package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/flantig/AniDay2/internal/models"
)

const entrySelectCols = `
	id, month, day, day_key, weekday, gallery_index, storage_key, sha256, phash,
	width, height, is_nsfw, source_post_id, source_permalink, source_author,
	source_url, title, media_type, anilist_id, anilist_url, description,
	score, genres_json, episodes, chapters, method, variant, created_at
`

type rowScanner interface {
	Scan(dest ...any) error
}

// RandomEntry selects one random entry permitted by includeNSFW via SQLite's
// ORDER BY RANDOM() LIMIT 1. Returns (nil, nil) instead of sql.ErrNoRows when
// no matching entries exist; callers must resolve recurring DayKeys before rendering.
func (db *DB) RandomEntry(ctx context.Context, includeNSFW bool) (*models.Entry, error) {
	row := db.sql.QueryRowContext(
		ctx,
		`SELECT `+entrySelectCols+`
		FROM entries
		WHERE (is_nsfw = 0 OR ? = 1)
		ORDER BY RANDOM()
		LIMIT 1`,
		boolToInt(includeNSFW),
	)

	entry, err := scanEntry(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("store: random entry: %w", err)
	}

	return &entry, nil
}

func scanEntries(rows *sql.Rows) ([]models.Entry, error) {
	var entries []models.Entry
	for rows.Next() {
		entry, err := scanEntry(rows)
		if err != nil {
			return nil, fmt.Errorf("store: scan entry: %w", err)
		}
		entries = append(entries, entry)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: iterate entries: %w", err)
	}

	return entries, nil
}

// scanEntry scans a row matching entrySelectCols into a models.Entry, converting
// nullable weekday, integer NSFW flags, RFC3339Nano timestamps, and JSON genres.
// Gotcha: column order must stay strictly synchronized with entrySelectCols.
func scanEntry(s rowScanner) (models.Entry, error) {
	var (
		e          models.Entry
		weekday    sql.NullInt64
		isNSFW     int
		genresJSON string
		createdAt  string
	)

	err := s.Scan(
		&e.ID, &e.Month, &e.Day, &e.DayKey, &weekday, &e.GalleryIndex,
		&e.StorageKey, &e.SHA256, &e.PHash, &e.Width, &e.Height, &isNSFW,
		&e.SourcePostID, &e.SourcePermalink, &e.SourceAuthor, &e.SourceURL,
		&e.Title, &e.MediaType, &e.AniListID, &e.AniListURL, &e.Description,
		&e.Score, &genresJSON, &e.Episodes, &e.Chapters, &e.Method, &e.Variant, &createdAt,
	)
	if err != nil {
		return models.Entry{}, err
	}

	if weekday.Valid {
		wd := int(weekday.Int64)
		e.Weekday = &wd
	}

	e.IsNSFW = isNSFW != 0
	e.CreatedAt = parseTime(createdAt)
	e.Genres = unmarshalGenres(genresJSON)

	return e, nil
}

// unmarshalGenres decodes the genres_json column into a slice of strings.
// Returns nil on empty or malformed JSON so bad metadata never breaks rendering.
func unmarshalGenres(raw string) []string {
	if raw == "" {
		return nil
	}

	var genres []string
	if err := json.Unmarshal([]byte(raw), &genres); err != nil {
		return nil
	}

	return genres
}
