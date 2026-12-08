package store

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"
)

const (
	DefaultCloudflareGraphQLURL = "https://api.cloudflare.com/client/v4/graphql"
	DefaultR2PollInterval       = 15 * time.Minute
	r2PollerHTTPTimeout         = 30 * time.Second
)

type R2PollerConfig struct {
	AccountID  string
	APIToken   string
	BucketName string
	Endpoint   string
	Interval   time.Duration
	HTTPClient *http.Client
	Now        func() time.Time
	Logger     *log.Logger
}

type R2Poller struct {
	guard      *R2Guard
	accountID  string
	apiToken   string
	bucketName string
	endpoint   string
	interval   time.Duration
	httpClient *http.Client
	now        func() time.Time
	logger     *log.Logger
}

// NewR2Poller builds an optional Cloudflare R2 GraphQL analytics poller that
// periodically reconciles guard against authoritative storage and monthly ops.
// Defaults Endpoint to Cloudflare GraphQL v4 and Interval to 15m.
func NewR2Poller(guard *R2Guard, cfg R2PollerConfig) *R2Poller {
	endpoint := strings.TrimSpace(cfg.Endpoint)
	if endpoint == "" {
		endpoint = DefaultCloudflareGraphQLURL
	}

	interval := cfg.Interval
	if interval <= 0 {
		interval = DefaultR2PollInterval
	}

	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: r2PollerHTTPTimeout}
	}

	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}

	logger := cfg.Logger
	if logger == nil {
		logger = log.New(io.Discard, "", 0)
	}

	return &R2Poller{
		guard:      guard,
		accountID:  strings.TrimSpace(cfg.AccountID),
		apiToken:   strings.TrimSpace(cfg.APIToken),
		bucketName: strings.TrimSpace(cfg.BucketName),
		endpoint:   endpoint,
		interval:   interval,
		httpClient: client,
		now:        nowFn,
		logger:     logger,
	}
}

func (p *R2Poller) Enabled() bool {
	return p != nil &&
		p.guard != nil &&
		p.accountID != "" &&
		p.apiToken != "" &&
		p.bucketName != ""
}

// Start runs an immediate analytics poll and then polls on p.interval until
// ctx is canceled. No-ops immediately when credentials or guard are not configured.
func (p *R2Poller) Start(ctx context.Context) {
	if !p.Enabled() {
		return
	}

	if err := p.PollOnce(ctx); err != nil && ctx.Err() == nil {
		p.logger.Printf("r2 analytics poll failed: %v", err)
	}

	ticker := time.NewTicker(p.interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := p.PollOnce(ctx); err != nil && ctx.Err() == nil {
				p.logger.Printf("r2 analytics poll failed: %v", err)
			}
		}
	}
}

// PollOnce queries Cloudflare R2 GraphQL analytics for the latest storage
// snapshot (payloadSize + metadataSize) and UTC month-to-date Class A/B ops,
// then reconciles p.guard via SyncAuthoritative.
func (p *R2Poller) PollOnce(ctx context.Context) error {
	if !p.Enabled() {
		return nil
	}

	now := p.now().UTC()
	monthStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	storageStart := now.Add(-48 * time.Hour)

	rawBody, err := json.Marshal(map[string]any{
		"query": r2AnalyticsGraphQLQuery,
		"variables": map[string]any{
			"accountTag":   p.accountID,
			"bucketName":   p.bucketName,
			"storageStart": storageStart.Format(time.RFC3339),
			"opsStart":     monthStart.Format(time.RFC3339),
			"opsEnd":       now.Format(time.RFC3339),
		},
	})
	if err != nil {
		return fmt.Errorf("store: marshal r2 graphql query: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.endpoint, bytes.NewReader(rawBody))
	if err != nil {
		return fmt.Errorf("store: build r2 graphql request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+p.apiToken)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "AniDay2/1.0 (Discord bot)")

	resp, err := p.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("store: send r2 graphql request: %w", err)
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
	}()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("store: r2 graphql HTTP %d", resp.StatusCode)
	}

	var parsed r2GraphQLResponse
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return fmt.Errorf("store: decode r2 graphql response: %w", err)
	}
	if len(parsed.Errors) > 0 {
		return fmt.Errorf("store: r2 graphql error: %s", parsed.Errors[0].Message)
	}

	storedBytes, classA, classB := extractR2Totals(parsed)
	return p.guard.SyncAuthoritative(ctx, storedBytes, classA, classB)
}
