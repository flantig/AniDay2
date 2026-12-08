package events

import (
	"context"
	"log"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/flantig/AniDay2/internal/store"
)

const guildDeleteTimeout = 5 * time.Second

// NewGuildDeleteHandler returns a discordgo GuildDelete callback that deletes a
// guild's subscription row when the bot is removed from a server. Events with
// Unavailable=true are ignored so transient Discord outages never wipe settings.
func NewGuildDeleteHandler(db *store.DB, logger *log.Logger) func(*discordgo.Session, *discordgo.GuildDelete) {
	return func(_ *discordgo.Session, g *discordgo.GuildDelete) {
		if g == nil || g.Guild == nil || g.Unavailable || g.ID == "" {
			return
		}

		ctx, cancel := context.WithTimeout(context.Background(), guildDeleteTimeout)
		defer cancel()

		if err := db.DeleteGuild(ctx, g.ID); err != nil {
			if logger != nil {
				logger.Printf("guild delete cleanup failed guild=%s err=%v", g.ID, err)
				return
			}
			log.Printf("guild delete cleanup failed guild=%s err=%v", g.ID, err)
		}
	}
}
