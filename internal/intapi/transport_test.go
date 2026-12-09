package intapi

import (
	"bytes"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/flantig/AniDay2/submitapi"
)

func TestSubmitTransportErrors(t *testing.T) {
	img := testPNG(t)
	now := time.Now()
	cases := []struct {
		name   string
		secret []byte
		ts     time.Time
		parts  func(t *testing.T) []part
		want   int
	}{
		{"wrong secret", []byte("another-secret-another-secret-xx"), now, nil, http.StatusUnauthorized},
		{"stale timestamp", testSecret, now.Add(-10 * time.Minute), nil, http.StatusUnauthorized},
		{"bad meta json", testSecret, now, func(*testing.T) []part { return []part{{"meta", []byte("{nope")}, {"image", img}} }, http.StatusBadRequest},
		{"missing image", testSecret, now, func(t *testing.T) []part { return []part{metaPart(t, validMeta())} }, http.StatusBadRequest},
		{"non-numeric submitter", testSecret, now, func(t *testing.T) []part {
			m := validMeta()
			m.SubmitterID = "abc"
			return []part{metaPart(t, m), {"image", img}}
		}, http.StatusBadRequest},
		{"non-canonical submitter", testSecret, now, func(t *testing.T) []part {
			m := validMeta()
			m.SubmitterID = "0" + oldUser
			return []part{metaPart(t, m), {"image", img}}
		}, http.StatusBadRequest},
		{"meta over 4 KiB", testSecret, now, func(t *testing.T) []part {
			m := validMeta()
			m.Title = strings.Repeat("x", submitapi.MaxMetaBytes)
			return []part{metaPart(t, m), {"image", img}}
		}, http.StatusBadRequest},
		{"repeated meta part", testSecret, now, func(t *testing.T) []part {
			return []part{metaPart(t, validMeta()), metaPart(t, validMeta()), {"image", img}}
		}, http.StatusBadRequest},
		{"unknown part", testSecret, now, func(t *testing.T) []part {
			return []part{metaPart(t, validMeta()), {"image", img}, {"extra", []byte("x")}}
		}, http.StatusBadRequest},
		{"oversize image", testSecret, now, func(t *testing.T) []part {
			return []part{metaPart(t, validMeta()), {"image", make([]byte, submitapi.MaxImageBytes+1)}}
		}, http.StatusRequestEntityTooLarge},
		{"oversize body", testSecret, now, func(t *testing.T) []part {
			return []part{metaPart(t, validMeta()), {"image", make([]byte, maxBodyBytes)}}
		}, http.StatusRequestEntityTooLarge},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ah := newAPIHarness(t)
			parts := []part{metaPart(t, validMeta()), {"image", img}}
			if tc.parts != nil {
				parts = tc.parts(t)
			}
			if resp := ah.post(t, tc.secret, tc.ts, parts...); resp.StatusCode != tc.want {
				t.Fatalf("status = %d, want %d", resp.StatusCode, tc.want)
			}
			if len(ah.cards) != 0 {
				t.Fatalf("rejected request posted a review card")
			}
		})
	}
}

// TestSubmitSignatureCoversBodyAndContentType sends a fresh timestamp with a
// signature made for a different body, then for a different Content-Type.
func TestSubmitSignatureCoversBodyAndContentType(t *testing.T) {
	ah := newAPIHarness(t)
	body, ct := multipartBody(metaPart(t, validMeta()), part{"image", testPNG(t)})
	now := time.Now().Unix()
	ts := strconv.FormatInt(now, 10)

	tampered := bytes.Replace(body, []byte("Frieren"), []byte("Frieran"), 1)
	if resp := ah.send(t, ct, tampered, ts, submitapi.Sign(testSecret, now, ct, body)); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("tampered body: status %d, want 401", resp.StatusCode)
	}
	otherCT := "multipart/form-data; boundary=other"
	if resp := ah.send(t, ct, body, ts, submitapi.Sign(testSecret, now, otherCT, body)); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("content type not covered: status %d, want 401", resp.StatusCode)
	}
	if len(ah.cards) != 0 {
		t.Fatalf("a rejected request posted a review card")
	}
}

// readCounter records whether the handler touched the request body.
type readCounter struct{ reads int }

func (r *readCounter) Read([]byte) (int, error) {
	r.reads++
	return 0, io.EOF
}

// TestSubmitRejectsBadAuthHeadersBeforeBody checks that bad or stale auth
// headers get 401 without the handler reading a single body byte.
func TestSubmitRejectsBadAuthHeadersBeforeBody(t *testing.T) {
	now := time.Now()
	fresh := strconv.FormatInt(now.Unix(), 10)
	goodSig := strings.Repeat("ab", 32)
	cases := []struct{ name, ts, sig string }{
		{"missing timestamp", "", goodSig},
		{"stale timestamp", strconv.FormatInt(now.Add(-10*time.Minute).Unix(), 10), goodSig},
		{"future timestamp", strconv.FormatInt(now.Add(10*time.Minute).Unix(), 10), goodSig},
		{"missing signature", fresh, ""},
		{"non-hex signature", fresh, strings.Repeat("zz", 32)},
		{"short signature", fresh, goodSig[:62]},
	}

	sh := &submitHandler{secret: testSecret, log: log.New(io.Discard, "", 0)}
	for _, tc := range cases {
		body := &readCounter{}
		req := httptest.NewRequest(http.MethodPost, SubmitPath, body)
		req.Header.Set(submitapi.HeaderTimestamp, tc.ts)
		req.Header.Set(submitapi.HeaderSignature, tc.sig)
		rec := httptest.NewRecorder()

		sh.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized || body.reads != 0 {
			t.Fatalf("%s: status %d after %d body reads, want 401 and none", tc.name, rec.Code, body.reads)
		}
	}
}
