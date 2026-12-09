package submitapi

import (
	"errors"
	"strconv"
	"testing"
	"time"
)

var (
	testSecret = []byte("test-secret-0123456789abcdef0123")
	testBody   = []byte(`{"day_key":"12-08"}`)
)

const (
	testTS int64 = 1765195200
	testCT       = "multipart/form-data; boundary=aniday-test-boundary"
)

// TestSignGoldenVector pins the wire format against a value computed outside
// Go: printf 'v2\n1765195200\n<content type>\n<sha256 hex of body>' |
// openssl dgst -sha256 -hmac <secret>.
func TestSignGoldenVector(t *testing.T) {
	const want = "74c5912a6461b73e52d43cb80ba69665e319d00cc969b046d2685696aea0a326"
	if got := Sign(testSecret, testTS, testCT, testBody); got != want {
		t.Fatalf("Sign = %s, want %s", got, want)
	}
}

func TestVerify(t *testing.T) {
	sig := Sign(testSecret, testTS, testCT, testBody)
	ts := strconv.FormatInt(testTS, 10)
	at := func(offset time.Duration) time.Time { return time.Unix(testTS, 0).Add(offset) }

	cases := []struct {
		name   string
		secret []byte
		ts     string
		sig    string
		ct     string
		body   []byte
		now    time.Time
		want   error
		early  bool // CheckHeaders already rejects, before the body is read
	}{
		{"valid", testSecret, ts, sig, testCT, testBody, at(0), nil, false},
		{"skew +300s allowed", testSecret, ts, sig, testCT, testBody, at(MaxClockSkew), nil, false},
		{"skew -300s allowed", testSecret, ts, sig, testCT, testBody, at(-MaxClockSkew), nil, false},
		{"stale by 301s", testSecret, ts, sig, testCT, testBody, at(MaxClockSkew + time.Second), ErrBadTimestamp, true},
		{"future by 301s", testSecret, ts, sig, testCT, testBody, at(-MaxClockSkew - time.Second), ErrBadTimestamp, true},
		{"malformed timestamp", testSecret, "12x", sig, testCT, testBody, at(0), ErrBadTimestamp, true},
		{"missing timestamp", testSecret, "", sig, testCT, testBody, at(0), ErrBadTimestamp, true},
		{"tampered body", testSecret, ts, sig, testCT, []byte(`{"day_key":"12-09"}`), at(0), ErrBadSignature, false},
		{"tampered boundary", testSecret, ts, sig, testCT + "x", testBody, at(0), ErrBadSignature, false},
		{"tampered timestamp", testSecret, strconv.FormatInt(testTS+1, 10), sig, testCT, testBody, at(0), ErrBadSignature, false},
		{"wrong secret", []byte("another-secret-0123456789abcdef0"), ts, sig, testCT, testBody, at(0), ErrBadSignature, false},
		{"empty secret", nil, ts, Sign(nil, testTS, testCT, testBody), testCT, testBody, at(0), ErrBadSignature, false},
		{"non-hex signature", testSecret, ts, "zz" + sig[2:], testCT, testBody, at(0), ErrBadSignature, true},
		{"truncated signature", testSecret, ts, sig[:62], testCT, testBody, at(0), ErrBadSignature, true},
		{"missing signature", testSecret, ts, "", testCT, testBody, at(0), ErrBadSignature, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := Verify(tc.secret, tc.ts, tc.sig, tc.ct, tc.body, tc.now); !errors.Is(err, tc.want) {
				t.Fatalf("Verify = %v, want %v", err, tc.want)
			}

			if err := CheckHeaders(tc.ts, tc.sig, tc.now); (err != nil) != tc.early || (tc.early && !errors.Is(err, tc.want)) {
				t.Fatalf("CheckHeaders = %v, want early rejection %v", err, tc.early)
			}
		})
	}
}
