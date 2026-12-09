// Package intapi is the bot's internal HTTP API for the Pelican House web
// front end, exposing HMAC-signed community submissions alongside secret-gated
// archive, image, AniList search, and cover proxy endpoints.
package intapi

import (
	"context"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"time"
	_ "time/tzdata"

	"github.com/flantig/AniDay2/internal/commands"
	"github.com/flantig/AniDay2/internal/models"
	"github.com/flantig/AniDay2/internal/store"
)

const (
	SubmitPath  = "/internal/v1/submissions"
	DaysPath    = "/internal/v1/days"
	ImagesPath  = "/internal/v1/images"
	SearchPath  = "/internal/v1/anilist/search"
	CoverPath   = "/internal/v1/anilist/cover"
	EntriesPath = "/internal/v1/entries"

	readTimeout     = 20 * time.Second
	shutdownTimeout = readTimeout + commands.MaxSubmitDuration
	coverTimeout    = 10 * time.Second
)

// SearchClient defines the AniList lookups used by search and cover handlers.
type SearchClient interface {
	LookupByID(ctx context.Context, id int) (*models.AniListMedia, error)
	SearchPage(ctx context.Context, query string) ([]models.AniListMedia, error)
}

// Config wires dependencies for the internal HTTP server.
type Config struct {
	Addr           string
	Secret         []byte
	Submitter      *commands.Handler
	Store          *store.DB
	Blobs          store.BlobStore
	AniList        SearchClient
	CoverDir       string
	CoverTransport http.RoundTripper
	Location       *time.Location
	Now            func() time.Time
	Logger         *log.Logger
}

type apiHandler struct {
	store     *store.DB
	blobs     store.BlobStore
	anilist   SearchClient
	coverDir  string
	coverHTTP *http.Client
	location  *time.Location
	now       func() time.Time
	log       *log.Logger
}

// NewServer constructs the internal HTTP API server with timeouts sized so
// SubmitImage's 45s cap finishes well inside the 55s WriteTimeout.
func NewServer(cfg Config) *http.Server {
	logger := cfg.Logger
	if logger == nil {
		logger = log.New(io.Discard, "", 0)
	}
	loc := cfg.Location
	if loc == nil {
		loc, _ = time.LoadLocation("America/New_York")
	}
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}

	api := &apiHandler{
		store:     cfg.Store,
		blobs:     cfg.Blobs,
		anilist:   cfg.AniList,
		coverDir:  cfg.CoverDir,
		coverHTTP: newCoverHTTPClient(cfg.CoverTransport),
		location:  loc,
		now:       nowFn,
		log:       logger,
	}

	mux := http.NewServeMux()
	mux.Handle("POST "+SubmitPath, &submitHandler{secret: cfg.Secret, h: cfg.Submitter, log: logger})
	mux.Handle("GET "+DaysPath, requireSecret(cfg.Secret, logger, api.handleListDays))
	mux.Handle("GET "+DaysPath+"/{dayKey}", requireSecret(cfg.Secret, logger, api.handleDayEntries))
	mux.Handle("GET "+ImagesPath+"/{entryID}", requireSecret(cfg.Secret, logger, api.handleEntryImage))
	mux.Handle("GET "+SearchPath, requireSecret(cfg.Secret, logger, api.handleAniListSearch))
	mux.Handle("GET "+CoverPath+"/{anilistID}", requireSecret(cfg.Secret, logger, api.handleAniListCover))
	mux.Handle("GET "+EntriesPath+"/{entryID}/cover", requireSecret(cfg.Secret, logger, api.handleEntryCover))

	return &http.Server{
		Addr:              cfg.Addr,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       readTimeout,
		WriteTimeout:      55 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    16 << 10,
		ErrorLog:          logger,
	}
}

// Serve runs srv on ln until ctx ends, then shuts down gracefully, giving
// in-flight requests up to shutdownTimeout to finish.
func Serve(ctx context.Context, srv *http.Server, ln net.Listener) error {
	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return err
	}
	if err := <-errc; !errors.Is(err, http.ErrServerClosed) {
		return err
	}

	return nil
}
