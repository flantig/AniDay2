package anilist

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/flantig/AniDay2/internal/models"
	"github.com/flantig/AniDay2/internal/store"
)

const (
	DefaultEndpoint    = "https://graphql.anilist.co"
	DefaultMinInterval = 2 * time.Second
	DefaultUserAgent   = "AniDay2/1.0 (Discord bot)"
	DefaultMaxRetries  = 3
	DefaultBaseBackoff = 2 * time.Second
	DefaultHTTPTimeout = 30 * time.Second
)

type Config struct {
	Endpoint    string
	UserAgent   string
	HTTPClient  *http.Client
	MinInterval time.Duration
	NoPacing    bool
	MaxRetries  int
	BaseBackoff time.Duration
}

type Client struct {
	db          *store.DB
	endpoint    string
	userAgent   string
	httpClient  *http.Client
	pacer       *requestPacer
	maxRetries  int
	baseBackoff time.Duration
}

// NewClient constructs a paced AniList GraphQL v2 client backed by an optional
// SQLite cache (db may be nil to disable caching). MaxRetries == 0 applies
// DefaultMaxRetries; pass a negative value to disable retries explicitly.
func NewClient(db *store.DB, cfg Config) *Client {
	endpoint := strings.TrimSpace(cfg.Endpoint)
	if endpoint == "" {
		endpoint = DefaultEndpoint
	}

	ua := strings.TrimSpace(cfg.UserAgent)
	if ua == "" {
		ua = DefaultUserAgent
	}

	httpClient := cfg.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{Timeout: DefaultHTTPTimeout}
	}

	minInterval := cfg.MinInterval
	if !cfg.NoPacing && minInterval == 0 {
		minInterval = DefaultMinInterval
	}

	maxRetries := cfg.MaxRetries
	if maxRetries == 0 {
		maxRetries = DefaultMaxRetries
	} else if maxRetries < 0 {
		maxRetries = 0
	}

	baseBackoff := cfg.BaseBackoff
	if baseBackoff <= 0 {
		baseBackoff = DefaultBaseBackoff
	}

	return &Client{
		db:          db,
		endpoint:    endpoint,
		userAgent:   ua,
		httpClient:  httpClient,
		pacer:       newRequestPacer(minInterval, cfg.NoPacing),
		maxRetries:  maxRetries,
		baseBackoff: baseBackoff,
	}
}

// LookupByID checks the shared anilist_cache (id:<id>) before querying AniList.
// Returns (nil, nil) for non-positive IDs or not-found responses; misses are
// not cached so transient gaps can be retried later.
func (c *Client) LookupByID(ctx context.Context, id int) (*models.AniListMedia, error) {
	if id <= 0 {
		return nil, nil
	}

	if cached, hit, err := c.getCache(ctx, idCacheKey(id)); err != nil {
		return nil, err
	} else if hit {
		return cached, nil
	}

	media, err := c.executeQuery(ctx, queryByID, map[string]any{"id": id})
	if err != nil || media == nil {
		return media, err
	}

	c.putCache(ctx, idCacheKey(media.ID), *media)
	return media, nil
}

// LookupByTitle searches AniList by title and optional normalized mediaType,
// caching hits under both title:<type>:<lower> and id:<id> to share lookups
// with aniday-backfill. Returns (nil, nil) for blank titles or misses.
func (c *Client) LookupByTitle(ctx context.Context, title, mediaType string) (*models.AniListMedia, error) {
	cleanTitle := strings.TrimSpace(title)
	if cleanTitle == "" {
		return nil, nil
	}

	normType := normalizeMediaType(mediaType)
	cacheKey := titleCacheKey(normType, cleanTitle)
	if cached, hit, err := c.getCache(ctx, cacheKey); err != nil {
		return nil, err
	} else if hit {
		return cached, nil
	}

	vars := map[string]any{"search": cleanTitle}
	if normType == models.MediaTypeAnime || normType == models.MediaTypeManga {
		vars["type"] = normType
	}

	media, err := c.executeQuery(ctx, queryByTitle, vars)
	if err != nil || media == nil {
		return media, err
	}

	c.putCache(ctx, cacheKey, *media)
	if media.ID > 0 {
		c.putCache(ctx, idCacheKey(media.ID), *media)
	}

	return media, nil
}

func (c *Client) getCache(ctx context.Context, key string) (*models.AniListMedia, bool, error) {
	if c.db == nil {
		return nil, false, nil
	}

	return c.db.GetAniListCache(ctx, key)
}

func (c *Client) putCache(ctx context.Context, key string, media models.AniListMedia) {
	if c.db == nil {
		return
	}

	_ = c.db.PutAniListCache(ctx, key, media)
}
