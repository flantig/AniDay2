package commands

import "github.com/bwmarrin/discordgo"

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
			Description: "Show AniDay entries from yesterday (UTC)",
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
	}
}
