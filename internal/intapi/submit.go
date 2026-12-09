package intapi

import (
	"errors"
	"io"
	"log"
	"net/http"
	"time"

	"github.com/flantig/AniDay2/internal/commands"
	"github.com/flantig/AniDay2/submitapi"
)

// maxBodyBytes allows the largest image plus room for the meta part and
// multipart framing.
const maxBodyBytes = submitapi.MaxImageBytes + 64<<10

type submitHandler struct {
	secret []byte
	h      *commands.Handler
	log    *log.Logger
}

// ServeHTTP rejects a missing, stale or malformed timestamp or signature
// header with 401 before reading anything, then reads the whole capped body,
// verifies the HMAC over Content-Type and body, decodes the multipart meta
// and image, and returns SubmitImage's Result as JSON with 200 for every
// business outcome. Transport problems map to 413 (oversize) and 400 (malformed).
func (sh *submitHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	now := time.Now()
	tsHdr, sigHdr := r.Header.Get(submitapi.HeaderTimestamp), r.Header.Get(submitapi.HeaderSignature)
	if err := submitapi.CheckHeaders(tsHdr, sigHdr, now); err != nil {
		sh.fail(w, http.StatusUnauthorized, err)
		return
	}

	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	if err != nil {
		var maxErr *http.MaxBytesError
		status := http.StatusBadRequest
		if errors.As(err, &maxErr) {
			status = http.StatusRequestEntityTooLarge
		}
		sh.fail(w, status, err)
		return
	}

	contentType := r.Header.Get("Content-Type")
	if err := submitapi.Verify(sh.secret, tsHdr, sigHdr, contentType, body, now); err != nil {
		sh.fail(w, http.StatusUnauthorized, err)
		return
	}

	in, err := decodeSubmission(contentType, body)
	switch {
	case errors.Is(err, errTooLarge):
		sh.fail(w, http.StatusRequestEntityTooLarge, err)
		return
	case err != nil:
		sh.fail(w, http.StatusBadRequest, err)
		return
	}

	writeJSON(w, sh.log, sh.h.SubmitImage(r.Context(), in))
}

// fail logs the reason (never headers or body) and sends a bare status.
func (sh *submitHandler) fail(w http.ResponseWriter, status int, err error) {
	if sh.log != nil {
		sh.log.Printf("intapi: rejected submit request (%d): %v", status, err)
	}
	http.Error(w, http.StatusText(status), status)
}
