package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/flantig/AniDay2/internal/models"
)

type sqlExecer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// SyncAuthoritative reconciles local counters with Cloudflare R2 Analytics
// inside a single BEGIN IMMEDIATE transaction: stored_bytes is overwritten
// directly while monthly Class A and Class B ops take MAX(local, authoritative)
// so laggy analytics never erase newer local reservations.
func (g *R2Guard) SyncAuthoritative(ctx context.Context, storedBytes, classAOps, classBOps int64) error {
	if storedBytes < 0 || classAOps < 0 || classBOps < 0 {
		return fmt.Errorf(
			"store: negative authoritative r2 stats (%d bytes, %d A, %d B)",
			storedBytes,
			classAOps,
			classBOps,
		)
	}

	now := g.nowUTC()
	monthKey := r2MonthKey(now)
	nowText := formatTime(now)

	return g.db.withImmediateTx(ctx, func(conn *sql.Conn) error {
		_, err := conn.ExecContext(
			ctx,
			`INSERT INTO r2_storage_state (id, stored_bytes, updated_at)
			VALUES (1, ?, ?)
			ON CONFLICT(id) DO UPDATE SET
				stored_bytes = excluded.stored_bytes,
				updated_at = excluded.updated_at`,
			storedBytes,
			nowText,
		)
		if err != nil {
			return fmt.Errorf("store: sync r2 storage: %w", err)
		}

		_, err = conn.ExecContext(
			ctx,
			`INSERT INTO r2_monthly_ops (month_key, class_a_ops, class_b_ops, updated_at)
			VALUES (?, ?, ?, ?)
			ON CONFLICT(month_key) DO UPDATE SET
				class_a_ops = MAX(r2_monthly_ops.class_a_ops, excluded.class_a_ops),
				class_b_ops = MAX(r2_monthly_ops.class_b_ops, excluded.class_b_ops),
				updated_at = excluded.updated_at`,
			monthKey,
			classAOps,
			classBOps,
			nowText,
		)
		if err != nil {
			return fmt.Errorf("store: sync r2 monthly ops: %w", err)
		}

		return nil
	})
}

// Status returns the current UTC month's R2 usage alongside configured caps.
// Missing state rows read back as zero instead of failing.
func (g *R2Guard) Status(ctx context.Context) (models.R2UsageStatus, error) {
	monthKey := r2MonthKey(g.nowUTC())
	status := models.R2UsageStatus{
		MonthKey:        monthKey,
		MaxStorageBytes: g.limits.MaxStorageBytes,
		MaxClassAOps:    g.limits.MaxClassAOps,
		MaxClassBOps:    g.limits.MaxClassBOps,
	}

	err := g.db.sql.QueryRowContext(
		ctx,
		`SELECT stored_bytes FROM r2_storage_state WHERE id = 1`,
	).Scan(&status.StoredBytes)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return models.R2UsageStatus{}, fmt.Errorf("store: read r2 storage status: %w", err)
	}

	err = g.db.sql.QueryRowContext(
		ctx,
		`SELECT class_a_ops, class_b_ops FROM r2_monthly_ops WHERE month_key = ?`,
		monthKey,
	).Scan(&status.ClassAOps, &status.ClassBOps)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return models.R2UsageStatus{}, fmt.Errorf("store: read r2 monthly ops: %w", err)
	}

	return status, nil
}

func (g *R2Guard) decrementStorage(ctx context.Context, bytes int64) error {
	if bytes < 0 {
		return fmt.Errorf("store: negative r2 storage release %d", bytes)
	}
	if bytes == 0 {
		return nil
	}

	nowText := formatTime(g.nowUTC())
	return g.db.withImmediateTx(ctx, func(conn *sql.Conn) error {
		if err := ensureStorageRow(ctx, conn, nowText); err != nil {
			return err
		}

		_, err := conn.ExecContext(
			ctx,
			`UPDATE r2_storage_state
			SET stored_bytes = MAX(0, stored_bytes - ?), updated_at = ?
			WHERE id = 1`,
			bytes,
			nowText,
		)
		if err != nil {
			return fmt.Errorf("store: decrement r2 storage: %w", err)
		}

		return nil
	})
}

func (g *R2Guard) nowUTC() time.Time {
	if g.Now != nil {
		return g.Now().UTC()
	}

	return time.Now().UTC()
}

func r2MonthKey(t time.Time) string {
	return t.UTC().Format("2006-01")
}

func normalizeR2Limits(limits R2Limits) R2Limits {
	if limits.MaxStorageBytes <= 0 {
		limits.MaxStorageBytes = DefaultR2MaxStorageBytes
	}
	if limits.MaxClassAOps <= 0 {
		limits.MaxClassAOps = DefaultR2MaxClassAOps
	}
	if limits.MaxClassBOps <= 0 {
		limits.MaxClassBOps = DefaultR2MaxClassBOps
	}

	return limits
}

func ensureStorageRow(ctx context.Context, exec sqlExecer, nowText string) error {
	_, err := exec.ExecContext(
		ctx,
		`INSERT OR IGNORE INTO r2_storage_state (id, stored_bytes, updated_at)
		VALUES (1, 0, ?)`,
		nowText,
	)
	if err != nil {
		return fmt.Errorf("store: ensure r2 storage row: %w", err)
	}

	return nil
}

func ensureMonthRow(ctx context.Context, exec sqlExecer, monthKey, nowText string) error {
	_, err := exec.ExecContext(
		ctx,
		`INSERT OR IGNORE INTO r2_monthly_ops (month_key, class_a_ops, class_b_ops, updated_at)
		VALUES (?, 0, 0, ?)`,
		monthKey,
		nowText,
	)
	if err != nil {
		return fmt.Errorf("store: ensure r2 month row: %w", err)
	}

	return nil
}
