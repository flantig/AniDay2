package store

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

func readFromDir(ctx context.Context, rootDir, key string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	target, err := resolvePath(rootDir, key)
	if err != nil {
		return nil, err
	}

	data, err := os.ReadFile(target)
	if err != nil {
		return nil, fmt.Errorf("store: read blob %q: %w", key, err)
	}

	return data, nil
}

// writeToDir writes data atomically via a hidden sibling temp file, fsync, and
// rename. Reports created=false if target already existed before the write so
// callers know whether removing target on rollback is safe.
func writeToDir(ctx context.Context, rootDir, key string, data []byte) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}

	target, err := resolvePath(rootDir, key)
	if err != nil {
		return false, err
	}

	_, statErr := os.Stat(target)
	if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
		return false, fmt.Errorf("store: stat blob %q: %w", key, statErr)
	}
	existed := statErr == nil

	dir := filepath.Dir(target)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return false, fmt.Errorf("store: mkdir %s: %w", dir, err)
	}

	tmp, err := os.CreateTemp(dir, "."+filepath.Base(target)+".*.tmp")
	if err != nil {
		return false, fmt.Errorf("store: create temp file: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpPath) }

	if err := tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		cleanup()
		return false, fmt.Errorf("store: chmod temp file: %w", err)
	}

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		cleanup()
		return false, fmt.Errorf("store: write temp file: %w", err)
	}

	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		cleanup()
		return false, fmt.Errorf("store: sync temp file: %w", err)
	}

	if err := tmp.Close(); err != nil {
		cleanup()
		return false, fmt.Errorf("store: close temp file: %w", err)
	}

	if err := os.Rename(tmpPath, target); err != nil {
		cleanup()
		return false, fmt.Errorf("store: rename temp file: %w", err)
	}

	return !existed, nil
}

func deleteFromDir(ctx context.Context, rootDir, key string) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	target, err := resolvePath(rootDir, key)
	if err != nil {
		return err
	}

	if err := os.Remove(target); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("store: delete blob %q: %w", key, err)
	}

	return nil
}
