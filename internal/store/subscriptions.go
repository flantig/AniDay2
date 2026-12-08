package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/flantig/AniDay2/internal/models"
)

const subscriptionSelectCols = `
	guild_id, channel_id, post_hour_utc, enabled, nsfw_enabled, last_posted_date, updated_at
`

// SetAutoChannel upserts guildID to enable automatic daily posts in channelID
// at postHour (stored in post_hour_utc for SQLite compatibility). On conflict,
// updates channel_id, post_hour_utc, enabled=1, and updated_at while preserving
// existing nsfw_enabled and last_posted_date.
func (db *DB) SetAutoChannel(ctx context.Context, guildID, channelID string, postHour int) error {
	now := formatTime(time.Now().UTC())

	_, err := db.sql.ExecContext(
		ctx,
		`INSERT INTO guild_subscriptions (
			guild_id, channel_id, post_hour_utc, enabled, nsfw_enabled, last_posted_date, updated_at
		) VALUES (?, ?, ?, 1, 0, '', ?)
		ON CONFLICT(guild_id) DO UPDATE SET
			channel_id = excluded.channel_id,
			post_hour_utc = excluded.post_hour_utc,
			enabled = 1,
			updated_at = excluded.updated_at`,
		guildID,
		channelID,
		postHour,
		now,
	)
	if err != nil {
		return fmt.Errorf("store: set auto channel: %w", err)
	}

	return nil
}

// DisableAuto sets enabled=0 for guildID while preserving nsfw_enabled and other
// columns. Returns (true, nil) only if an active subscription transitioned from
// enabled to disabled, letting callers distinguish idempotent /auto off calls.
func (db *DB) DisableAuto(ctx context.Context, guildID string) (bool, error) {
	now := formatTime(time.Now().UTC())

	res, err := db.sql.ExecContext(
		ctx,
		`UPDATE guild_subscriptions
		SET enabled = 0, updated_at = ?
		WHERE guild_id = ? AND enabled = 1`,
		now,
		guildID,
	)
	if err != nil {
		return false, fmt.Errorf("store: disable auto: %w", err)
	}

	affected, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("store: disable auto rows affected: %w", err)
	}

	return affected > 0, nil
}

// SetNSFWEnabled upserts a guild's nsfw_enabled flag. When inserting a new row,
// writes enabled=0 and an empty channel_id so enabling NSFW never activates
// /auto; on conflict, updates only nsfw_enabled and updated_at.
func (db *DB) SetNSFWEnabled(ctx context.Context, guildID string, enabled bool) error {
	now := formatTime(time.Now().UTC())

	_, err := db.sql.ExecContext(
		ctx,
		`INSERT INTO guild_subscriptions (
			guild_id, channel_id, post_hour_utc, enabled, nsfw_enabled, last_posted_date, updated_at
		) VALUES (?, '', 0, 0, ?, '', ?)
		ON CONFLICT(guild_id) DO UPDATE SET
			nsfw_enabled = excluded.nsfw_enabled,
			updated_at = excluded.updated_at`,
		guildID,
		boolToInt(enabled),
		now,
	)
	if err != nil {
		return fmt.Errorf("store: set nsfw enabled: %w", err)
	}

	return nil
}

// GetSubscription fetches the subscription row for guildID. Returns (nil, nil)
// rather than sql.ErrNoRows when the guild has no stored configuration.
func (db *DB) GetSubscription(ctx context.Context, guildID string) (*models.Subscription, error) {
	row := db.sql.QueryRowContext(
		ctx,
		`SELECT `+subscriptionSelectCols+`
		FROM guild_subscriptions
		WHERE guild_id = ?`,
		guildID,
	)

	sub, err := scanSubscription(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("store: get subscription: %w", err)
	}

	return &sub, nil
}

// ListEnabledSubscriptions returns all rows with enabled=1 and a non-empty
// channel_id ordered by guild_id ASC. Excludes guilds that only configured
// /nsfw without enabling /auto.
func (db *DB) ListEnabledSubscriptions(ctx context.Context) ([]models.Subscription, error) {
	rows, err := db.sql.QueryContext(
		ctx,
		`SELECT `+subscriptionSelectCols+`
		FROM guild_subscriptions
		WHERE enabled = 1 AND channel_id != ''
		ORDER BY guild_id ASC`,
	)
	if err != nil {
		return nil, fmt.Errorf("store: list enabled subscriptions: %w", err)
	}
	defer rows.Close()

	var subs []models.Subscription
	for rows.Next() {
		sub, err := scanSubscription(rows)
		if err != nil {
			return nil, fmt.Errorf("store: scan subscription: %w", err)
		}

		subs = append(subs, sub)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: iterate subscriptions: %w", err)
	}

	return subs, nil
}

// MarkPostedDate stores postedDate (YYYY-MM-DD in the bot's configured
// timezone) in last_posted_date for guildID so the scheduler skips duplicate
// posts for the remainder of that calendar day.
func (db *DB) MarkPostedDate(ctx context.Context, guildID, postedDate string) error {
	now := formatTime(time.Now().UTC())

	_, err := db.sql.ExecContext(
		ctx,
		`UPDATE guild_subscriptions
		SET last_posted_date = ?, updated_at = ?
		WHERE guild_id = ?`,
		postedDate,
		now,
		guildID,
	)
	if err != nil {
		return fmt.Errorf("store: mark posted date: %w", err)
	}

	return nil
}

// DeleteGuild permanently deletes a guild's subscription row (both auto-post
// and NSFW settings). Call only on permanent bot removal, never on transient
// Discord Unavailable outages.
func (db *DB) DeleteGuild(ctx context.Context, guildID string) error {
	_, err := db.sql.ExecContext(
		ctx,
		`DELETE FROM guild_subscriptions WHERE guild_id = ?`,
		guildID,
	)
	if err != nil {
		return fmt.Errorf("store: delete guild: %w", err)
	}

	return nil
}

// scanSubscription scans a row matching subscriptionSelectCols into a
// models.Subscription, converting integer booleans and RFC3339Nano timestamps.
// Column order must stay synchronized with subscriptionSelectCols.
func scanSubscription(s rowScanner) (models.Subscription, error) {
	var (
		sub       models.Subscription
		enabled   int
		nsfw      int
		updatedAt string
	)

	err := s.Scan(
		&sub.GuildID,
		&sub.ChannelID,
		&sub.PostHour,
		&enabled,
		&nsfw,
		&sub.LastPostedDate,
		&updatedAt,
	)
	if err != nil {
		return models.Subscription{}, err
	}

	sub.Enabled = enabled != 0
	sub.NSFWEnabled = nsfw != 0
	sub.UpdatedAt = parseTime(updatedAt)

	return sub, nil
}
