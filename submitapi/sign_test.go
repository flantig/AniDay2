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

const testTS int64 = 1765195200

// TestSignGoldenVector pins the wire format against a value computed outside
// Go: printf 'v1\n1765195200\n<sha256 hex of body>' | openssl dgst -sha256 -hmac <secret>.
func TestSignGoldenVector(t *testing.T) {
	const want = "45baba0316ad20e5b64818da533b15551ded68fa0676779e5e92536884f92d2d"
	if got := Sign(testSecret, testTS, testBody); got != want {
		t.Fatalf("Sign = %s, want %s", got, want)
	}
}

func TestVerify(t *testing.T) {
	sig := Sign(testSecret, testTS, testBody)
	ts := strconv.FormatInt(testTS, 10)
	at := func(offset time.Duration) time.Time { return time.Unix(testTS, 0).Add(offset) }

	cases := []struct {
		name   string
		secret []byte
		ts     string
		sig    string
		body   []byte
		now    time.Time
		want   error
	}{
		{"valid", testSecret, ts, sig, testBody, at(0), nil},
		{"skew +300s allowed", testSecret, ts, sig, testBody, at(MaxClockSkew), nil},
		{"skew -300s allowed", testSecret, ts, sig, testBody, at(-MaxClockSkew), nil},
		{"skew +301s rejected", testSecret, ts, sig, testBody, at(MaxClockSkew + time.Second), ErrBadTimestamp},
		{"skew -301s rejected", testSecret, ts, sig, testBody, at(-MaxClockSkew - time.Second), ErrBadTimestamp},
		{"malformed timestamp", testSecret, "12x", sig, testBody, at(0), ErrBadTimestamp},
		{"empty timestamp", testSecret, "", sig, testBody, at(0), ErrBadTimestamp},
		{"tampered body", testSecret, ts, sig, []byte(`{"day_key":"12-09"}`), at(0), ErrBadSignature},
		{"tampered timestamp", testSecret, strconv.FormatInt(testTS+1, 10), sig, testBody, at(0), ErrBadSignature},
		{"wrong secret", []byte("another-secret-0123456789abcdef0"), ts, sig, testBody, at(0), ErrBadSignature},
		{"empty secret", nil, ts, Sign(nil, testTS, testBody), testBody, at(0), ErrBadSignature},
		{"non-hex signature", testSecret, ts, "zz" + sig[2:], testBody, at(0), ErrBadSignature},
		{"truncated signature", testSecret, ts, sig[:62], testBody, at(0), ErrBadSignature},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := Verify(tc.secret, tc.ts, tc.sig, tc.body, tc.now); !errors.Is(err, tc.want) {
				t.Fatalf("Verify = %v, want %v", err, tc.want)
			}
		})
	}
}
