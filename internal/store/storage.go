package store

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
)

type BlobStore interface {
	Read(ctx context.Context, key string) ([]byte, error)
	PublicURL(key string) string
	UsesPublicURL() bool
}

type LocalStore struct {
	imagesDir     string
	publicBaseURL string
}

// NewLocalStore creates a LocalStore rooted at <dataDir>/images with an optional
// publicBaseURL (trailing slashes trimmed). When publicBaseURL is non-empty,
// UsesPublicURL returns true and callers embed direct URLs instead of uploading files.
func NewLocalStore(dataDir, publicBaseURL string) *LocalStore {
	return &LocalStore{
		imagesDir:     filepath.Join(dataDir, "images"),
		publicBaseURL: strings.TrimRight(strings.TrimSpace(publicBaseURL), "/"),
	}
}

func (s *LocalStore) UsesPublicURL() bool {
	return s.publicBaseURL != ""
}

// PublicURL returns <publicBaseURL>/<cleanKey> after normalizing slashes and dot
// segments via cleanKey. Returns "" when public URL mode is off or key is empty.
func (s *LocalStore) PublicURL(key string) string {
	clean := cleanKey(key)
	if s.publicBaseURL == "" || clean == "" {
		return ""
	}

	return s.publicBaseURL + "/" + clean
}

// Read loads blob bytes from <dataDir>/images after checking ctx cancellation
// and validating key against path traversal via resolvePath.
func (s *LocalStore) Read(ctx context.Context, key string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	target, err := s.resolvePath(key)
	if err != nil {
		return nil, err
	}

	data, err := os.ReadFile(target)
	if err != nil {
		return nil, fmt.Errorf("store: read blob %q: %w", key, err)
	}

	return data, nil
}

// resolvePath resolves a relative storage key beneath imagesDir while rejecting
// empty keys, absolute paths, and ".." traversals that escape imagesDir.
func (s *LocalStore) resolvePath(key string) (string, error) {
	trimmed := strings.TrimSpace(key)
	if trimmed == "" {
		return "", errors.New("store: empty storage key")
	}

	if filepath.IsAbs(trimmed) || strings.HasPrefix(trimmed, "/") || strings.HasPrefix(trimmed, "\\") {
		return "", fmt.Errorf("store: invalid absolute storage key %q", key)
	}

	rootAbs, err := filepath.Abs(s.imagesDir)
	if err != nil {
		return "", fmt.Errorf("store: resolve images dir: %w", err)
	}

	targetAbs, err := filepath.Abs(filepath.Join(rootAbs, filepath.FromSlash(trimmed)))
	if err != nil {
		return "", fmt.Errorf("store: resolve blob path: %w", err)
	}

	rel, err := filepath.Rel(rootAbs, targetAbs)
	if err != nil {
		return "", fmt.Errorf("store: check blob path: %w", err)
	}

	if rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("store: storage key escapes images dir: %q", key)
	}

	return targetAbs, nil
}

// cleanKey normalizes backslashes and collapses dot segments with path.Clean
// against "/" so URL keys cannot traverse above the public base path.
func cleanKey(key string) string {
	normalized := strings.ReplaceAll(strings.TrimSpace(key), "\\", "/")
	clean := path.Clean("/" + normalized)
	clean = strings.TrimPrefix(clean, "/")
	if clean == "." {
		return ""
	}

	return clean
}
