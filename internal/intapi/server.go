// Package intapi is the bot's internal HTTP API for the Pelican House web
// front end. It only decodes, authenticates and encodes; every submit rule
// lives in commands.Handler.SubmitImage.
package intapi

import (
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"time"

	"github.com/flantig/AniDay2/internal/commands"
)

const (
	// SubmitPath is the only route; the web signs and POSTs multipart here.
	SubmitPath = "/internal/v1/submissions"

	// readTimeout caps reading a request; a request that arrived just before
	// shutdown may still be reading, then runs SubmitImage, so the graceful
	// wait covers both (70 s with today's values).
	readTimeout     = 20 * time.Second
	shutdownTimeout = readTimeout + commands.MaxSubmitDuration
)

// NewServer builds the internal API server with the timeouts from the plan:
// bot work is capped at 45 s inside SubmitImage, so a 55 s write timeout
// always leaves room to send the result. secret must be the same bytes the
// web passes to submitapi.Sign.
func NewServer(addr string, secret []byte, h *commands.Handler, logger *log.Logger) *http.Server {
	mux := http.NewServeMux()
	mux.Handle("POST "+SubmitPath, &submitHandler{secret: secret, h: h, log: logger})

	return &http.Server{
		Addr:              addr,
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
// in-flight submissions up to shutdownTimeout to finish. It returns nil on
// a clean shutdown and the serve error otherwise.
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
