package events

import (
	"context"
	"log"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/flantig/AniDay2/internal/commands"
	"github.com/flantig/AniDay2/internal/helpers"
	"github.com/flantig/AniDay2/internal/models"
	"github.com/flantig/AniDay2/internal/store"
)

const (
	schedulerInterval = time.Minute
	schedulerTickCap  = 45 * time.Second
)

type MessageSender func(channelID string, data *discordgo.MessageSend) error

type Scheduler struct {
	DB           *store.DB
	Blobs        store.BlobStore
	FetchChannel commands.ChannelFetcher
	SendMessage  MessageSender
	Now          func() time.Time
	Logger       *log.Logger
}

// NewScheduler constructs a Scheduler wired to a live discordgo session for
// channel NSFW lookups and message delivery. Uses time.Now by default; tests
// may initialize Scheduler directly with stubbed FetchChannel, SendMessage, and Now.
func NewScheduler(
	db *store.DB,
	blobs store.BlobStore,
	session *discordgo.Session,
	logger *log.Logger,
) *Scheduler {
	return &Scheduler{
		DB:           db,
		Blobs:        blobs,
		FetchChannel: commands.SessionChannelFetcher(session),
		SendMessage: func(channelID string, data *discordgo.MessageSend) error {
			_, err := session.ChannelMessageSendComplex(channelID, data)
			return err
		},
		Now:    time.Now,
		Logger: logger,
	}
}

// Start executes one immediate tick and then runs every minute until ctx is
// canceled. Each tick runs under a 45-second timeout (schedulerTickCap) so slow
// Discord or SQLite operations cannot overlap the next scheduled tick.
func (s *Scheduler) Start(ctx context.Context) {
	s.runTick(ctx)

	ticker := time.NewTicker(schedulerInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.runTick(ctx)
		}
	}
}

// Tick lists all enabled subscriptions and posts today's first UTC entry for
// each guild whose PostHourUTC matches the current UTC hour and whose
// LastPostedDate is not already today. Stops iterating early if ctx is canceled.
func (s *Scheduler) Tick(ctx context.Context) {
	nowUTC := s.nowUTC()
	todayDate := nowUTC.Format("2006-01-02")
	dayKey := nowUTC.Format("01-02")

	subs, err := s.DB.ListEnabledSubscriptions(ctx)
	if err != nil {
		s.logf("scheduler: list subscriptions failed: %v", err)
		return
	}

	for _, sub := range subs {
		if ctx.Err() != nil {
			return
		}
		if nowUTC.Hour() != sub.PostHourUTC || sub.LastPostedDate == todayDate {
			continue
		}

		s.postForGuild(ctx, sub, dayKey, todayDate)
	}
}

func (s *Scheduler) runTick(parent context.Context) {
	ctx, cancel := context.WithTimeout(parent, schedulerTickCap)
	defer cancel()

	s.Tick(ctx)
}

// postForGuild evaluates the live dual NSFW gate (subscription flag plus
// channel or thread-parent NSFW check), renders page 1 collapsed, and posts it.
// MarkPostedDate is called only after a successful send so transient failures
// retry on the next minute's tick within the same UTC hour.
func (s *Scheduler) postForGuild(
	ctx context.Context,
	sub models.Subscription,
	dayKey string,
	todayDate string,
) {
	allowNSFW := sub.NSFWEnabled && commands.IsChannelNSFW(s.FetchChannel, sub.ChannelID)

	entries, err := s.DB.ListByDayKey(ctx, dayKey, allowNSFW)
	if err != nil {
		s.logf("scheduler: list entries guild=%s day=%s err=%v", sub.GuildID, dayKey, err)
		return
	}

	if len(entries) == 0 {
		s.logf("scheduler: no entries guild=%s day=%s nsfw=%t", sub.GuildID, dayKey, allowNSFW)
		return
	}

	payload, err := helpers.BuildEntryPayload(ctx, s.Blobs, entries[0], 0, len(entries), false)
	if err != nil {
		s.logf("scheduler: build payload guild=%s err=%v", sub.GuildID, err)
		return
	}

	msg := &discordgo.MessageSend{
		Embeds:     []*discordgo.MessageEmbed{payload.Embed},
		Components: payload.Components,
	}
	if payload.File != nil {
		msg.Files = []*discordgo.File{payload.File}
	}

	if err := s.SendMessage(sub.ChannelID, msg); err != nil {
		s.logf("scheduler: send failed guild=%s channel=%s err=%v", sub.GuildID, sub.ChannelID, err)
		return
	}

	if err := s.DB.MarkPostedDate(ctx, sub.GuildID, todayDate); err != nil {
		s.logf("scheduler: mark posted failed guild=%s date=%s err=%v", sub.GuildID, todayDate, err)
	}
}

func (s *Scheduler) nowUTC() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}

	return time.Now().UTC()
}

func (s *Scheduler) logf(format string, args ...any) {
	if s.Logger != nil {
		s.Logger.Printf(format, args...)
		return
	}

	log.Printf(format, args...)
}
