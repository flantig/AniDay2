package intapi

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const maxCoverBytes = 1 << 20

// newCoverHTTPClient builds the CDN client: coverTimeout deadline and no
// redirect following, so a validated anilist.co URL cannot bounce elsewhere.
func newCoverHTTPClient(transport http.RoundTripper) *http.Client {
	return &http.Client{
		Timeout:   coverTimeout,
		Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// isAllowedCoverURL accepts only https URLs on s4.anilist.co or *.anilist.co
// (port 443, no userinfo), blocking SSRF through cached cover URLs.
func isAllowedCoverURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "https" || u.User != nil {
		return false
	}
	if port := u.Port(); port != "" && port != "443" {
		return false
	}
	host := strings.ToLower(u.Hostname())

	return host == "s4.anilist.co" || strings.HasSuffix(host, ".anilist.co")
}

func detectCoverContentType(data []byte) (string, bool) {
	switch {
	case len(data) >= 3 && data[0] == 0xFF && data[1] == 0xD8 && data[2] == 0xFF:
		return "image/jpeg", true
	case len(data) >= 8 && bytes.Equal(data[:8], []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}):
		return "image/png", true
	case len(data) >= 12 && bytes.Equal(data[:4], []byte("RIFF")) && bytes.Equal(data[8:12], []byte("WEBP")):
		return "image/webp", true
	default:
		return "", false
	}
}

// serveLocalCoverFile reads a cached cover file from disk, verifies its image
// magic bytes (JPEG, PNG, or WebP), and serves it with ETag/Cache-Control
// headers. Returns false if the file is missing, unreadable, or invalid.
func serveLocalCoverFile(w http.ResponseWriter, r *http.Request, path string) bool {
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	ct, ok := detectCoverContentType(data)
	if !ok {
		return false
	}

	serveCoverBytes(w, r, data, ct)
	return true
}

func serveCoverBytes(w http.ResponseWriter, r *http.Request, data []byte, contentType string) {
	sum := sha256.Sum256(data)
	etag := `"` + hex.EncodeToString(sum[:]) + `"`

	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "public, max-age=604800")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if etagMatches(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}

	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	_, _ = w.Write(data)
}

// writeCoverAtomic writes to a temp file in the target dir then renames it,
// so concurrent readers never see a partially written cover.
func writeCoverAtomic(target string, data []byte) error {
	dir := filepath.Dir(target)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}

	tmp, err := os.CreateTemp(dir, ".cover-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpPath) }

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return err
	}
	if err := os.Rename(tmpPath, target); err != nil {
		cleanup()
		return err
	}

	return nil
}
