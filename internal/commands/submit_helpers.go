package commands

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/bwmarrin/discordgo"
	"github.com/flantig/AniDay2/internal/helpers"
	"github.com/flantig/AniDay2/internal/media"
	"github.com/flantig/AniDay2/internal/models"
)

const maxPHashHamming = 8

// matchesMediaHash reports whether two media items match on exact SHA-256
// (case-insensitive) or perceptual dHash Hamming distance <= 8. Malformed or
// legacy non-16-char pHashes are safely skipped rather than failing dedupe.
func matchesMediaHash(shaA, phashA, shaB, phashB string) bool {
	if shaA != "" && shaB != "" && strings.EqualFold(shaA, shaB) {
		return true
	}

	if phashA != "" && phashB != "" {
		if dist, err := media.HammingHex(phashA, phashB); err == nil && dist <= maxPHashHamming {
			return true
		}
	}

	return false
}

func hasDuplicateInEntries(sha, phash string, entries []models.Entry) bool {
	for _, entry := range entries {
		if matchesMediaHash(sha, phash, entry.SHA256, entry.PHash) {
			return true
		}
	}

	return false
}

// hasDuplicateInPending checks pending rows for a matching SHA-256 or pHash.
// Pass excludeID > 0 to skip the current submission during date-change edits.
func hasDuplicateInPending(sha, phash string, pending []models.Submission, excludeID int64) bool {
	for _, sub := range pending {
		if excludeID > 0 && sub.ID == excludeID {
			continue
		}
		if matchesMediaHash(sha, phash, sub.SHA256, sub.PHash) {
			return true
		}
	}

	return false
}

// lookupAniListByTitle resolves title via h.AniList. When mediaType is empty or
// UNKNOWN, queries ANIME first and falls back to MANGA only on a clean miss.
func (h *Handler) lookupAniListByTitle(
	ctx context.Context,
	title string,
	mediaType string,
) (*models.AniListMedia, error) {
	trimmed := strings.TrimSpace(title)
	if h.AniList == nil || trimmed == "" {
		return nil, nil
	}

	norm, _ := normalizeSubmitMediaType(mediaType)
	if norm == models.MediaTypeAnime || norm == models.MediaTypeManga {
		return h.AniList.LookupByTitle(ctx, trimmed, norm)
	}

	found, err := h.AniList.LookupByTitle(ctx, trimmed, models.MediaTypeAnime)
	if err != nil || found != nil {
		return found, err
	}

	return h.AniList.LookupByTitle(ctx, trimmed, models.MediaTypeManga)
}

// applyAniListMetadata copies AniList match metadata onto sub and combines
// userNSFW with m.IsAdult so adult titles cannot lose their NSFW flag on fetch.
func applyAniListMetadata(sub *models.Submission, m *models.AniListMedia, userNSFW bool) {
	if m == nil {
		return
	}

	if title := strings.TrimSpace(m.Title); title != "" {
		sub.Title = title
	}
	if mt := strings.TrimSpace(m.MediaType); mt != "" {
		sub.MediaType = mt
	}
	sub.AniListID = m.ID
	sub.AniListURL = strings.TrimSpace(m.SiteURL)
	sub.Description = strings.TrimSpace(m.Description)
	if m.AverageScore > 0 {
		sub.Score = fmt.Sprintf("%d%%", m.AverageScore)
	} else {
		sub.Score = ""
	}
	sub.Genres = append([]string(nil), m.Genres...)
	sub.Episodes = m.Episodes
	sub.Chapters = m.Chapters
	sub.IsNSFW = userNSFW || m.IsAdult
}

// isAuthorizedReviewer verifies that the interaction originated in the configured
// ReviewChannelID and that the actor is OwnerUserID, a guild Administrator, or
// the guild owner. Fails closed when ReviewChannelID is empty or user is missing.
func (h *Handler) isAuthorizedReviewer(s *discordgo.Session, i *discordgo.InteractionCreate) bool {
	reviewCh := strings.TrimSpace(h.ReviewChannelID)
	if reviewCh == "" || i == nil || i.Interaction == nil || i.ChannelID != reviewCh {
		return false
	}

	actorID, _ := interactionUser(i)
	if owner := strings.TrimSpace(h.OwnerUserID); owner != "" && actorID != "" && actorID == owner {
		return true
	}

	if HasNSFWPermission(i, "") {
		return true
	}

	if i.GuildID != "" && i.Member != nil {
		guildOwner := lookupGuildOwnerID(s, i.GuildID)
		return HasNSFWPermission(i, guildOwner)
	}

	return false
}

// updateReviewCard edits the review channel message in place while keeping
// Attachments and Files nil so Discord preserves the original staged image.
func (h *Handler) updateReviewCard(
	s *discordgo.Session,
	i *discordgo.InteractionCreate,
	sub models.Submission,
	note string,
	disabled bool,
) {
	chID := strings.TrimSpace(sub.ReviewChannelID)
	if chID == "" && i != nil {
		chID = i.ChannelID
	}

	msgID := strings.TrimSpace(sub.ReviewMessageID)
	if msgID == "" && i != nil && i.Message != nil {
		msgID = i.Message.ID
	}

	if chID == "" || msgID == "" {
		return
	}

	embeds := []*discordgo.MessageEmbed{helpers.BuildReviewEmbed(sub, note)}
	components := []discordgo.MessageComponent{helpers.BuildReviewRow(sub.ID, disabled)}

	edit := &discordgo.MessageEdit{
		Channel:    chID,
		ID:         msgID,
		Embeds:     &embeds,
		Components: &components,
	}

	if _, err := s.ChannelMessageEditComplex(edit); err != nil {
		h.logf("update review card sub=%d failed: %v", sub.ID, err)
	}
}

func parseDayKeyParts(dayKey string) (int, int, error) {
	if !helpers.IsValidDayKey(dayKey) {
		return 0, 0, fmt.Errorf("invalid day key %q", dayKey)
	}

	month, err := strconv.Atoi(dayKey[0:2])
	if err != nil {
		return 0, 0, fmt.Errorf("parse month %q: %w", dayKey, err)
	}

	day, err := strconv.Atoi(dayKey[3:5])
	if err != nil {
		return 0, 0, fmt.Errorf("parse day %q: %w", dayKey, err)
	}

	return month, day, nil
}

// normalizeSubmitMediaType normalizes media_type strings to ANIME, MANGA, or
// UNKNOWN (for blank inputs) and returns ok=false on unrecognized values.
func normalizeSubmitMediaType(raw string) (string, bool) {
	switch strings.ToUpper(strings.TrimSpace(raw)) {
	case "":
		return models.MediaTypeUnknown, true
	case models.MediaTypeAnime:
		return models.MediaTypeAnime, true
	case models.MediaTypeManga:
		return models.MediaTypeManga, true
	case models.MediaTypeUnknown:
		return models.MediaTypeUnknown, true
	default:
		return "", false
	}
}

func interactionActorLabel(i *discordgo.InteractionCreate) string {
	id, name := interactionUser(i)
	if name != "" {
		return name
	}
	if id != "" {
		return id
	}

	return "moderator"
}
