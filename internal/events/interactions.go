package events

import (
	"strings"

	"github.com/bwmarrin/discordgo"
	"github.com/flantig/AniDay2/internal/commands"
)

// NewInteractionHandler returns a discordgo InteractionCreate callback that
// dispatches slash commands, aniday:* pagination buttons, sub:* moderation
// buttons, and submodal:* edit modals. Safely ignores nil or unknown events.
func NewInteractionHandler(h *commands.Handler) func(*discordgo.Session, *discordgo.InteractionCreate) {
	return func(s *discordgo.Session, i *discordgo.InteractionCreate) {
		if i == nil || i.Interaction == nil {
			return
		}

		switch i.Type {
		case discordgo.InteractionApplicationCommand:
			h.HandleCommand(s, i)
		case discordgo.InteractionMessageComponent:
			customID := i.MessageComponentData().CustomID
			switch {
			case strings.HasPrefix(customID, "aniday:"):
				h.HandleButton(s, i)
			case strings.HasPrefix(customID, "sub:"):
				h.HandleReviewButton(s, i)
			}
		case discordgo.InteractionModalSubmit:
			if strings.HasPrefix(i.ModalSubmitData().CustomID, "submodal:") {
				h.HandleModalSubmit(s, i)
			}
		}
	}
}
