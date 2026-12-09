package intapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"strconv"
	"strings"

	"github.com/flantig/AniDay2/internal/commands"
	"github.com/flantig/AniDay2/internal/helpers"
	"github.com/flantig/AniDay2/internal/models"
	"github.com/flantig/AniDay2/submitapi"
)

var (
	errTooLarge  = errors.New("intapi: request too large")
	errMalformed = errors.New("intapi: malformed request")
)

// partLimits caps each accepted part; any other part name is malformed.
var partLimits = map[string]int64{
	"meta":  submitapi.MaxMetaBytes,
	"image": submitapi.MaxImageBytes,
}

// decodeSubmission parses the signed multipart body into a SubmitInput with
// Source forced to web. meta must be JSON within MaxMetaBytes with a canonical
// decimal submitter ID and non-negative anilist_id; image must be non-empty
// and within MaxImageBytes. Name and title are clamped to their rune caps.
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
	if meta.AniListID < 0 {
		return commands.SubmitInput{}, fmt.Errorf("%w: anilist_id", errMalformed)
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
		AniListID:     meta.AniListID,
		NSFW:          meta.NSFW,
	}, nil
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
