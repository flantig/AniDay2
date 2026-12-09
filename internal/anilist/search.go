package anilist

import (
	"context"
	"fmt"
	"strings"

	"github.com/flantig/AniDay2/internal/models"
	"github.com/flantig/AniDay2/internal/store"
)

const querySearchPage = `query ($search: String) {
	Page(page: 1, perPage: 6) {
		media(search: $search, sort: [SEARCH_MATCH, POPULARITY_DESC]) {` + mediaFields + `}
	}
}`

// SearchPage queries up to 6 ANIME/MANGA matches for query through the shared
// 2s requestPacer, caching the result slice for 7 days in anilist_search_cache
// and upserting each item (with CoverURL) into anilist_cache (id:<id>) so
// follow-up cover requests hit SQLite immediately without an extra GraphQL call.
func (c *Client) SearchPage(ctx context.Context, query string) ([]models.AniListMedia, error) {
	clean := strings.TrimSpace(query)
	if clean == "" {
		return []models.AniListMedia{}, nil
	}

	cacheKey := searchCacheKey(clean)
	if cached, hit, err := c.getSearchCache(ctx, cacheKey); err != nil {
		return nil, err
	} else if hit {
		return cached, nil
	}

	parsed, err := c.executeRaw(ctx, querySearchPage, map[string]any{"search": clean})
	if err != nil {
		return nil, err
	}
	if parsed != nil && len(parsed.Errors) > 0 {
		return nil, fmt.Errorf("anilist: graphql error: %s", parsed.Errors[0].Message)
	}

	items := make([]models.AniListMedia, 0, 6)
	if parsed != nil && parsed.Data.Page != nil {
		for i := range parsed.Data.Page.Media {
			item := convertWireMedia(&parsed.Data.Page.Media[i])
			if item.ID <= 0 {
				continue
			}
			if item.MediaType != models.MediaTypeAnime && item.MediaType != models.MediaTypeManga {
				continue
			}
			items = append(items, *item)
			c.putCache(ctx, idCacheKey(item.ID), *item)
		}
	}

	c.putSearchCache(ctx, cacheKey, items)
	return items, nil
}

func searchCacheKey(query string) string {
	return "search:v1:" + strings.ToLower(strings.TrimSpace(query))
}

func (c *Client) getSearchCache(ctx context.Context, key string) ([]models.AniListMedia, bool, error) {
	if c.db == nil {
		return nil, false, nil
	}

	return c.db.GetAniListSearchCache(ctx, key, store.AniListSearchCacheTTL)
}

func (c *Client) putSearchCache(ctx context.Context, key string, items []models.AniListMedia) {
	if c.db == nil {
		return
	}

	_ = c.db.PutAniListSearchCache(ctx, key, items)
}
