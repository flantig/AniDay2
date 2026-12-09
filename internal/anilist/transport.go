package anilist

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/flantig/AniDay2/internal/models"
)

const (
	mediaFields = `
		id type siteUrl isAdult averageScore genres episodes chapters
		description(asHtml: false)
		coverImage { large }
		title { userPreferred english romaji }
	`
	queryByID    = `query ($id: Int) { Media(id: $id) {` + mediaFields + `} }`
	queryByTitle = `query ($search: String, $type: MediaType) { Media(search: $search, type: $type) {` + mediaFields + `} }`
)

// executeQuery fetches a single Media payload via executeRaw, returning
// (nil, nil) on HTTP or GraphQL 404 misses.
func (c *Client) executeQuery(
	ctx context.Context,
	query string,
	vars map[string]any,
) (*models.AniListMedia, error) {
	parsed, err := c.executeRaw(ctx, query, vars)
	if err != nil || parsed == nil {
		return nil, err
	}

	if parsed.Data.Media == nil {
		if len(parsed.Errors) > 0 && parsed.Errors[0].Status != http.StatusNotFound {
			return nil, fmt.Errorf("anilist: graphql error: %s", parsed.Errors[0].Message)
		}
		return nil, nil
	}

	return convertWireMedia(parsed.Data.Media), nil
}

// executeRaw sends a GraphQL request through the shared pacer and retries
// transient failures (network errors, HTTP 429, 5xx) using server rate-limit
// headers or clamped exponential backoff.
func (c *Client) executeRaw(
	ctx context.Context,
	query string,
	vars map[string]any,
) (*graphQLResponse, error) {
	bodyBytes, err := json.Marshal(map[string]any{
		"query":     query,
		"variables": vars,
	})
	if err != nil {
		return nil, fmt.Errorf("anilist: marshal query: %w", err)
	}

	var lastErr error
	for attempt := 0; attempt <= c.maxRetries; attempt++ {
		if err := c.pacer.wait(ctx); err != nil {
			return nil, err
		}

		parsed, wait, retryable, err := c.doOnce(ctx, bodyBytes)
		if err == nil {
			return parsed, nil
		}

		lastErr = err
		if !retryable || attempt == c.maxRetries {
			return nil, lastErr
		}
		if wait <= 0 {
			wait = clampWait(c.baseBackoff << attempt)
		}
		if err := sleepContext(ctx, wait); err != nil {
			return nil, err
		}
	}

	return nil, lastErr
}

// doOnce executes a single AniList POST, proactively defers the pacer on low
// rate-limit headers, and classifies retryability. HTTP 404 returns nil without error.
func (c *Client) doOnce(
	ctx context.Context,
	bodyBytes []byte,
) (*graphQLResponse, time.Duration, bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, 0, false, err
	}
	req.Header.Set("User-Agent", c.userAgent)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, 0, false, ctx.Err()
		}
		return nil, 0, true, fmt.Errorf("anilist: request failed: %w", err)
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
	}()

	c.noteRateLimitHeaders(resp.Header)

	if resp.StatusCode == http.StatusNotFound {
		return nil, 0, false, nil
	}
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
		return nil, parseRateLimitWait(resp.Header, time.Now()), true, fmt.Errorf("anilist: HTTP %d", resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, 0, false, fmt.Errorf("anilist: HTTP %d", resp.StatusCode)
	}

	var parsed graphQLResponse
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return nil, 0, false, fmt.Errorf("anilist: decode response: %w", err)
	}

	return &parsed, 0, false, nil
}

func (c *Client) noteRateLimitHeaders(h http.Header) {
	remStr := strings.TrimSpace(h.Get("X-RateLimit-Remaining"))
	if remStr == "" {
		return
	}
	if rem, err := strconv.Atoi(remStr); err != nil || rem > 1 {
		return
	}
	if wait := parseRateLimitWait(h, time.Now()); wait > 0 {
		c.pacer.deferUntil(time.Now().Add(wait))
	}
}
