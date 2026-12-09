package main

import (
	"context"
	"log"
	"net"
	"path/filepath"
	"sync"

	"github.com/flantig/AniDay2/internal/anilist"
	"github.com/flantig/AniDay2/internal/commands"
	"github.com/flantig/AniDay2/internal/intapi"
)

// startInternalAPI binds the internal API synchronously, so a bad or busy
// ANIDAY_INTERNAL_ADDR stops startup, then serves it in a goroutine tracked by
// wg until ctx ends and in-flight submissions drain. Archive, image, search and
// cover handlers share the submit handler's store, blob store and AniList client.
func startInternalAPI(
	ctx context.Context,
	wg *sync.WaitGroup,
	cfg config,
	h *commands.Handler,
	al *anilist.Client,
	logger *log.Logger,
) {
	ln, err := net.Listen("tcp", cfg.internalAddr)
	if err != nil {
		logger.Fatalf("listen internal API on %q: %v", cfg.internalAddr, err)
	}
	srv := intapi.NewServer(intapi.Config{
		Addr:      cfg.internalAddr,
		Secret:    cfg.internalSecret,
		Submitter: h,
		Store:     h.DB,
		Blobs:     h.Blobs,
		AniList:   al,
		CoverDir:  filepath.Join(cfg.dataDir, "covers"),
		Location:  cfg.location,
		Logger:    logger,
	})
	logger.Printf("internal API listening on %s", ln.Addr())

	wg.Add(1)
	go func() {
		defer wg.Done()
		if err := intapi.Serve(ctx, srv, ln); err != nil {
			logger.Printf("internal API stopped: %v", err)
		}
	}()
}
