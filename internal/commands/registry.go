package commands

import (
	"github.com/bwmarrin/discordgo"
	"github.com/flantig/AniDay2/internal/models"
)

// Commands returns the slash-command definitions registered via bulk overwrite
// on startup. Admin commands set DefaultMemberPermissions and disable DMs in
// Discord's UI, but handlers still enforce permissions server-side because
// guild admins can override command permissions per server.
func Commands() []*discordgo.ApplicationCommand {
	manageServer := int64(discordgo.PermissionManageServer)
	administrator := int64(discordgo.PermissionAdministrator)
	dmDisabled := false

	return []*discordgo.ApplicationCommand{
		{
			Name:        "daily",
			Description: "Show AniDay anime or manga entries for today or a specific date",
			Options: []*discordgo.ApplicationCommandOption{
				{
					Type:        discordgo.ApplicationCommandOptionString,
					Name:        "date",
					Description: "Optional date (MM-DD, Dec 08, or yesterday)",
					Required:    false,
				},
			},
		},
		{
			Name:        "yesterday",
			Description: "Show AniDay entries from yesterday",
		},
		{
			Name:        "random",
			Description: "Show a random AniDay entry from the archive",
		},
		{
			Name:                     "auto",
			Description:              "Configure automatic daily AniDay posts in this channel",
			DefaultMemberPermissions: &manageServer,
			DMPermission:             &dmDisabled,
			Options: []*discordgo.ApplicationCommandOption{
				{
					Type:        discordgo.ApplicationCommandOptionSubCommand,
					Name:        "on",
					Description: "Enable daily AniDay posts in the current channel",
				},
				{
					Type:        discordgo.ApplicationCommandOptionSubCommand,
					Name:        "off",
					Description: "Disable automatic daily AniDay posts for this server",
				},
			},
		},
		{
			Name:                     "nsfw",
			Description:              "Configure whether NSFW entries may appear in age-restricted channels",
			DefaultMemberPermissions: &administrator,
			DMPermission:             &dmDisabled,
			Options: []*discordgo.ApplicationCommandOption{
				{
					Type:        discordgo.ApplicationCommandOptionSubCommand,
					Name:        "on",
					Description: "Allow NSFW entries in age-restricted channels",
				},
				{
					Type:        discordgo.ApplicationCommandOptionSubCommand,
					Name:        "off",
					Description: "Disable NSFW entries server-wide (SFW only)",
				},
			},
		},
		{
			Name:        "submit",
			Description: "Submit an anime or manga calendar image for moderator review",
			Options: []*discordgo.ApplicationCommandOption{
				{
					Type:        discordgo.ApplicationCommandOptionAttachment,
					Name:        "image",
					Description: "Image file to submit (PNG, JPEG, GIF, or WebP, max 25 MB)",
					Required:    true,
				},
				{
					Type:        discordgo.ApplicationCommandOptionString,
					Name:        "date",
					Description: "Calendar date (MM-DD, Dec 08, Feb 29, or yesterday)",
					Required:    true,
				},
				{
					Type:        discordgo.ApplicationCommandOptionString,
					Name:        "title",
					Description: "Optional anime or manga title for AniList lookup",
					Required:    false,
				},
				{
					Type:        discordgo.ApplicationCommandOptionString,
					Name:        "media_type",
					Description: "Optional media type (Anime, Manga, Game, or Other)",
					Required:    false,
					Choices: []*discordgo.ApplicationCommandOptionChoice{
						{
							Name:  "Anime",
							Value: models.MediaTypeAnime,
						},
						{
							Name:  "Manga",
							Value: models.MediaTypeManga,
						},
						{
							Name:  "Game",
							Value: models.MediaTypeGame,
						},
						{
							Name:  "Other",
							Value: models.MediaTypeOther,
						},
					},
				},
				{
					Type:        discordgo.ApplicationCommandOptionBoolean,
					Name:        "nsfw",
					Description: "Mark true if the image contains NSFW or age-restricted content",
					Required:    false,
				},
			},
		},
	}
}
