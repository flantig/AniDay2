package models

import "time"

const (
	MediaTypeAnime   = "ANIME"
	MediaTypeManga   = "MANGA"
	MediaTypeUnknown = "UNKNOWN"
)

type Entry struct {
	ID              int64
	Month           int
	Day             int
	DayKey          string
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
	CreatedAt       time.Time
}

type Subscription struct {
	GuildID        string
	ChannelID      string
	PostHourUTC    int
	Enabled        bool
	NSFWEnabled    bool
	LastPostedDate string
	UpdatedAt      time.Time
}
