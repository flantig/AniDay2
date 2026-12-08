package submitapi

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strconv"
	"time"
)

// MaxClockSkew is how far a request timestamp may sit from the verifier's clock.
const MaxClockSkew = 300 * time.Second

var (
	ErrBadTimestamp = errors.New("submitapi: missing, malformed or stale timestamp")
	ErrBadSignature = errors.New("submitapi: signature mismatch")
)

// Sign returns the lowercase hex HMAC-SHA256 of "v1\n<ts>\n<hex sha256(body)>".
// Hashing the body first keeps the MAC input small and fixed in shape; ts is
// Unix seconds and must be sent unchanged in HeaderTimestamp.
func Sign(secret []byte, ts int64, body []byte) string {
	return hex.EncodeToString(mac(secret, ts, body))
}

// Verify checks a request signed by Sign. It rejects an empty secret, a
// timestamp more than MaxClockSkew from now (either direction) and any
// signature that is not hex or differs, comparing in constant time.
func Verify(secret []byte, tsHdr, sigHdr string, body []byte, now time.Time) error {
	ts, err := strconv.ParseInt(tsHdr, 10, 64)
	if err != nil {
		return ErrBadTimestamp
	}
	if skew := now.Sub(time.Unix(ts, 0)).Abs(); skew > MaxClockSkew {
		return ErrBadTimestamp
	}

	got, err := hex.DecodeString(sigHdr)
	if err != nil || len(secret) == 0 || !hmac.Equal(got, mac(secret, ts, body)) {
		return ErrBadSignature
	}

	return nil
}

func mac(secret []byte, ts int64, body []byte) []byte {
	sum := sha256.Sum256(body)
	m := hmac.New(sha256.New, secret)
	m.Write([]byte("v1\n" + strconv.FormatInt(ts, 10) + "\n" + hex.EncodeToString(sum[:])))
	return m.Sum(nil)
}
