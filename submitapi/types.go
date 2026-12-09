// Package submitapi is the public, stdlib-only contract between the AniDay bot's
// internal HTTP API and the Pelican House web front end: the submission and
// archive DTOs, the single submit outcome enum, shared size limits, and HMAC
// request signing in sign.go.
package submitapi

// Request headers used to authenticate web calls to the internal HTTP API.
const (
	HeaderTimestamp      = "X-Submit-Timestamp"
	HeaderSignature      = "X-Submit-Signature"
	HeaderInternalSecret = "X-Internal-Secret"
)

// Result.Status values. This is the only outcome enum: every submit path maps
// its result onto exactly one of these.
const (
	StatusOK               = "ok"
	StatusDisabled         = "disabled"
	StatusInvalidDate      = "invalid_date"
	StatusInvalidImage     = "invalid_image"
	StatusUnsupportedImage = "unsupported_image"
	StatusTooLarge         = "too_large"
	StatusAccountTooNew    = "account_too_new"
	StatusDailyLimit       = "daily_limit"
	StatusDuplicate        = "duplicate"
	StatusQueueFull        = "queue_full"
	StatusUserPendingLimit = "user_pending_limit"
	StatusTooManyAttempts  = "too_many_attempts"
	StatusBusy             = "busy"
	StatusError            = "error"
)

// Limits shared by the bot and the web. Image limits apply to the uploaded
// bytes and again to the bytes left after stripping or conversion; still
// images use the Image limits, animated GIF and APNG the stricter Anim ones.
const (
	MaxImageBytes      = 8 << 20
	MaxImagePixels     = 40_000_000
	MaxImageSide       = 16384
	MaxAnimPixels      = 4_000_000
	MaxAnimSide        = 4096
	MaxAnimFrames      = 300
	MaxAnimTotalPixels = 150_000_000
	MaxTitleRunes      = 200
	MaxNameRunes       = 100
	MaxMetaBytes       = 4096
)

// Meta is the JSON "meta" part of a web submission. The bot treats every field
// as untrusted input and re-validates it.
type Meta struct {
	SubmitterID   string `json:"submitter_id"`
	SubmitterName string `json:"submitter_name"`
	DayKey        string `json:"day_key"`
	Title         string `json:"title"`
	MediaType     string `json:"media_type"`
	AniListID     int    `json:"anilist_id,omitempty"`
	NSFW          bool   `json:"nsfw"`
}

// Result is the bot's answer to a submission. Message is user-facing text;
// SubmissionID is set only when Status is StatusOK.
type Result struct {
	Status       string `json:"status"`
	Message      string `json:"message"`
	DayLabel     string `json:"day_label"`
	SubmissionID int64  `json:"submission_id"`
}
