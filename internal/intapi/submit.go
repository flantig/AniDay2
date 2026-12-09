package intapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"mime/multipart"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/flantig/AniDay2/internal/commands"
	"github.com/flantig/AniDay2/internal/helpers"
	"github.com/flantig/AniDay2/internal/models"
	"github.com/flantig/AniDay2/submitapi"
)

// maxBodyBytes allows the largest image plus room for the meta part and
// multipart framing.
const maxBodyBytes = submitapi.MaxImageBytes + 64<<10

var (
	errTooLarge  = errors.New("intapi: request too large")
	errMalformed = errors.New("intapi: malformed request")
)

type submitHandler struct {
	secret []byte
	h      *commands.Handler
	log    *log.Logger
}

// ServeHTTP rejects a missing, stale or malformed timestamp or signature
// header with 401 before reading anything, then reads the whole capped body,
// verifies the HMAC over Content-Type and body, decodes the multipart meta
// and image, and returns SubmitImage's Result as JSON with 200 for every
// business outcome. Other transport problems map to 413 (oversize) and 400
// (malformed). One clock reading serves both checks.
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

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(sh.h.SubmitImage(r.Context(), in)); err != nil {
		sh.log.Printf("intapi: write result failed: %v", err)
	}
}

// fail logs the reason (never headers or body) and sends a bare status.
func (sh *submitHandler) fail(w http.ResponseWriter, status int, err error) {
	sh.log.Printf("intapi: rejected submit request (%d): %v", status, err)
	http.Error(w, http.StatusText(status), status)
}

// decodeSubmission parses the signed multipart body into a SubmitInput with
// Source forced to web. meta must be JSON within MaxMetaBytes with a
// canonical decimal submitter ID (no sign or leading zeros); image must be
// non-empty and within MaxImageBytes (else errTooLarge). Name and title are
// cut to their rune caps.
func decodeSubmission(contentType string, body []byte) (commands.SubmitInput, error) {
	parts, err := readParts(contentType, body)
	if err != nil {
		return commands.SubmitInput{}, err
	}

	var meta submitapi.Meta
	if err := json.Unmarshal(parts["meta"], &meta); err != nil {
		return commands.SubmitInput{}, fmt.Errorf("%w: meta: %v", errMalformed, err)
	}
	if n, err := strconv.ParseUint(meta.SubmitterID, 10, 64); err != nil || strconv.FormatUint(n, 10) != meta.SubmitterID {
		return commands.SubmitInput{}, fmt.Errorf("%w: submitter_id", errMalformed)
	}
	if len(parts["image"]) == 0 {
		return commands.SubmitInput{}, fmt.Errorf("%w: empty image", errMalformed)
	}

	return commands.SubmitInput{
		DayKey:        strings.TrimSpace(meta.DayKey),
		Image:         parts["image"],
		SubmitterID:   meta.SubmitterID,
		SubmitterName: helpers.TruncateRunes(strings.TrimSpace(meta.SubmitterName), submitapi.MaxNameRunes),
		Source:        models.SubmissionSourceWeb,
		Title:         helpers.TruncateRunes(strings.TrimSpace(meta.Title), submitapi.MaxTitleRunes),
		MediaType:     meta.MediaType,
		NSFW:          meta.NSFW,
	}, nil
}

// partLimits caps each accepted part; any other part name is malformed.
var partLimits = map[string]int64{
	"meta":  submitapi.MaxMetaBytes,
	"image": submitapi.MaxImageBytes,
}

// readParts reads exactly one meta and one image part, each capped by
// partLimits. Reading one byte past a cap tells oversize from exact fit.
func readParts(contentType string, body []byte) (map[string][]byte, error) {
	mediaType, params, err := mime.ParseMediaType(contentType)
	if err != nil || mediaType != "multipart/form-data" || params["boundary"] == "" {
		return nil, fmt.Errorf("%w: content type %q", errMalformed, contentType)
	}

	parts := make(map[string][]byte, len(partLimits))
	mr := multipart.NewReader(bytes.NewReader(body), params["boundary"])
	for {
		p, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("%w: %v", errMalformed, err)
		}

		name := p.FormName()
		limit, ok := partLimits[name]
		if _, dup := parts[name]; !ok || dup {
			return nil, fmt.Errorf("%w: unexpected or repeated part %q", errMalformed, name)
		}

		data, err := io.ReadAll(io.LimitReader(p, limit+1))
		if err != nil {
			return nil, fmt.Errorf("%w: part %q: %v", errMalformed, name, err)
		}
		if int64(len(data)) > limit {
			if name == "image" {
				return nil, fmt.Errorf("%w: image part", errTooLarge)
			}
			return nil, fmt.Errorf("%w: %s part over %d bytes", errMalformed, name, limit)
		}
		parts[name] = data
	}

	if len(parts) != len(partLimits) {
		return nil, fmt.Errorf("%w: need meta and image parts", errMalformed)
	}

	return parts, nil
}
