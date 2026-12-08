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
	source, submit_day, created_at, updated_at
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
		&sub.Source,
		&sub.SubmitDay,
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

// submissionUniqueErr maps a SQLite UNIQUE failure on submissions to its
// sentinel: the per-user daily index to ErrDailyLimit and the pending
// (day_key, sha256) index to ErrDuplicatePending. It returns nil for any other
// error. The driver names the violated columns only in the message text, so
// matching on it is the only way to tell the two indexes apart.
func submissionUniqueErr(err error) error {
	if err == nil || !strings.Contains(err.Error(), "UNIQUE constraint failed") {
		return nil
	}

	msg := err.Error()
	switch {
	case strings.Contains(msg, "submissions.submit_day"), strings.Contains(msg, "idx_submissions_user_day"):
		return ErrDailyLimit
	case strings.Contains(msg, "submissions.day_key"), strings.Contains(msg, "idx_submissions_pending_day_sha"):
		return ErrDuplicatePending
	default:
		return nil
	}
}

func defaultSource(source string) string {
	if trimmed := strings.TrimSpace(source); trimmed != "" {
		return trimmed
	}

	return models.SubmissionSourceDiscord
}

func defaultMediaType(mt string) string {
	trimmed := strings.TrimSpace(mt)
	if trimmed == "" {
		return models.MediaTypeUnknown
	}

	return trimmed
}
