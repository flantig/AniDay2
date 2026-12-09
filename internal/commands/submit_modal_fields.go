package commands

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/flantig/AniDay2/internal/models"
)

// parseModalID parses a modal custom_id formatted as submodal:<details|synopsis>:<id>.
// Rejects unknown prefixes, unsupported kinds, and non-positive submission IDs.
func parseModalID(customID string) (string, int64, bool) {
	parts := strings.Split(customID, ":")
	if len(parts) != 3 || parts[0] != modalPrefix {
		return "", 0, false
	}
	if parts[1] != modalKindDetails && parts[1] != modalKindSynopsis {
		return "", 0, false
	}

	id, err := strconv.ParseInt(parts[2], 10, 64)
	if err != nil || id <= 0 {
		return "", 0, false
	}

	return parts[1], id, true
}

// applySynopsisModal writes edited synopsis, score, genres, and length fields.
// Stores length in Chapters (zeroing Episodes) for MANGA, or Episodes otherwise.
func applySynopsisModal(sub *models.Submission, vals map[string]string) error {
	length, err := parseOptionalIntField(vals["length"], "Episodes or Chapters")
	if err != nil {
		return err
	}

	sub.Description = strings.TrimSpace(vals["synopsis"])
	sub.Score = strings.TrimSpace(vals["score"])
	sub.Genres = parseCommaList(vals["genres"])

	if sub.MediaType == models.MediaTypeManga {
		sub.Chapters = length
		sub.Episodes = 0
	} else {
		sub.Episodes = length
		sub.Chapters = 0
	}

	return nil
}

func parseOptionalIntField(raw, fieldName string) (int, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return 0, nil
	}

	n, err := strconv.Atoi(trimmed)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("%s must be a non-negative integer.", fieldName)
	}

	return n, nil
}

func parseYesNoField(raw string, fallback bool) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "":
		return fallback, nil
	case "yes", "y", "true", "1":
		return true, nil
	case "no", "n", "false", "0":
		return false, nil
	default:
		return false, fmt.Errorf("NSFW must be yes or no.")
	}
}

func parseCommaList(raw string) []string {
	var out []string
	for _, part := range strings.Split(raw, ",") {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			out = append(out, trimmed)
		}
	}

	return out
}

func formatOptionalPositive(n int) string {
	if n <= 0 {
		return ""
	}
	return strconv.Itoa(n)
}

// formatSubmissionLength returns the prefill string for Episodes/Chapters,
// preferring Chapters for MANGA entries when positive and Episodes otherwise.
func formatSubmissionLength(sub models.Submission) string {
	if sub.MediaType == models.MediaTypeManga && sub.Chapters > 0 {
		return strconv.Itoa(sub.Chapters)
	}
	if sub.Episodes > 0 {
		return strconv.Itoa(sub.Episodes)
	}
	if sub.Chapters > 0 {
		return strconv.Itoa(sub.Chapters)
	}
	return ""
}

func formatYesNo(v bool) string {
	if v {
		return "yes"
	}
	return "no"
}
