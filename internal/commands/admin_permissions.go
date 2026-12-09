package commands

import "github.com/bwmarrin/discordgo"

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
