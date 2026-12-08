package store

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"
)

const r2QuotaAlertCooldownSeconds int64 = 3600

type BlobStore interface {
	Read(ctx context.Context, key string) ([]byte, error)
	Put(ctx context.Context, key string, data []byte) (created bool, err error)
	Delete(ctx context.Context, key string) error
	Exists(ctx context.Context, key string) (bool, error)
	PutPending(ctx context.Context, pendingKey string, data []byte) error
	ReadPending(ctx context.Context, pendingKey string) ([]byte, error)
	DeletePending(ctx context.Context, pendingKey string) error
	PublicURL(key string) string
	TryPublicURL(ctx context.Context, key string) (string, error)
	UsesPublicURL() bool
}

type LocalStore struct {
	imagesDir     string
	pendingDir    string
	publicBaseURL string
	r2Guard       *R2Guard
	logger        *log.Logger
	now           func() time.Time
	lastAlertUnix atomic.Int64
}

// NewLocalStore creates a LocalStore rooted at <dataDir>/images and
// <dataDir>/pending with an optional publicBaseURL (trailing slashes trimmed).
// When publicBaseURL is non-empty, UsesPublicURL returns true.
func NewLocalStore(dataDir, publicBaseURL string) *LocalStore {
	return &LocalStore{
		imagesDir:     filepath.Join(dataDir, "images"),
		pendingDir:    filepath.Join(dataDir, "pending"),
		publicBaseURL: strings.TrimRight(strings.TrimSpace(publicBaseURL), "/"),
		logger:        log.New(io.Discard, "", 0),
		now:           time.Now,
	}
}

// SetR2Guard attaches an optional R2Guard and logger so TryPublicURL enforces
// the monthly Class B read budget and emits throttled failover alerts.
func (s *LocalStore) SetR2Guard(guard *R2Guard, logger *log.Logger) {
	s.r2Guard = guard
	if logger != nil {
		s.logger = logger
	}
}

// SetClock overrides the wall-clock source used for alert throttling in tests.
func (s *LocalStore) SetClock(now func() time.Time) {
	if now != nil {
		s.now = now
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

// TryPublicURL validates key first, checks whether public URL mode is active,
// and reserves 1 R2 Class B read when an R2Guard is attached. On ErrR2QuotaExceeded,
// logs a throttled once-per-hour alert and returns ("", ErrR2QuotaExceeded) so
// callers can fall back to local Discord attachment uploads.
func (s *LocalStore) TryPublicURL(ctx context.Context, key string) (string, error) {
	clean := cleanKey(key)
	if clean == "" || s.publicBaseURL == "" {
		return "", nil
	}

	if s.r2Guard != nil {
		if err := s.r2Guard.ReserveRead(ctx, 1); err != nil {
			if errors.Is(err, ErrR2QuotaExceeded) {
				s.logQuotaAlertOncePerHour()
			}
			return "", err
		}
	}

	return s.publicBaseURL + "/" + clean, nil
}

// Read loads blob bytes from <dataDir>/images after validating key against traversal.
func (s *LocalStore) Read(ctx context.Context, key string) ([]byte, error) {
	return readFromDir(ctx, s.imagesDir, key)
}

// Put writes data atomically into <dataDir>/images using a sibling temp file,
// Sync, Close, and os.Rename. Returns created=false when target already existed
// so callers never delete a pre-existing live file during a DB rollback.
func (s *LocalStore) Put(ctx context.Context, key string, data []byte) (bool, error) {
	return writeToDir(ctx, s.imagesDir, key, data)
}

// Delete removes key from <dataDir>/images idempotently (ignoring os.ErrNotExist).
func (s *LocalStore) Delete(ctx context.Context, key string) error {
	return deleteFromDir(ctx, s.imagesDir, key)
}

// Exists reports whether key currently exists beneath <dataDir>/images.
func (s *LocalStore) Exists(ctx context.Context, key string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}

	target, err := resolvePath(s.imagesDir, key)
	if err != nil {
		return false, err
	}

	_, err = os.Stat(target)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("store: stat blob %q: %w", key, err)
	}

	return true, nil
}

// PutPending atomically stages submission image bytes beneath <dataDir>/pending.
func (s *LocalStore) PutPending(ctx context.Context, pendingKey string, data []byte) error {
	_, err := writeToDir(ctx, s.pendingDir, pendingKey, data)
	return err
}

// ReadPending loads staged submission bytes from <dataDir>/pending.
func (s *LocalStore) ReadPending(ctx context.Context, pendingKey string) ([]byte, error) {
	return readFromDir(ctx, s.pendingDir, pendingKey)
}

// DeletePending removes a staged submission file idempotently.
func (s *LocalStore) DeletePending(ctx context.Context, pendingKey string) error {
	return deleteFromDir(ctx, s.pendingDir, pendingKey)
}

func (s *LocalStore) logQuotaAlertOncePerHour() {
	nowUnix := s.now().UTC().Unix()
	for {
		prev := s.lastAlertUnix.Load()
		if prev != 0 && nowUnix-prev < r2QuotaAlertCooldownSeconds {
			return
		}
		if s.lastAlertUnix.CompareAndSwap(prev, nowUnix) {
			s.logger.Printf(
				"WARNING: R2 70%% free-tier Class B read budget exhausted; falling back to local Discord attachments",
			)
			return
		}
	}
}
