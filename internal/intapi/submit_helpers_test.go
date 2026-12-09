package intapi

import (
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"mime/multipart"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/flantig/AniDay2/submitapi"
)

// part is one multipart field; raw parts let tests send malformed meta.
type part struct {
	name string
	data []byte
}

func metaPart(t *testing.T, m submitapi.Meta) part {
	t.Helper()
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("marshal meta: %v", err)
	}
	return part{"meta", raw}
}

func testPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 16, 12))
	for i := range img.Pix {
		img.Pix[i] = uint8(i * 7)
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return buf.Bytes()
}

// multipartBody encodes parts as multipart/form-data and returns the body
// with its Content-Type (which carries the boundary).
func multipartBody(parts ...part) ([]byte, string) {
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	for _, p := range parts {
		w, _ := mw.CreateFormFile(p.name, p.name)
		_, _ = w.Write(p.data)
	}
	_ = mw.Close()
	return body.Bytes(), mw.FormDataContentType()
}

// post signs the multipart body of parts with secret at ts and POSTs it.
func (ah *apiHarness) post(t *testing.T, secret []byte, ts time.Time, parts ...part) *http.Response {
	t.Helper()
	body, ct := multipartBody(parts...)
	return ah.send(t, ct, body, strconv.FormatInt(ts.Unix(), 10), submitapi.Sign(secret, ts.Unix(), ct, body))
}

// send POSTs body with the given Content-Type and auth headers as is.
func (ah *apiHarness) send(t *testing.T, ct string, body []byte, tsHdr, sigHdr string) *http.Response {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, ah.srv.URL+SubmitPath, bytes.NewReader(body))
	req.Header.Set("Content-Type", ct)
	req.Header.Set(submitapi.HeaderTimestamp, tsHdr)
	req.Header.Set(submitapi.HeaderSignature, sigHdr)

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST: %v", err)
	}
	t.Cleanup(func() { _ = resp.Body.Close() })
	return resp
}

func validMeta() submitapi.Meta {
	return submitapi.Meta{SubmitterID: oldUser, SubmitterName: "Web User", DayKey: "12-08", Title: "Frieren", MediaType: "ANIME"}
}
