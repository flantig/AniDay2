package store

import (
	"strings"

	"github.com/flantig/AniDay2/internal/models"
)

const submissionSelectCols = `
	id, status, month, day, day_key, pending_key, sha256, phash,
	width, height, is_nsfw, submitter_id, submitter_name, source_guild_id,
	title, media_type, anilist_id, anilist_url, description, score,
	genres_json, episodes, chapters, review_channel_id, review_message_id,
	created_at, updated_at
`

// scanSubmission scans a row matching submissionSelectCols into a
// models.Submission, converting SQLite integer booleans, JSON genres, and
// RFC3339Nano timestamps. Column order must stay aligned with submissionSelectCols.
func scanSubmission(s rowScanner) (models.Submission, error) {
	var (
		sub        models.Submission
		isNSFW     int
		genresJSON string
		createdAt  string
		updatedAt  string
	)

	err := s.Scan(
		&sub.ID,
		&sub.Status,
		&sub.Month,
		&sub.Day,
		&sub.DayKey,
		&sub.PendingKey,
		&sub.SHA256,
		&sub.PHash,
		&sub.Width,
		&sub.Height,
		&isNSFW,
		&sub.SubmitterID,
		&sub.SubmitterName,
		&sub.SourceGuildID,
		&sub.Title,
		&sub.MediaType,
		&sub.AniListID,
		&sub.AniListURL,
		&sub.Description,
		&sub.Score,
		&genresJSON,
		&sub.Episodes,
		&sub.Chapters,
		&sub.ReviewChannelID,
		&sub.ReviewMessageID,
		&createdAt,
		&updatedAt,
	)
	if err != nil {
		return models.Submission{}, err
	}

	sub.IsNSFW = isNSFW != 0
	sub.Genres = unmarshalGenres(genresJSON)
	sub.CreatedAt = parseTime(createdAt)
	sub.UpdatedAt = parseTime(updatedAt)

	return sub, nil
}

func isDuplicatePendingErr(err error) bool {
	if err == nil {
		return false
	}

	msg := err.Error()
	return strings.Contains(msg, "UNIQUE constraint failed") &&
		(strings.Contains(msg, "submissions.day_key") || strings.Contains(msg, "idx_submissions_pending_day_sha"))
}

func defaultMediaType(mt string) string {
	trimmed := strings.TrimSpace(mt)
	if trimmed == "" {
		return models.MediaTypeUnknown
	}

	return trimmed
}
