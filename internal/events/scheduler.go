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
	schedulerTickCap     = 45 * time.Second
	schedulerWakeCushion = 25 * time.Millisecond
	schedulerMinDelay    = 10 * time.Millisecond
)

type MessageSender func(channelID string, data *discordgo.MessageSend) error

type Scheduler struct {
	DB           *store.DB
	Blobs        store.BlobStore
	FetchChannel commands.ChannelFetcher
	SendMessage  MessageSender
	Location     *time.Location
	PostDelay    time.Duration
	Now          func() time.Time
	Logger       *log.Logger
}

// NewScheduler constructs a Scheduler wired to a live discordgo session for
// channel NSFW lookups, timezone-aware daily scheduling, and message delivery.
// Tests may initialize Scheduler directly with stubbed dependencies and Now.
func NewScheduler(
	db *store.DB,
	blobs store.BlobStore,
	session *discordgo.Session,
	loc *time.Location,
	postDelay time.Duration,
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
		Location:  loc,
		PostDelay: postDelay,
		Now:       time.Now,
		Logger:    logger,
	}
}

// Start executes one immediate tick and then wakes via NextTickDelay (postDelay
// plus a 25ms cushion past each minute boundary) until ctx is canceled. Each
// tick runs under a 45-second timeout (schedulerTickCap) to avoid overlap.
func (s *Scheduler) Start(ctx context.Context) {
	s.runTick(ctx)

	timer := time.NewTimer(NextTickDelay(s.nowLocal(), s.PostDelay))
	defer timer.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			s.runTick(ctx)
			timer.Reset(NextTickDelay(s.nowLocal(), s.PostDelay))
		}
	}
}

// Tick lists all enabled subscriptions and posts today's first entry (in the
// configured timezone) for each guild whose effective target hour matches now,
// whose sub-minute delay has elapsed, and whose LastPostedDate is not today.
func (s *Scheduler) Tick(ctx context.Context) {
	now := s.nowLocal()
	todayDate := now.Format("2006-01-02")
	dayKey := now.Format("01-02")

	subs, err := s.DB.ListEnabledSubscriptions(ctx)
	if err != nil {
		s.logf("scheduler: list subscriptions failed: %v", err)
		return
	}

	elapsedInHour := time.Duration(now.Minute())*time.Minute +
		time.Duration(now.Second())*time.Second +
		time.Duration(now.Nanosecond())
	delay := clampSubMinuteDelay(s.PostDelay)

	for _, sub := range subs {
		if ctx.Err() != nil {
			return
		}

		targetHour := effectivePostHour(now, sub.PostHour)
		if now.Hour() != targetHour || elapsedInHour < delay || sub.LastPostedDate == todayDate {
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
// retry on the next tick within the same calendar day.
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

// NextTickDelay computes the wait duration until the next postDelay boundary
// plus a 25ms wake cushion. Anchors minuteStart via instant arithmetic (Add) so
// fall-back DST passes stay monotonic, and compares uncushioned targets before
// adding schedulerWakeCushion so wakeups inside [offset, offset+25ms) advance.
func NextTickDelay(now time.Time, postDelay time.Duration) time.Duration {
	offset := clampSubMinuteDelay(postDelay)
	minuteStart := now.Add(-time.Duration(now.Second())*time.Second - time.Duration(now.Nanosecond()))
	baseTarget := minuteStart.Add(offset)

	for !baseTarget.After(now) {
		baseTarget = baseTarget.Add(time.Minute)
	}

	delay := baseTarget.Add(schedulerWakeCushion).Sub(now)
	if delay < schedulerMinDelay {
		return schedulerMinDelay
	}

	return delay
}

func clampSubMinuteDelay(d time.Duration) time.Duration {
	if d < 0 || d >= time.Minute {
		return 0
	}

	return d
}

// effectivePostHour resolves configuredHour in now.Location, advancing to the
// post-transition hour when spring-forward DST skips that wall-clock hour.
func effectivePostHour(now time.Time, configuredHour int) int {
	probe := time.Date(now.Year(), now.Month(), now.Day(), configuredHour, 0, 0, 0, now.Location())
	if probe.Hour() != configuredHour {
		return probe.Add(time.Hour).Hour()
	}

	return configuredHour
}

func (s *Scheduler) nowLocal() time.Time {
	now := time.Now()
	if s.Now != nil {
		now = s.Now()
	}
	if s.Location != nil {
		return now.In(s.Location)
	}

	return now.UTC()
}

func (s *Scheduler) logf(format string, args ...any) {
	if s.Logger != nil {
		s.Logger.Printf(format, args...)
		return
	}

	log.Printf(format, args...)
}
