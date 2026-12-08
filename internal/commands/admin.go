package commands

import (
	"context"
	"fmt"
	"time"

	"github.com/bwmarrin/discordgo"
)

// handleAuto processes /auto on and /auto off synchronously (no defer) because
// the SQLite update is fast. When disabling an already-inactive server, replies
// ephemerally instead of broadcasting a redundant public notice.
func (h *Handler) handleAuto(s *discordgo.Session, i *discordgo.InteractionCreate) {
	if !HasAutoPermission(i) {
		h.replyEphemeral(s, i, "You need the Manage Server permission in a server channel to configure `/auto`.")
		return
	}

	sub := subcommandName(i)
	ctx, cancel := context.WithTimeout(context.Background(), interactionTimeout)
	defer cancel()

	switch sub {
	case "on":
		if err := h.DB.SetAutoChannel(ctx, i.GuildID, i.ChannelID, h.PostHour); err != nil {
			h.logf("auto on failed: %v", err)
			h.replyEphemeral(s, i, "Failed to enable automatic daily posts. Please try again.")
			return
		}

		delaySec := 0
		if h.PostDelay >= 0 && h.PostDelay < time.Minute {
			delaySec = int(h.PostDelay / time.Second)
		}

		locName := "UTC"
		if h.Location != nil {
			locName = h.Location.String()
		}

		h.replyPublic(
			s,
			i,
			fmt.Sprintf(
				"Automatic daily AniDay posts enabled in <#%s> at %02d:00:%02d (%s).",
				i.ChannelID,
				h.PostHour,
				delaySec,
				locName,
			),
		)

	case "off":
		wasActive, err := h.DB.DisableAuto(ctx, i.GuildID)
		if err != nil {
			h.logf("auto off failed: %v", err)
			h.replyEphemeral(s, i, "Failed to disable automatic daily posts. Please try again.")
			return
		}

		if !wasActive {
			h.replyEphemeral(s, i, "Automatic daily AniDay posts are already disabled for this server.")
			return
		}

		h.replyPublic(s, i, "Automatic daily AniDay posts have been disabled for this server.")

	default:
		h.replyEphemeral(s, i, "Choose `/auto on` or `/auto off`.")
	}
}

// handleNSFW processes /nsfw on and /nsfw off for guild Administrators or the
// guild owner, querying lookupGuildOwnerID only when the Administrator bit is
// absent. Updating NSFW never activates /auto, and enabling it still requires
// an age-restricted channel when entries are queried.
func (h *Handler) handleNSFW(s *discordgo.Session, i *discordgo.InteractionCreate) {
	ownerID := ""
	if i.GuildID != "" && i.Member != nil && !HasNSFWPermission(i, "") {
		ownerID = lookupGuildOwnerID(s, i.GuildID)
	}

	if !HasNSFWPermission(i, ownerID) {
		h.replyEphemeral(s, i, "You need the Administrator permission in a server channel to configure `/nsfw`.")
		return
	}

	sub := subcommandName(i)
	ctx, cancel := context.WithTimeout(context.Background(), interactionTimeout)
	defer cancel()

	switch sub {
	case "on":
		if err := h.DB.SetNSFWEnabled(ctx, i.GuildID, true); err != nil {
			h.logf("nsfw on failed: %v", err)
			h.replyEphemeral(s, i, "Failed to update NSFW settings. Please try again.")
			return
		}

		h.replyPublic(
			s,
			i,
			"NSFW entries are now enabled for this server. "+
				"By default NSFW is off; even while enabled, NSFW entries only appear in age-restricted (NSFW-marked) channels.",
		)

	case "off":
		if err := h.DB.SetNSFWEnabled(ctx, i.GuildID, false); err != nil {
			h.logf("nsfw off failed: %v", err)
			h.replyEphemeral(s, i, "Failed to update NSFW settings. Please try again.")
			return
		}

		h.replyPublic(
			s,
			i,
			"NSFW entries are now disabled server-wide. Only SFW entries will be shown, even in age-restricted channels.",
		)

	default:
		h.replyEphemeral(s, i, "Choose `/nsfw on` or `/nsfw off`.")
	}
}

// HasAutoPermission reports whether the invoking guild member holds Manage
// Server or Administrator permissions. Always returns false in DMs or when
// Member is nil.
func HasAutoPermission(i *discordgo.InteractionCreate) bool {
	if i == nil || i.GuildID == "" || i.Member == nil {
		return false
	}

	const allowed = discordgo.PermissionManageServer | discordgo.PermissionAdministrator
	return (i.Member.Permissions & allowed) != 0
}

// HasNSFWPermission reports whether the invoking guild member holds
// Administrator or matches guildOwnerID. Pass an empty guildOwnerID for a fast
// bitmask-only check before looking up the guild owner.
func HasNSFWPermission(i *discordgo.InteractionCreate, guildOwnerID string) bool {
	if i == nil || i.GuildID == "" || i.Member == nil {
		return false
	}

	if (i.Member.Permissions & discordgo.PermissionAdministrator) != 0 {
		return true
	}

	if guildOwnerID != "" && i.Member.User != nil && i.Member.User.ID == guildOwnerID {
		return true
	}

	return false
}

// lookupGuildOwnerID resolves a guild's owner ID from the discordgo state
// cache first and falls back to the REST API on a cache miss. Returns an empty
// string on any error so callers fail closed on permission checks.
func lookupGuildOwnerID(s *discordgo.Session, guildID string) string {
	if s == nil || guildID == "" {
		return ""
	}

	if s.State != nil {
		if g, err := s.State.Guild(guildID); err == nil && g != nil {
			return g.OwnerID
		}
	}

	g, err := s.Guild(guildID)
	if err != nil || g == nil {
		return ""
	}

	return g.OwnerID
}

func subcommandName(i *discordgo.InteractionCreate) string {
	opts := i.ApplicationCommandData().Options
	if len(opts) == 0 {
		return ""
	}

	return opts[0].Name
}

func (h *Handler) replyPublic(s *discordgo.Session, i *discordgo.InteractionCreate, msg string) {
	h.reply(s, i, msg, 0)
}

func (h *Handler) replyEphemeral(s *discordgo.Session, i *discordgo.InteractionCreate, msg string) {
	h.reply(s, i, msg, discordgo.MessageFlagsEphemeral)
}
