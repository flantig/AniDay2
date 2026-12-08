package events

import (
	"github.com/bwmarrin/discordgo"
	"github.com/flantig/AniDay2/internal/commands"
)

func NewInteractionHandler(h *commands.Handler) func(*discordgo.Session, *discordgo.InteractionCreate) {
	return func(s *discordgo.Session, i *discordgo.InteractionCreate) {
		if i == nil || i.Interaction == nil {
			return
		}

		switch i.Type {
		case discordgo.InteractionApplicationCommand:
			h.HandleCommand(s, i)
		case discordgo.InteractionMessageComponent:
			h.HandleButton(s, i)
		}
	}
}
