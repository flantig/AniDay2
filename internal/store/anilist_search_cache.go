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

// AniListSearchCacheTTL bounds how long a search query result slice stays fresh.
const AniListSearchCacheTTL = 7 * 24 * time.Hour

// GetAniListSearchCache loads a cached search result slice for queryKey when
// updated_at is within ttl of time.Now().UTC(). Stale or missing entries return
// (nil, false, nil) without deleting the row so an upsert overwrites it later.
func (db *DB) GetAniListSearchCache(
	ctx context.Context,
	queryKey string,
	ttl time.Duration,
) ([]models.AniListMedia, bool, error) {
	var itemsJSON, updatedAt string
	err := db.sql.QueryRowContext(
		ctx,
		`SELECT items_json, updated_at FROM anilist_search_cache WHERE query_key = ?`,
		queryKey,
	).Scan(&itemsJSON, &updatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("store: get anilist search cache: %w", err)
	}

	updated := parseTime(updatedAt)
	if updated.IsZero() || ttl <= 0 || time.Since(updated) > ttl {
		return nil, false, nil
	}

	var items []models.AniListMedia
	if err := json.Unmarshal([]byte(itemsJSON), &items); err != nil {
		return nil, false, fmt.Errorf("store: unmarshal anilist search cache: %w", err)
	}
	if items == nil {
		items = []models.AniListMedia{}
	}

	return items, true, nil
}

// PutAniListSearchCache upserts a JSON-serialized slice of AniListMedia search
// hits under queryKey stamped with the current UTC time.
func (db *DB) PutAniListSearchCache(
	ctx context.Context,
	queryKey string,
	items []models.AniListMedia,
) error {
	if items == nil {
		items = []models.AniListMedia{}
	}
	raw, err := json.Marshal(items)
	if err != nil {
		return fmt.Errorf("store: marshal anilist search cache: %w", err)
	}

	_, err = db.sql.ExecContext(
		ctx,
		`INSERT INTO anilist_search_cache (query_key, items_json, updated_at)
		VALUES (?, ?, ?)
		ON CONFLICT(query_key) DO UPDATE SET
			items_json = excluded.items_json,
			updated_at = excluded.updated_at`,
		queryKey,
		string(raw),
		formatTime(time.Now().UTC()),
	)
	if err != nil {
		return fmt.Errorf("store: put anilist search cache: %w", err)
	}

	return nil
}
