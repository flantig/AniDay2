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

func (db *DB) SetAutoChannel(ctx context.Context, guildID, channelID string, postHourUTC int) error {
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
		postHourUTC,
		now,
	)
	if err != nil {
		return fmt.Errorf("store: set auto channel: %w", err)
	}

	return nil
}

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

func (db *DB) MarkPostedDate(ctx context.Context, guildID, utcDate string) error {
	now := formatTime(time.Now().UTC())

	_, err := db.sql.ExecContext(
		ctx,
		`UPDATE guild_subscriptions
		SET last_posted_date = ?, updated_at = ?
		WHERE guild_id = ?`,
		utcDate,
		now,
		guildID,
	)
	if err != nil {
		return fmt.Errorf("store: mark posted date: %w", err)
	}

	return nil
}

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
		&sub.PostHourUTC,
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
