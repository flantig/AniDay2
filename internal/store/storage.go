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

func NewLocalStore(dataDir, publicBaseURL string) *LocalStore {
	return &LocalStore{
		imagesDir:     filepath.Join(dataDir, "images"),
		publicBaseURL: strings.TrimRight(strings.TrimSpace(publicBaseURL), "/"),
	}
}

func (s *LocalStore) UsesPublicURL() bool {
	return s.publicBaseURL != ""
}

func (s *LocalStore) PublicURL(key string) string {
	clean := cleanKey(key)
	if s.publicBaseURL == "" || clean == "" {
		return ""
	}

	return s.publicBaseURL + "/" + clean
}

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

func cleanKey(key string) string {
	normalized := strings.ReplaceAll(strings.TrimSpace(key), "\\", "/")
	clean := path.Clean("/" + normalized)
	clean = strings.TrimPrefix(clean, "/")
	if clean == "." {
		return ""
	}

	return clean
}
