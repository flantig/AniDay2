package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/flantig/AniDay2/internal/models"
)

var (
	ErrPendingQueueFull     = errors.New("store: pending submission queue is full")
	ErrUserPendingLimit     = errors.New("store: user pending submission limit reached")
	ErrDuplicatePending     = errors.New("store: duplicate pending submission for day")
	ErrSubmissionNotPending = errors.New("store: submission is not pending")
	ErrDailyLimit           = errors.New("store: submitter already submitted on this day")
)

// CreateSubmission inserts a pending submission inside one BEGIN IMMEDIATE
// transaction after checking, in order, the one-per-day limit (any status, so
// a rejected row keeps its slot; skipped when SubmitDay is empty), the global
// cap and the per-user pending cap. Unique index collisions map to
// ErrDailyLimit or ErrDuplicatePending; an empty Source is stored as discord.
func (db *DB) CreateSubmission(
	ctx context.Context,
	sub *models.Submission,
	maxGlobalPending int,
	maxUserPending int,
) (int64, error) {
	if sub == nil {
		return 0, errors.New("store: nil submission")
	}

	now := time.Now().UTC()
	nowText := formatTime(now)
	var insertedID int64

	err := db.withImmediateTx(ctx, func(conn *sql.Conn) error {
		if taken, err := hasSubmissionOnDay(ctx, conn, sub.SubmitterID, sub.SubmitDay); err != nil {
			return err
		} else if taken {
			return ErrDailyLimit
		}
		if err := checkPendingLimits(ctx, conn, sub.SubmitterID, maxGlobalPending, maxUserPending); err != nil {
			return err
		}

		res, err := conn.ExecContext(
			ctx,
			`INSERT INTO submissions (
				status, month, day, day_key, pending_key, sha256, phash,
				width, height, is_nsfw, submitter_id, submitter_name, source_guild_id,
				title, media_type, anilist_id, anilist_url, description, score,
				genres_json, episodes, chapters, review_channel_id, review_message_id,
				source, submit_day, created_at, updated_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			models.SubmissionStatusPending,
			sub.Month, sub.Day, sub.DayKey, sub.PendingKey, sub.SHA256, sub.PHash,
			sub.Width, sub.Height, boolToInt(sub.IsNSFW),
			sub.SubmitterID, sub.SubmitterName, sub.SourceGuildID,
			sub.Title, defaultMediaType(sub.MediaType),
			sub.AniListID, sub.AniListURL, sub.Description, sub.Score,
			marshalGenres(sub.Genres), sub.Episodes, sub.Chapters,
			sub.ReviewChannelID, sub.ReviewMessageID,
			defaultSource(sub.Source), sub.SubmitDay,
			nowText, nowText,
		)
		if err != nil {
			if mapped := submissionUniqueErr(err); mapped != nil {
				return mapped
			}
			return fmt.Errorf("store: insert submission: %w", err)
		}

		id, err := res.LastInsertId()
		if err != nil {
			return fmt.Errorf("store: submission last insert id: %w", err)
		}
		insertedID = id
		return nil
	})
	if err != nil {
		return 0, err
	}

	sub.ID = insertedID
	sub.Status = models.SubmissionStatusPending
	sub.Source = defaultSource(sub.Source)
	sub.CreatedAt = now
	sub.UpdatedAt = now

	return insertedID, nil
}

// SetSubmissionReviewMessage records the Discord review channel and message IDs
// for a submission after its review card is posted.
func (db *DB) SetSubmissionReviewMessage(ctx context.Context, id int64, channelID, messageID string) error {
	nowText := formatTime(time.Now().UTC())
	_, err := db.sql.ExecContext(
		ctx,
		`UPDATE submissions
		SET review_channel_id = ?, review_message_id = ?, updated_at = ?
		WHERE id = ?`,
		channelID,
		messageID,
		nowText,
		id,
	)
	if err != nil {
		return fmt.Errorf("store: set submission review message: %w", err)
	}

	return nil
}

// GetSubmission fetches a submission by ID, returning (nil, nil) if absent.
func (db *DB) GetSubmission(ctx context.Context, id int64) (*models.Submission, error) {
	row := db.sql.QueryRowContext(
		ctx,
		`SELECT `+submissionSelectCols+` FROM submissions WHERE id = ?`,
		id,
	)

	sub, err := scanSubmission(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("store: get submission: %w", err)
	}

	return &sub, nil
}

// ListPendingByDayKey returns all pending submissions for dayKey ordered by id ASC.
func (db *DB) ListPendingByDayKey(ctx context.Context, dayKey string) ([]models.Submission, error) {
	rows, err := db.sql.QueryContext(
		ctx,
		`SELECT `+submissionSelectCols+`
		FROM submissions
		WHERE status = ? AND day_key = ?
		ORDER BY id ASC`,
		models.SubmissionStatusPending,
		dayKey,
	)
	if err != nil {
		return nil, fmt.Errorf("store: list pending submissions: %w", err)
	}
	defer rows.Close()

	var subs []models.Submission
	for rows.Next() {
		sub, err := scanSubmission(rows)
		if err != nil {
			return nil, fmt.Errorf("store: scan submission: %w", err)
		}
		subs = append(subs, sub)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: iterate pending submissions: %w", err)
	}

	return subs, nil
}

func checkPendingLimits(
	ctx context.Context,
	conn *sql.Conn,
	submitterID string,
	maxGlobal int,
	maxUser int,
) error {
	if maxGlobal > 0 {
		var count int
		err := conn.QueryRowContext(
			ctx,
			`SELECT COUNT(*) FROM submissions WHERE status = ?`,
			models.SubmissionStatusPending,
		).Scan(&count)
		if err != nil {
			return fmt.Errorf("store: count global pending submissions: %w", err)
		}
		if count >= maxGlobal {
			return ErrPendingQueueFull
		}
	}

	if maxUser > 0 {
		var count int
		err := conn.QueryRowContext(
			ctx,
			`SELECT COUNT(*) FROM submissions WHERE status = ? AND submitter_id = ?`,
			models.SubmissionStatusPending,
			submitterID,
		).Scan(&count)
		if err != nil {
			return fmt.Errorf("store: count user pending submissions: %w", err)
		}
		if count >= maxUser {
			return ErrUserPendingLimit
		}
	}

	return nil
}

// HasSubmissionOnDay reports whether submitterID already has a submission of
// any status for day (YYYY-MM-DD). It is the cheap pre-check before image
// work; CreateSubmission repeats it inside its transaction, which is the
// authoritative check. An empty day always reports false.
func (db *DB) HasSubmissionOnDay(ctx context.Context, submitterID, day string) (bool, error) {
	return hasSubmissionOnDay(ctx, db.sql, submitterID, day)
}

type rowQuerier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// dailySlotQuery repeats the partial index predicate (submit_day != ”) so
// SQLite can use idx_submissions_user_day instead of scanning the table.
const dailySlotQuery = `SELECT EXISTS(SELECT 1 FROM submissions
	WHERE submitter_id = ? AND submit_day = ? AND submit_day != '')`

// hasSubmissionOnDay runs the daily-limit lookup on q, which is the pool for
// HasSubmissionOnDay and the pinned transaction conn for CreateSubmission, so
// both paths share one query and one definition of "used the day's slot".
func hasSubmissionOnDay(ctx context.Context, q rowQuerier, submitterID, day string) (bool, error) {
	if day == "" {
		return false, nil
	}

	var exists bool
	err := q.QueryRowContext(ctx, dailySlotQuery, submitterID, day).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("store: check daily submission: %w", err)
	}

	return exists, nil
}
