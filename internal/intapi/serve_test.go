package intapi

import (
	"context"
	"io"
	"log"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/flantig/AniDay2/internal/commands"
)

func TestSubmitRejectsWrongMethod(t *testing.T) {
	ah := newAPIHarness(t)
	resp, err := http.Get(ah.srv.URL + SubmitPath)
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("GET status = %d, want 405", resp.StatusCode)
	}
}

// TestShutdownWaitCoversSubmit ties the graceful wait to the request read
// timeout plus the longest SubmitImage run, so shutdown never cuts one off.
func TestShutdownWaitCoversSubmit(t *testing.T) {
	srv := NewServer(Config{Secret: testSecret, Submitter: &commands.Handler{}, Logger: log.New(io.Discard, "", 0)})
	if want := srv.ReadTimeout + commands.MaxSubmitDuration; shutdownTimeout < want {
		t.Fatalf("shutdownTimeout %v < read %v + submit %v", shutdownTimeout, srv.ReadTimeout, commands.MaxSubmitDuration)
	}
}

// TestServeDrainsInFlightRequest cancels Serve while a handler is running and
// checks the request still completes and Serve then returns cleanly.
func TestServeDrainsInFlightRequest(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	entered := make(chan struct{})
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(entered)
		time.Sleep(200 * time.Millisecond)
		_, _ = io.WriteString(w, "done")
	})}

	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() { served <- Serve(ctx, srv, ln) }()

	got := make(chan string, 1)
	go func() {
		resp, err := http.Get("http://" + ln.Addr().String())
		if err != nil {
			got <- err.Error()
			return
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		got <- string(body)
	}()

	<-entered
	cancel()
	if body := <-got; body != "done" {
		t.Fatalf("in-flight request got %q, want done", body)
	}
	if err := <-served; err != nil {
		t.Fatalf("Serve = %v, want nil", err)
	}
}
