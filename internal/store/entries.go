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
	id, month, day, day_key, gallery_index, storage_key, sha256, phash,
	width, height, is_nsfw, source_post_id, source_permalink, source_author,
	source_url, title, media_type, anilist_id, anilist_url, description,
	score, genres_json, episodes, chapters, method, created_at
`

type rowScanner interface {
	Scan(dest ...any) error
}

func (db *DB) ListByDayKey(ctx context.Context, dayKey string, includeNSFW bool) ([]models.Entry, error) {
	rows, err := db.sql.QueryContext(
		ctx,
		`SELECT `+entrySelectCols+`
		FROM entries
		WHERE day_key = ? AND (is_nsfw = 0 OR ? = 1)
		ORDER BY id ASC`,
		dayKey,
		boolToInt(includeNSFW),
	)
	if err != nil {
		return nil, fmt.Errorf("store: list entries by day key: %w", err)
	}
	defer rows.Close()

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

func (db *DB) EntryIndexInDay(ctx context.Context, entryID int64, dayKey string, includeNSFW bool) (int, int, error) {
	rows, err := db.sql.QueryContext(
		ctx,
		`SELECT id
		FROM entries
		WHERE day_key = ? AND (is_nsfw = 0 OR ? = 1)
		ORDER BY id ASC`,
		dayKey,
		boolToInt(includeNSFW),
	)
	if err != nil {
		return 0, 0, fmt.Errorf("store: entry index in day: %w", err)
	}
	defer rows.Close()

	idx := -1
	total := 0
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

func scanEntry(s rowScanner) (models.Entry, error) {
	var (
		e          models.Entry
		isNSFW     int
		genresJSON string
		createdAt  string
	)

	err := s.Scan(
		&e.ID,
		&e.Month,
		&e.Day,
		&e.DayKey,
		&e.GalleryIndex,
		&e.StorageKey,
		&e.SHA256,
		&e.PHash,
		&e.Width,
		&e.Height,
		&isNSFW,
		&e.SourcePostID,
		&e.SourcePermalink,
		&e.SourceAuthor,
		&e.SourceURL,
		&e.Title,
		&e.MediaType,
		&e.AniListID,
		&e.AniListURL,
		&e.Description,
		&e.Score,
		&genresJSON,
		&e.Episodes,
		&e.Chapters,
		&e.Method,
		&createdAt,
	)
	if err != nil {
		return models.Entry{}, err
	}

	e.IsNSFW = isNSFW != 0
	e.CreatedAt = parseTime(createdAt)
	e.Genres = unmarshalGenres(genresJSON)

	return e, nil
}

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
