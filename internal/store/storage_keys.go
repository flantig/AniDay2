package store

import (
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"strings"
)

var monthNames = [12]string{
	"January",
	"February",
	"March",
	"April",
	"May",
	"June",
	"July",
	"August",
	"September",
	"October",
	"November",
	"December",
}

var monthMaxDays = [12]int{31, 29, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31}

// BuildImageKey formats a deterministic live blob key "<MM>-<MonthName>/<DD>/<sha[:12]><ext>"
// (e.g. "01-January/04/0123456789ab.jpg") matching aniday-backfill's layout.
// Rejects invalid calendar month/day values, short/non-hex SHA-256, and unsafe extensions.
func BuildImageKey(month, day int, sha256Hex, ext string) (string, error) {
	if month < 1 || month > 12 {
		return "", fmt.Errorf("store: invalid month %d", month)
	}
	if day < 1 || day > monthMaxDays[month-1] {
		return "", fmt.Errorf("store: invalid day %d for month %d", day, month)
	}

	sha, err := normalizeSHA12(sha256Hex)
	if err != nil {
		return "", err
	}

	cleanExt, err := normalizeExt(ext)
	if err != nil {
		return "", err
	}

	return fmt.Sprintf(
		"%02d-%s/%02d/%s%s",
		month,
		monthNames[month-1],
		day,
		sha,
		cleanExt,
	), nil
}

// BuildPendingKey formats a staged submission filename "<subID>_<sha[:12]><ext>"
// stored beneath <data-dir>/pending/. Rejects non-positive IDs, short/non-hex
// SHA-256 values, and non-alphanumeric extensions.
func BuildPendingKey(subID int64, sha256Hex, ext string) (string, error) {
	if subID <= 0 {
		return "", fmt.Errorf("store: invalid submission id %d", subID)
	}

	sha, err := normalizeSHA12(sha256Hex)
	if err != nil {
		return "", err
	}

	cleanExt, err := normalizeExt(ext)
	if err != nil {
		return "", err
	}

	return fmt.Sprintf("%d_%s%s", subID, sha, cleanExt), nil
}

// resolvePath resolves a relative storage key beneath rootDir while rejecting
// empty keys, absolute paths, and ".." traversals that escape rootDir.
func resolvePath(rootDir, key string) (string, error) {
	trimmed := strings.TrimSpace(key)
	if trimmed == "" {
		return "", errors.New("store: empty storage key")
	}

	if filepath.IsAbs(trimmed) || strings.HasPrefix(trimmed, "/") || strings.HasPrefix(trimmed, "\\") {
		return "", fmt.Errorf("store: invalid absolute storage key %q", key)
	}

	rootAbs, err := filepath.Abs(rootDir)
	if err != nil {
		return "", fmt.Errorf("store: resolve root dir: %w", err)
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
		return "", fmt.Errorf("store: storage key escapes root dir: %q", key)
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

func normalizeSHA12(sha256Hex string) (string, error) {
	sha := strings.ToLower(strings.TrimSpace(sha256Hex))
	if len(sha) < 12 || !isHexString(sha) {
		return "", fmt.Errorf("store: invalid sha256 %q", sha256Hex)
	}

	return sha[:12], nil
}

func normalizeExt(ext string) (string, error) {
	clean := strings.ToLower(strings.TrimSpace(ext))
	clean = strings.TrimPrefix(clean, ".")
	if clean == "" || len(clean) > 10 {
		return "", fmt.Errorf("store: invalid extension %q", ext)
	}

	for i := 0; i < len(clean); i++ {
		c := clean[i]
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')) {
			return "", fmt.Errorf("store: invalid extension %q", ext)
		}
	}

	return "." + clean, nil
}

func isHexString(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		isDigit := c >= '0' && c <= '9'
		isHex := c >= 'a' && c <= 'f'
		if !isDigit && !isHex {
			return false
		}
	}

	return true
}
