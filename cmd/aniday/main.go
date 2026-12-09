package main

import (
	"context"
	"log"
	"net"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/flantig/AniDay2/internal/anilist"
	"github.com/flantig/AniDay2/internal/commands"
	"github.com/flantig/AniDay2/internal/events"
	"github.com/flantig/AniDay2/internal/intapi"
	"github.com/flantig/AniDay2/internal/store"
)

func main() {
	logger := log.New(os.Stdout, "aniday: ", log.LstdFlags|log.LUTC)

	cfg, err := loadConfig()
	if err != nil {
		logger.Fatalf("config error: %v", err)
	}

	db, err := store.Open(cfg.dbPath)
	if err != nil {
		logger.Fatalf("open store: %v", err)
	}
	defer db.Close()

	r2Guard := store.NewR2Guard(db, store.R2Limits{
		MaxStorageBytes: cfg.r2MaxStorageBytes,
		MaxClassAOps:    cfg.r2MaxClassAOps,
		MaxClassBOps:    cfg.r2MaxClassBOps,
	})
	if cfg.r2InitialStorageBytes > 0 {
		seedCtx, cancelSeed := context.WithTimeout(context.Background(), 5*time.Second)
		if err := r2Guard.SeedInitialStorage(seedCtx, cfg.r2InitialStorageBytes); err != nil {
			cancelSeed()
			logger.Fatalf("seed r2 storage: %v", err)
		}
		cancelSeed()
	}

	blobs := store.NewLocalStore(cfg.dataDir, cfg.r2PublicBaseURL)
	blobs.SetR2Guard(r2Guard, logger)

	r2Poller := store.NewR2Poller(r2Guard, store.R2PollerConfig{
		AccountID:  cfg.cfAccountID,
		APIToken:   cfg.cfAPIToken,
		BucketName: cfg.r2BucketName,
		Logger:     logger,
	})

	anilistClient := anilist.NewClient(db, anilist.Config{})

	session, err := discordgo.New("Bot " + cfg.token)
	if err != nil {
		logger.Fatalf("create discord session: %v", err)
	}
	session.Identify.Intents = discordgo.IntentsGuilds

	cmdHandler := &commands.Handler{
		DB:              db,
		Blobs:           blobs,
		AniList:         anilistClient,
		ReviewPoster:    commands.SessionReviewPoster(session),
		ReviewDeleter:   commands.SessionReviewDeleter(session),
		ReviewChannelID: cfg.reviewChannelID,
		OwnerUserID:     cfg.ownerUserID,
		Location:        cfg.location,
		PostHour:        cfg.postHour,
		PostDelay:       cfg.postDelay,
		Now:             time.Now,
		Logger:          logger,
	}

	if _, err := cmdHandler.SweepOrphanedSubmissions(context.Background()); err != nil {
		logger.Printf("orphan sweep failed: %v", err)
	}

	session.AddHandler(events.NewInteractionHandler(cmdHandler))
	session.AddHandler(events.NewGuildDeleteHandler(db, logger))

	if err := session.Open(); err != nil {
		logger.Fatalf("open discord gateway: %v", err)
	}
	defer session.Close()

	appID := session.State.User.ID
	if _, err := session.ApplicationCommandBulkOverwrite(appID, cfg.guildID, commands.Commands()); err != nil {
		logger.Fatalf("register slash commands: %v", err)
	}

	logger.Printf(
		"bot ready user=%s guild_sync=%q tz=%s post_time=%02d:00:%02d r2_mode=%t r2_poller=%t submit_enabled=%t",
		session.State.User.Username,
		cfg.guildID,
		cfg.location.String(),
		cfg.postHour,
		int(cfg.postDelay/time.Second),
		blobs.UsesPublicURL(),
		r2Poller.Enabled(),
		cfg.reviewChannelID != "",
	)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	scheduler := events.NewScheduler(db, blobs, session, cfg.location, cfg.postDelay, logger)

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		scheduler.Start(ctx)
	}()

	if r2Poller.Enabled() {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r2Poller.Start(ctx)
		}()
	}

	if cfg.internalAddr != "" {
		startInternalAPI(ctx, &wg, cfg, cmdHandler, logger)
	}

	<-ctx.Done()
	logger.Println("shutting down...")
	wg.Wait()
}

// startInternalAPI binds the internal submit API synchronously, so a bad or
// busy ANIDAY_INTERNAL_ADDR stops startup, then serves it in a goroutine
// tracked by wg until ctx ends and in-flight submissions drain.
func startInternalAPI(
	ctx context.Context,
	wg *sync.WaitGroup,
	cfg config,
	h *commands.Handler,
	logger *log.Logger,
) {
	ln, err := net.Listen("tcp", cfg.internalAddr)
	if err != nil {
		logger.Fatalf("listen internal submit API on %q: %v", cfg.internalAddr, err)
	}
	srv := intapi.NewServer(cfg.internalAddr, cfg.internalSecret, h, logger)
	logger.Printf("internal submit API listening on %s", ln.Addr())

	wg.Add(1)
	go func() {
		defer wg.Done()
		if err := intapi.Serve(ctx, srv, ln); err != nil {
			logger.Printf("internal submit API stopped: %v", err)
		}
	}()
}
