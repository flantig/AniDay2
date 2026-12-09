package intapi

import (
	"net/http"
	"strings"

	"github.com/flantig/AniDay2/submitapi"
)

const (
	minSearchRunes = 2
	maxSearchRunes = 100
)

// handleAniListSearch serves GET /internal/v1/anilist/search?q=..., clamping q
// to 100 runes without ellipsis, returning {"items":[]} for queries under 2
// runes, and delegating paced 7-day-cached searches to AniList.SearchPage.
func (a *apiHandler) handleAniListSearch(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	runes := []rune(q)
	if len(runes) > maxSearchRunes {
		q = strings.TrimSpace(string(runes[:maxSearchRunes]))
		runes = []rune(q)
	}
	if len(runes) < minSearchRunes || a.anilist == nil {
		writeJSON(w, a.log, submitapi.SearchResponse{Items: []submitapi.SearchItem{}})
		return
	}

	found, err := a.anilist.SearchPage(r.Context(), q)
	if err != nil {
		a.log.Printf("intapi: anilist search %q failed: %v", q, err)
		http.Error(w, http.StatusText(http.StatusBadGateway), http.StatusBadGateway)
		return
	}

	items := make([]submitapi.SearchItem, 0, len(found))
	for _, m := range found {
		items = append(items, submitapi.SearchItem{
			AniListID:  m.ID,
			Title:      m.Title,
			MediaType:  m.MediaType,
			Episodes:   m.Episodes,
			Chapters:   m.Chapters,
			NSFW:       m.IsAdult,
			AniListURL: m.SiteURL,
			HasCover:   strings.TrimSpace(m.CoverURL) != "",
		})
	}

	writeJSON(w, a.log, submitapi.SearchResponse{Items: items})
}
