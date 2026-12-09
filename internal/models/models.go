package models

import "time"

const (
	MediaTypeAnime   = "ANIME"
	MediaTypeManga   = "MANGA"
	MediaTypeGame    = "GAME"
	MediaTypeOther   = "OTHER"
	MediaTypeUnknown = "UNKNOWN"

	MethodCommunity = "community"

	SubmissionStatusPending  = "pending"
	SubmissionStatusApproved = "approved"
	SubmissionStatusRejected = "rejected"

	SubmissionSourceDiscord = "discord"
	SubmissionSourceWeb     = "web"
)

type Entry struct {
	ID              int64
	Month           int
	Day             int
	DayKey          string
	Weekday         *int
	GalleryIndex    int
	StorageKey      string
	SHA256          string
	PHash           string
	Width           int
	Height          int
	IsNSFW          bool
	SourcePostID    string
	SourcePermalink string
	SourceAuthor    string
	SourceURL       string
	Title           string
	MediaType       string
	AniListID       int
	AniListURL      string
	Description     string
	Score           string
	Genres          []string
	Episodes        int
	Chapters        int
	Method          string
	Variant         string
	CreatedAt       time.Time
}

type Subscription struct {
	GuildID        string
	ChannelID      string
	PostHour       int
	Enabled        bool
	NSFWEnabled    bool
	LastPostedDate string
	UpdatedAt      time.Time
}

type Submission struct {
	ID              int64
	Status          string
	Month           int
	Day             int
	DayKey          string
	PendingKey      string
	SHA256          string
	PHash           string
	Width           int
	Height          int
	IsNSFW          bool
	SubmitterID     string
	SubmitterName   string
	SourceGuildID   string
	Title           string
	MediaType       string
	AniListID       int
	AniListURL      string
	Description     string
	Score           string
	Genres          []string
	Episodes        int
	Chapters        int
	ReviewChannelID string
	ReviewMessageID string
	Source          string // SubmissionSourceDiscord or SubmissionSourceWeb
	SubmitDay       string // submitter-local YYYY-MM-DD for the daily limit; empty means unlimited
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

type AniListMedia struct {
	ID           int      `json:"id"`
	Title        string   `json:"title"`
	MediaType    string   `json:"media_type"`
	SiteURL      string   `json:"site_url"`
	Description  string   `json:"description"`
	AverageScore int      `json:"average_score"`
	Genres       []string `json:"genres"`
	Episodes     int      `json:"episodes"`
	Chapters     int      `json:"chapters"`
	IsAdult      bool     `json:"is_adult"`
	CoverURL     string   `json:"cover_url,omitempty"`
}

type R2UsageStatus struct {
	MonthKey        string
	StoredBytes     int64
	MaxStorageBytes int64
	ClassAOps       int64
	MaxClassAOps    int64
	ClassBOps       int64
	MaxClassBOps    int64
}
