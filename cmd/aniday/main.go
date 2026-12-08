package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/flantig/AniDay2/internal/commands"
	"github.com/flantig/AniDay2/internal/events"
	"github.com/flantig/AniDay2/internal/store"
)

type config struct {
	token           string
	dataDir         string
	dbPath          string
	postHourUTC     int
	guildID         string
	r2PublicBaseURL string
}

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

	blobs := store.NewLocalStore(cfg.dataDir, cfg.r2PublicBaseURL)

	session, err := discordgo.New("Bot " + cfg.token)
	if err != nil {
		logger.Fatalf("create discord session: %v", err)
	}
	session.Identify.Intents = discordgo.IntentsGuilds

	cmdHandler := &commands.Handler{
		DB:          db,
		Blobs:       blobs,
		PostHourUTC: cfg.postHourUTC,
		Now:         time.Now,
		Logger:      logger,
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
		"bot ready user=%s guild_sync=%q post_hour_utc=%02d r2_mode=%t",
		session.State.User.Username,
		cfg.guildID,
		cfg.postHourUTC,
		blobs.UsesPublicURL(),
	)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	scheduler := events.NewScheduler(db, blobs, session, logger)

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		scheduler.Start(ctx)
	}()

	<-ctx.Done()
	logger.Println("shutting down...")
	wg.Wait()
}

// loadConfig reads runtime settings from environment variables and validates
// required fields and ranges (DISCORD_TOKEN required, post hour 0 to 23 UTC).
// Any leading "Bot " prefix on DISCORD_TOKEN is stripped so main can safely
// prepend "Bot " once when constructing the discordgo session.
func loadConfig() (config, error) {
	token := strings.TrimSpace(os.Getenv("DISCORD_TOKEN"))
	token = strings.TrimSpace(strings.TrimPrefix(token, "Bot "))
	if token == "" {
		return config{}, fmt.Errorf("DISCORD_TOKEN is required")
	}

	dataDir := strings.TrimSpace(os.Getenv("ANIDAY_DATA_DIR"))
	if dataDir == "" {
		dataDir = "./data"
	}

	dbPath := strings.TrimSpace(os.Getenv("ANIDAY_DB_PATH"))
	if dbPath == "" {
		dbPath = filepath.Join(dataDir, "aniday.db")
	}

	postHourUTC := 6
	if rawHour := strings.TrimSpace(os.Getenv("ANIDAY_POST_HOUR_UTC")); rawHour != "" {
		hour, err := strconv.Atoi(rawHour)
		if err != nil || hour < 0 || hour > 23 {
			return config{}, fmt.Errorf("ANIDAY_POST_HOUR_UTC must be an integer from 0 to 23")
		}
		postHourUTC = hour
	}

	return config{
		token:           token,
		dataDir:         dataDir,
		dbPath:          dbPath,
		postHourUTC:     postHourUTC,
		guildID:         strings.TrimSpace(os.Getenv("ANIDAY_GUILD_ID")),
		r2PublicBaseURL: strings.TrimSpace(os.Getenv("ANIDAY_R2_PUBLIC_BASE_URL")),
	}, nil
}
