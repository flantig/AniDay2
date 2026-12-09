package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/flantig/AniDay2/internal/models"
)

// UpdatePendingSubmission updates editable metadata on a pending submission.
// Guarded by WHERE id = ? AND status = 'pending'; returns ErrSubmissionNotPending
// if already decided and preserves pending_key when sub.PendingKey is empty.
func (db *DB) UpdatePendingSubmission(ctx context.Context, sub models.Submission) error {
	nowText := formatTime(time.Now().UTC())
	res, err := db.sql.ExecContext(
		ctx,
		`UPDATE submissions
		SET month = ?, day = ?, day_key = ?,
			pending_key = CASE WHEN ? != '' THEN ? ELSE pending_key END,
			is_nsfw = ?, title = ?, media_type = ?, anilist_id = ?,
			anilist_url = ?, description = ?, score = ?, genres_json = ?,
			episodes = ?, chapters = ?, updated_at = ?
		WHERE id = ? AND status = ?`,
		sub.Month, sub.Day, sub.DayKey,
		sub.PendingKey, sub.PendingKey,
		boolToInt(sub.IsNSFW), sub.Title, defaultMediaType(sub.MediaType),
		sub.AniListID, sub.AniListURL, sub.Description, sub.Score,
		marshalGenres(sub.Genres), sub.Episodes, sub.Chapters,
		nowText, sub.ID, models.SubmissionStatusPending,
	)
	if err != nil {
		if mapped := submissionUniqueErr(err); mapped != nil {
			return mapped
		}
		return fmt.Errorf("store: update pending submission: %w", err)
	}

	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("store: update pending rows affected: %w", err)
	}
	if affected != 1 {
		return ErrSubmissionNotPending
	}

	return nil
}

// RejectSubmission atomically transitions a pending submission to rejected and
// returns its pending_key so the caller can remove the staged image file.
// Returns ErrSubmissionNotPending if the row does not exist or was already decided.
func (db *DB) RejectSubmission(ctx context.Context, id int64) (string, error) {
	nowText := formatTime(time.Now().UTC())
	var pendingKey string

	err := db.withImmediateTx(ctx, func(conn *sql.Conn) error {
		err := conn.QueryRowContext(
			ctx,
			`SELECT pending_key FROM submissions WHERE id = ? AND status = ?`,
			id,
			models.SubmissionStatusPending,
		).Scan(&pendingKey)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrSubmissionNotPending
		}
		if err != nil {
			return fmt.Errorf("store: read submission for reject: %w", err)
		}

		res, err := conn.ExecContext(
			ctx,
			`UPDATE submissions SET status = ?, updated_at = ? WHERE id = ? AND status = ?`,
			models.SubmissionStatusRejected,
			nowText,
			id,
			models.SubmissionStatusPending,
		)
		if err != nil {
			return fmt.Errorf("store: reject submission: %w", err)
		}
		if affected, err := res.RowsAffected(); err != nil {
			return fmt.Errorf("store: reject submission rows affected: %w", err)
		} else if affected != 1 {
			return ErrSubmissionNotPending
		}

		return nil
	})
	if err != nil {
		return "", err
	}

	return pendingKey, nil
}

// DeleteSubmission removes a submission row by ID, used to clean up an orphaned
// row if posting its review card to Discord fails before review starts.
func (db *DB) DeleteSubmission(ctx context.Context, id int64) error {
	_, err := db.sql.ExecContext(ctx, `DELETE FROM submissions WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("store: delete submission: %w", err)
	}

	return nil
}

// ApproveSubmission atomically marks a pending submission approved and inserts
// its live entry row inside a single BEGIN IMMEDIATE transaction. Prevents
// double-approval races by requiring RowsAffected == 1 on the status transition.
func (db *DB) ApproveSubmission(
	ctx context.Context,
	id int64,
	finalStorageKey string,
) (int64, string, error) {
	nowText := formatTime(time.Now().UTC())
	var (
		entryID    int64
		pendingKey string
	)

	err := db.withImmediateTx(ctx, func(conn *sql.Conn) error {
		row := conn.QueryRowContext(
			ctx,
			`SELECT `+submissionSelectCols+` FROM submissions WHERE id = ? AND status = ?`,
			id,
			models.SubmissionStatusPending,
		)
		sub, err := scanSubmission(row)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrSubmissionNotPending
		}
		if err != nil {
			return fmt.Errorf("store: load pending submission: %w", err)
		}

		res, err := conn.ExecContext(
			ctx,
			`UPDATE submissions SET status = ?, updated_at = ? WHERE id = ? AND status = ?`,
			models.SubmissionStatusApproved,
			nowText,
			id,
			models.SubmissionStatusPending,
		)
		if err != nil {
			return fmt.Errorf("store: mark submission approved: %w", err)
		}
		if affected, err := res.RowsAffected(); err != nil {
			return fmt.Errorf("store: approve rows affected: %w", err)
		} else if affected != 1 {
			return ErrSubmissionNotPending
		}

		insertRes, err := conn.ExecContext(
			ctx,
			`INSERT INTO entries (
				month, day, day_key, gallery_index, storage_key, sha256, phash,
				width, height, is_nsfw, source_post_id, source_permalink,
				source_author, source_url, title, media_type, anilist_id,
				anilist_url, description, score, genres_json, episodes,
				chapters, method, created_at
			) VALUES (?, ?, ?, 0, ?, ?, ?, ?, ?, ?, ?, '', ?, '', ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			sub.Month, sub.Day, sub.DayKey,
			finalStorageKey, sub.SHA256, sub.PHash,
			sub.Width, sub.Height, boolToInt(sub.IsNSFW),
			fmt.Sprintf("sub:%d", id), sub.SubmitterName,
			sub.Title, defaultMediaType(sub.MediaType),
			sub.AniListID, sub.AniListURL, sub.Description, sub.Score,
			marshalGenres(sub.Genres), sub.Episodes, sub.Chapters,
			models.MethodCommunity, nowText,
		)
		if err != nil {
			return fmt.Errorf("store: insert approved entry: %w", err)
		}

		entryID, err = insertRes.LastInsertId()
		if err != nil {
			return fmt.Errorf("store: approved entry last insert id: %w", err)
		}
		pendingKey = sub.PendingKey
		return nil
	})
	if err != nil {
		return 0, "", err
	}

	return entryID, pendingKey, nil
}

// DeleteOrphanedPending removes pending rows that never recorded a review
// card (empty review_message_id) and were created before cutoff, as left by
// a crash or shutdown mid-submit. created_at is compared in Go because
// RFC3339Nano text does not sort reliably. Returns the deleted rows'
// pending keys so the caller can remove their staged files.
func (db *DB) DeleteOrphanedPending(ctx context.Context, cutoff time.Time) ([]string, error) {
	var keys []string
	err := db.withImmediateTx(ctx, func(conn *sql.Conn) error {
		rows, err := conn.QueryContext(
			ctx,
			`SELECT id, pending_key, created_at FROM submissions WHERE status = ? AND review_message_id = ''`,
			models.SubmissionStatusPending,
		)
		if err != nil {
			return err
		}

		var ids []int64
		for rows.Next() {
			var id int64
			var key, created string
			if err := rows.Scan(&id, &key, &created); err != nil {
				_ = rows.Close()
				return err
			}
			if parseTime(created).Before(cutoff) {
				ids, keys = append(ids, id), append(keys, key)
			}
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return err
		}

		for _, id := range ids {
			if _, err := conn.ExecContext(ctx, `DELETE FROM submissions WHERE id = ?`, id); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("store: delete orphaned pending: %w", err)
	}

	return keys, nil
}
