package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

const (
	// 70% of Cloudflare R2's free tier (10 GB storage, 1M Class A, 10M Class B).
	DefaultR2MaxStorageBytes int64 = 7_000_000_000
	DefaultR2MaxClassAOps    int64 = 700_000
	DefaultR2MaxClassBOps    int64 = 7_000_000
)

var ErrR2QuotaExceeded = errors.New("store: r2 70% free-tier quota exceeded")

type R2Limits struct {
	MaxStorageBytes int64
	MaxClassAOps    int64
	MaxClassBOps    int64
}

type R2Guard struct {
	db     *DB
	limits R2Limits
	Now    func() time.Time
}

// DefaultR2Limits returns the default 70% free-tier budget caps for R2.
func DefaultR2Limits() R2Limits {
	return R2Limits{
		MaxStorageBytes: DefaultR2MaxStorageBytes,
		MaxClassAOps:    DefaultR2MaxClassAOps,
		MaxClassBOps:    DefaultR2MaxClassBOps,
	}
}

// NewR2Guard creates a SQLite-backed R2 quota guard. Any non-positive limit in
// limits falls back to the 70% free-tier default; Now defaults to time.Now.
func NewR2Guard(db *DB, limits R2Limits) *R2Guard {
	return &R2Guard{
		db:     db,
		limits: normalizeR2Limits(limits),
		Now:    time.Now,
	}
}

// SeedInitialStorage initializes the singleton r2_storage_state row via INSERT
// OR IGNORE so an existing bucket's byte count can be seeded once on startup
// without clobbering later reservations or authoritative syncs.
func (g *R2Guard) SeedInitialStorage(ctx context.Context, initialBytes int64) error {
	if initialBytes < 0 {
		return fmt.Errorf("store: negative initial r2 storage bytes %d", initialBytes)
	}

	now := formatTime(g.nowUTC())
	_, err := g.db.sql.ExecContext(
		ctx,
		`INSERT OR IGNORE INTO r2_storage_state (id, stored_bytes, updated_at)
		VALUES (1, ?, ?)`,
		initialBytes,
		now,
	)
	if err != nil {
		return fmt.Errorf("store: seed r2 storage: %w", err)
	}

	return nil
}

// ReserveRead atomically reserves ops Class B reads for the current UTC month
// via a single conditional UPDATE after ensuring the month row exists.
// Returns ErrR2QuotaExceeded without mutating counts if the cap would be exceeded.
func (g *R2Guard) ReserveRead(ctx context.Context, ops int64) error {
	if ops < 0 {
		return fmt.Errorf("store: negative r2 read ops %d", ops)
	}

	now := g.nowUTC()
	monthKey := r2MonthKey(now)
	nowText := formatTime(now)

	if err := ensureMonthRow(ctx, g.db.sql, monthKey, nowText); err != nil {
		return err
	}
	if ops == 0 {
		return nil
	}

	res, err := g.db.sql.ExecContext(
		ctx,
		`UPDATE r2_monthly_ops
		SET class_b_ops = class_b_ops + ?, updated_at = ?
		WHERE month_key = ? AND class_b_ops + ? <= ?`,
		ops,
		nowText,
		monthKey,
		ops,
		g.limits.MaxClassBOps,
	)
	if err != nil {
		return fmt.Errorf("store: reserve r2 reads: %w", err)
	}

	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("store: reserve r2 reads rows affected: %w", err)
	}
	if affected != 1 {
		return ErrR2QuotaExceeded
	}

	return nil
}

// ReserveWrite atomically checks and reserves both stored_bytes and monthly
// Class A ops inside a single BEGIN IMMEDIATE transaction on a pinned conn.
// Returns ErrR2QuotaExceeded and rolls back both tables if either cap fails.
func (g *R2Guard) ReserveWrite(ctx context.Context, byteDelta, classAOps int64) error {
	if byteDelta < 0 || classAOps < 0 {
		return fmt.Errorf("store: negative r2 write reservation (%d bytes, %d ops)", byteDelta, classAOps)
	}

	now := g.nowUTC()
	monthKey := r2MonthKey(now)
	nowText := formatTime(now)

	return g.db.withImmediateTx(ctx, func(conn *sql.Conn) error {
		if err := ensureStorageRow(ctx, conn, nowText); err != nil {
			return err
		}
		if err := ensureMonthRow(ctx, conn, monthKey, nowText); err != nil {
			return err
		}

		res, err := conn.ExecContext(
			ctx,
			`UPDATE r2_storage_state
			SET stored_bytes = stored_bytes + ?, updated_at = ?
			WHERE id = 1 AND stored_bytes + ? <= ?`,
			byteDelta,
			nowText,
			byteDelta,
			g.limits.MaxStorageBytes,
		)
		if err != nil {
			return fmt.Errorf("store: reserve r2 storage: %w", err)
		}
		if affected, err := res.RowsAffected(); err != nil {
			return fmt.Errorf("store: reserve r2 storage rows affected: %w", err)
		} else if affected != 1 {
			return ErrR2QuotaExceeded
		}

		res, err = conn.ExecContext(
			ctx,
			`UPDATE r2_monthly_ops
			SET class_a_ops = class_a_ops + ?, updated_at = ?
			WHERE month_key = ? AND class_a_ops + ? <= ?`,
			classAOps,
			nowText,
			monthKey,
			classAOps,
			g.limits.MaxClassAOps,
		)
		if err != nil {
			return fmt.Errorf("store: reserve r2 class a ops: %w", err)
		}
		if affected, err := res.RowsAffected(); err != nil {
			return fmt.Errorf("store: reserve r2 class a rows affected: %w", err)
		} else if affected != 1 {
			return ErrR2QuotaExceeded
		}

		return nil
	})
}

// ReleaseWriteStorage decrements stored_bytes (clamped at >= 0) after a failed
// upload while intentionally keeping class_a_ops charged, since Cloudflare can
// still bill Class A requests that reached R2 before failing.
func (g *R2Guard) ReleaseWriteStorage(ctx context.Context, byteDelta int64) error {
	return g.decrementStorage(ctx, byteDelta)
}

// RecordDelete decrements stored_bytes (clamped at >= 0) after deleting an R2
// object. Deletes are free on R2 so monthly operation counters are untouched.
func (g *R2Guard) RecordDelete(ctx context.Context, freedBytes int64) error {
	return g.decrementStorage(ctx, freedBytes)
}
