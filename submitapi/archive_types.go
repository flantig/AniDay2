package submitapi

// DaysResponse lists every populated MM-DD archive day key for Year.
type DaysResponse struct {
	Year int      `json:"year"`
	Days []string `json:"days"`
}

// DayEntriesResponse lists all archive entries resolved for Day (MM-DD) in Year.
type DayEntriesResponse struct {
	Day     string      `json:"day"`
	Year    int         `json:"year"`
	Entries []EntryItem `json:"entries"`
}

// EntryItem is the public-safe archive representation of a single entry with
// zero submitter or Reddit provenance fields.
type EntryItem struct {
	ID            int64       `json:"id"`
	Day           string      `json:"day"`
	Title         string      `json:"title"`
	Name          string      `json:"name"`
	MediaType     string      `json:"media_type"`
	Synopsis      string      `json:"synopsis"`
	Info          [][2]string `json:"info"`
	AniList       string      `json:"anilist"`
	LinkLabel     string      `json:"link_label,omitempty"`
	AniListID     int         `json:"anilist_id"`
	HasCover      bool        `json:"has_cover"`
	HasEntryCover bool        `json:"has_entry_cover,omitempty"`
	Width         int         `json:"width"`
	Height        int         `json:"height"`
	NSFW          bool        `json:"nsfw"`
	Variant       string      `json:"variant"`
}

// SearchResponse wraps up to 6 ANIME/MANGA AniList search candidates.
type SearchResponse struct {
	Items []SearchItem `json:"items"`
}

// SearchItem represents one AniList typeahead candidate returned to the web picker.
type SearchItem struct {
	AniListID  int    `json:"anilist_id"`
	Title      string `json:"title"`
	MediaType  string `json:"media_type"`
	Episodes   int    `json:"episodes"`
	Chapters   int    `json:"chapters"`
	NSFW       bool   `json:"nsfw"`
	AniListURL string `json:"anilist_url"`
	HasCover   bool   `json:"has_cover"`
}
