package commands

import (
	"context"
	"log"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/flantig/AniDay2/internal/models"
	"github.com/flantig/AniDay2/internal/store"
)

const interactionTimeout = 10 * time.Second

// AniListClient defines the AniList lookup methods used by /submit and review modals.
type AniListClient interface {
	LookupByID(ctx context.Context, id int) (*models.AniListMedia, error)
	LookupByTitle(ctx context.Context, title, mediaType string) (*models.AniListMedia, error)
}

// ReviewPoster posts a review card to a channel. It is a closure rather than
// a session method value because ChannelMessageSendComplex is variadic.
type ReviewPoster func(channelID string, msg *discordgo.MessageSend) (*discordgo.Message, error)

type Handler struct {
	DB              *store.DB
	Blobs           store.BlobStore
	AniList         AniListClient
	ReviewPoster    ReviewPoster
	ReviewDeleter   func(channelID, messageID string) error // removes an orphaned card; nil skips
	ReviewChannelID string
	OwnerUserID     string
	Location        *time.Location
	PostHour        int
	PostDelay       time.Duration
	Now             func() time.Time
	Logger          *log.Logger

	attempts failedAttempts // zero value ready; shared by Discord and web
}

// HandleCommand routes an ApplicationCommand interaction to its handler by
// command name. The /yesterday command reuses handleDaily with the "yesterday"
// date keyword.
func (h *Handler) HandleCommand(s *discordgo.Session, i *discordgo.InteractionCreate) {
	switch i.ApplicationCommandData().Name {
	case "daily":
		h.handleDaily(s, i, optionString(i, "date"))
	case "yesterday":
		h.handleDaily(s, i, "yesterday")
	case "random":
		h.handleRandom(s, i)
	case "auto":
		h.handleAuto(s, i)
	case "nsfw":
		h.handleNSFW(s, i)
	case "submit":
		h.handleSubmit(s, i)
	}
}

func clampIndex(idx, total int) int {
	if idx < 0 {
		return 0
	}
	if idx >= total {
		return total - 1
	}

	return idx
}
