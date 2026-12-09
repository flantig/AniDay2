package intapi

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/flantig/AniDay2/internal/helpers"
	"github.com/flantig/AniDay2/submitapi"
)

const (
	rolloverDelay  = 10 * time.Second
	minArchiveYear = 1970
	maxArchiveYear = 2200
)

// handleListDays serves GET /internal/v1/days?year=YYYY, defaulting year to
// America/New_York now.Add(-10s).Year() and returning sorted populated MM-DD keys.
func (a *apiHandler) handleListDays(w http.ResponseWriter, r *http.Request) {
	year, ok := a.parseArchiveYear(r)
	if !ok {
		http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
		return
	}

	days, err := a.store.ListPopulatedDayKeys(r.Context(), year)
	if err != nil {
		a.log.Printf("intapi: list days failed: %v", err)
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return
	}

	writeJSON(w, a.log, submitapi.DaysResponse{Year: year, Days: days})
}

// handleDayEntries serves GET /internal/v1/days/{dayKey}?year=YYYY, returning
// all fixed and weekday-recurring entries (including NSFW) without provenance fields.
func (a *apiHandler) handleDayEntries(w http.ResponseWriter, r *http.Request) {
	dayKey := r.PathValue("dayKey")
	if !helpers.IsValidDayKey(dayKey) {
		http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
		return
	}
	year, ok := a.parseArchiveYear(r)
	if !ok {
		http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
		return
	}

	entries, err := a.store.ListByDayKey(r.Context(), dayKey, year, true)
	if err != nil {
		a.log.Printf("intapi: list day %s failed: %v", dayKey, err)
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return
	}

	items := make([]submitapi.EntryItem, 0, len(entries))
	for _, entry := range entries {
		items = append(items, toEntryItem(entry, a.coverDir))
	}

	writeJSON(w, a.log, submitapi.DayEntriesResponse{Day: dayKey, Year: year, Entries: items})
}

func (a *apiHandler) parseArchiveYear(r *http.Request) (int, bool) {
	raw := strings.TrimSpace(r.URL.Query().Get("year"))
	year := a.now().In(a.location).Add(-rolloverDelay).Year()
	if raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil {
			return 0, false
		}
		year = parsed
	}
	if year < minArchiveYear || year > maxArchiveYear {
		return 0, false
	}

	return year, true
}
