package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/flantig/AniDay2/internal/models"
)

// GetAniListCache reads and unmarshals a cached AniListMedia record by lookupKey
// (e.g. "id:123" or "title:ANIME:frieren") using the schema shared with
// aniday-backfill. Returns (nil, false, nil) on a cache miss.
func (db *DB) GetAniListCache(ctx context.Context, lookupKey string) (*models.AniListMedia, bool, error) {
	var mediaJSON string
	err := db.sql.QueryRowContext(
		ctx,
		`SELECT media_json FROM anilist_cache WHERE lookup_key = ?`,
		lookupKey,
	).Scan(&mediaJSON)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("store: get anilist cache: %w", err)
	}

	var media models.AniListMedia
	if err := json.Unmarshal([]byte(mediaJSON), &media); err != nil {
		return nil, false, fmt.Errorf("store: unmarshal anilist cache: %w", err)
	}

	return &media, true, nil
}

// PutAniListCache upserts a JSON-serialized AniListMedia record into the shared
// anilist_cache table stamped with the current UTC time.
func (db *DB) PutAniListCache(ctx context.Context, lookupKey string, media models.AniListMedia) error {
	raw, err := json.Marshal(media)
	if err != nil {
		return fmt.Errorf("store: marshal anilist media: %w", err)
	}

	_, err = db.sql.ExecContext(
		ctx,
		`INSERT INTO anilist_cache (lookup_key, media_json, updated_at)
		VALUES (?, ?, ?)
		ON CONFLICT(lookup_key) DO UPDATE SET
			media_json = excluded.media_json,
			updated_at = excluded.updated_at`,
		lookupKey,
		string(raw),
		formatTime(time.Now().UTC()),
	)
	if err != nil {
		return fmt.Errorf("store: put anilist cache: %w", err)
	}

	return nil
}

// DeleteAniListCache removes a cached AniListMedia record by lookupKey so a
// legacy row missing newer fields (such as cover_url) can be re-fetched cleanly.
func (db *DB) DeleteAniListCache(ctx context.Context, lookupKey string) error {
	if _, err := db.sql.ExecContext(ctx, `DELETE FROM anilist_cache WHERE lookup_key = ?`, lookupKey); err != nil {
		return fmt.Errorf("store: delete anilist cache: %w", err)
	}

	return nil
}
