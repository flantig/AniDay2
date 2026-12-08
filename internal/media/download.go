package media

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	DefaultDownloadTimeout = 30 * time.Second
	maxDownloadRedirects   = 5
	downloadUserAgent      = "AniDay2/1.0 (Discord bot)"
)

var (
	ErrDisallowedAttachmentURL = errors.New("media: attachment URL must use https on Discord CDN")
	ErrAttachmentTooLarge      = errors.New("media: attachment exceeds size limit")
	ErrNonImageAttachment      = errors.New("media: attachment is not a supported image")
)

// ValidateDiscordAttachmentURL ensures rawURL uses https with no userinfo and
// targets cdn.discordapp.com or media.discordapp.net (exact hostname match).
func ValidateDiscordAttachmentURL(rawURL string) error {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return fmt.Errorf("%w: %v", ErrDisallowedAttachmentURL, err)
	}

	if !strings.EqualFold(parsed.Scheme, "https") {
		return fmt.Errorf("%w: scheme %q", ErrDisallowedAttachmentURL, parsed.Scheme)
	}
	if parsed.User != nil {
		return fmt.Errorf("%w: userinfo not allowed", ErrDisallowedAttachmentURL)
	}

	host := strings.ToLower(parsed.Hostname())
	if host != "cdn.discordapp.com" && host != "media.discordapp.net" {
		return fmt.Errorf("%w: host %q", ErrDisallowedAttachmentURL, host)
	}
	if port := parsed.Port(); port != "" && port != "443" {
		return fmt.Errorf("%w: port %q", ErrDisallowedAttachmentURL, port)
	}

	return nil
}

// DownloadDiscordAttachment downloads an image from Discord CDN using a 30s
// timeout, enforcing ValidateDiscordAttachmentURL on the initial URL and every
// redirect hop, bounding reads to maxBytes+1, and rejecting non-image payloads.
func DownloadDiscordAttachment(ctx context.Context, rawURL string, maxBytes int64) ([]byte, error) {
	return downloadDiscordAttachment(ctx, nil, rawURL, maxBytes)
}

func downloadDiscordAttachment(
	ctx context.Context,
	transport http.RoundTripper,
	rawURL string,
	maxBytes int64,
) ([]byte, error) {
	if maxBytes <= 0 {
		return nil, fmt.Errorf("media: invalid maxBytes %d", maxBytes)
	}
	if err := ValidateDiscordAttachmentURL(rawURL); err != nil {
		return nil, err
	}

	client := &http.Client{
		Timeout:   DefaultDownloadTimeout,
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxDownloadRedirects {
				return errors.New("media: too many redirects")
			}
			return ValidateDiscordAttachmentURL(req.URL.String())
		},
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSpace(rawURL), nil)
	if err != nil {
		return nil, fmt.Errorf("media: build download request: %w", err)
	}
	req.Header.Set("User-Agent", downloadUserAgent)

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("media: download attachment: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("media: attachment HTTP %d", resp.StatusCode)
	}
	if resp.ContentLength > maxBytes {
		return nil, ErrAttachmentTooLarge
	}

	if err := validateResponseContentType(resp.Header.Get("Content-Type")); err != nil {
		return nil, err
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("media: read attachment body: %w", err)
	}
	if int64(len(data)) > maxBytes {
		return nil, ErrAttachmentTooLarge
	}
	if len(data) == 0 {
		return nil, ErrNonImageAttachment
	}

	sniffed := http.DetectContentType(data)
	if !strings.HasPrefix(sniffed, "image/") {
		return nil, fmt.Errorf("%w: sniffed %q", ErrNonImageAttachment, sniffed)
	}

	return data, nil
}

func validateResponseContentType(raw string) error {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}

	mediaType, _, err := mime.ParseMediaType(trimmed)
	if err != nil {
		return fmt.Errorf("%w: invalid content-type %q", ErrNonImageAttachment, raw)
	}

	lower := strings.ToLower(mediaType)
	if strings.HasPrefix(lower, "image/") || lower == "application/octet-stream" {
		return nil
	}

	return fmt.Errorf("%w: content-type %q", ErrNonImageAttachment, mediaType)
}
