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
	ErrBadSignature = errors.New("submitapi: malformed signature or signature mismatch")
)

// Sign returns the lowercase hex HMAC-SHA256 of
// "v2\n<ts>\n<contentType>\n<hex sha256(body)>". contentType is the exact
// Content-Type header sent, so the multipart boundary is covered too; ts is
// Unix seconds and must be sent unchanged in HeaderTimestamp.
func Sign(secret []byte, ts int64, contentType string, body []byte) string {
	return hex.EncodeToString(mac(secret, ts, contentType, body))
}

// CheckHeaders is the cheap check a server runs before reading the body: the
// timestamp must parse and sit within MaxClockSkew of now (either
// direction), and the signature must be exactly 64 hex characters.
func CheckHeaders(tsHdr, sigHdr string, now time.Time) error {
	_, _, err := parseHeaders(tsHdr, sigHdr, now)
	return err
}

// Verify repeats CheckHeaders, then compares the signature with the MAC of
// contentType and body in constant time. An empty secret never verifies.
func Verify(secret []byte, tsHdr, sigHdr, contentType string, body []byte, now time.Time) error {
	ts, sig, err := parseHeaders(tsHdr, sigHdr, now)
	if err != nil {
		return err
	}
	if len(secret) == 0 || !hmac.Equal(sig, mac(secret, ts, contentType, body)) {
		return ErrBadSignature
	}

	return nil
}

func parseHeaders(tsHdr, sigHdr string, now time.Time) (int64, []byte, error) {
	ts, err := strconv.ParseInt(tsHdr, 10, 64)
	if err != nil || now.Sub(time.Unix(ts, 0)).Abs() > MaxClockSkew {
		return 0, nil, ErrBadTimestamp
	}

	sig, err := hex.DecodeString(sigHdr)
	if err != nil || len(sig) != sha256.Size {
		return 0, nil, ErrBadSignature
	}

	return ts, sig, nil
}

func mac(secret []byte, ts int64, contentType string, body []byte) []byte {
	sum := sha256.Sum256(body)
	m := hmac.New(sha256.New, secret)
	m.Write([]byte("v2\n" + strconv.FormatInt(ts, 10) + "\n" + contentType + "\n" + hex.EncodeToString(sum[:])))
	return m.Sum(nil)
}
