package intapi

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/flantig/AniDay2/internal/anilist"
)

// handleEntryCover serves GET /internal/v1/entries/{entryID}/cover strictly
// from local <coverDir>/entry-{entryID}.img with zero remote fetching.
func (a *apiHandler) handleEntryCover(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("entryID"), 10, 64)
	if err != nil || id <= 0 {
		http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
		return
	}
	if a.coverDir == "" || !serveLocalCoverFile(w, r, filepath.Join(a.coverDir, fmt.Sprintf("entry-%d.img", id))) {
		http.Error(w, http.StatusText(http.StatusNotFound), http.StatusNotFound)
	}
}

// handleAniListCover serves GET /internal/v1/anilist/cover/{anilistID} from
// <coverDir>/<id>.img first. On miss, consults anilist_cache (id:<id>) and only
// queries AniList.LookupByID if entries references id, preventing unauthenticated
// probing of arbitrary IDs. Validates s4.anilist.co / *.anilist.co HTTPS URLs,
// magic bytes, and 1 MiB ceiling before atomic disk caching.
func (a *apiHandler) handleAniListCover(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("anilistID"))
	if err != nil || id <= 0 {
		http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
		return
	}

	diskPath := ""
	if a.coverDir != "" {
		diskPath = filepath.Join(a.coverDir, fmt.Sprintf("%d.img", id))
		if serveLocalCoverFile(w, r, diskPath) {
			return
		}
	}

	coverURL, status := a.resolveCoverURL(r.Context(), id)
	if status != http.StatusOK {
		http.Error(w, http.StatusText(status), status)
		return
	}
	if !isAllowedCoverURL(coverURL) {
		http.Error(w, http.StatusText(http.StatusNotFound), http.StatusNotFound)
		return
	}

	data, ct, status := a.fetchCoverBytes(r.Context(), coverURL)
	if status != http.StatusOK {
		http.Error(w, http.StatusText(status), status)
		return
	}
	if diskPath != "" {
		if err := writeCoverAtomic(diskPath, data); err != nil {
			a.log.Printf("intapi: cache cover %d failed: %v", id, err)
		}
	}

	serveCoverBytes(w, r, data, ct)
}

func (a *apiHandler) resolveCoverURL(ctx context.Context, id int) (string, int) {
	key := fmt.Sprintf("id:%d", id)
	cached, hit, err := a.store.GetAniListCache(ctx, key)
	if err != nil {
		a.log.Printf("intapi: get anilist cache %s failed: %v", key, err)
		return "", http.StatusInternalServerError
	}
	if hit && cached != nil && strings.TrimSpace(cached.CoverURL) != "" {
		return strings.TrimSpace(cached.CoverURL), http.StatusOK
	}

	hasEntry, err := a.store.HasEntryWithAniListID(ctx, id)
	if err != nil {
		a.log.Printf("intapi: check entry anilist_id %d failed: %v", id, err)
		return "", http.StatusInternalServerError
	}
	if !hasEntry || a.anilist == nil {
		return "", http.StatusNotFound
	}
	if hit {
		_ = a.store.DeleteAniListCache(ctx, key)
	}

	media, err := a.anilist.LookupByID(ctx, id)
	if err != nil {
		a.log.Printf("intapi: lookup cover id %d failed: %v", id, err)
		return "", http.StatusBadGateway
	}
	if media == nil || strings.TrimSpace(media.CoverURL) == "" {
		return "", http.StatusNotFound
	}

	return strings.TrimSpace(media.CoverURL), http.StatusOK
}

func (a *apiHandler) fetchCoverBytes(ctx context.Context, coverURL string) ([]byte, string, int) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, coverURL, nil)
	if err != nil {
		return nil, "", http.StatusNotFound
	}
	req.Header.Set("User-Agent", anilist.DefaultUserAgent)

	resp, err := a.coverHTTP.Do(req)
	if err != nil {
		a.log.Printf("intapi: fetch cover %q failed: %v", coverURL, err)
		return nil, "", http.StatusBadGateway
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return nil, "", http.StatusNotFound
	}
	if resp.StatusCode != http.StatusOK {
		return nil, "", http.StatusBadGateway
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxCoverBytes))
	if err != nil {
		return nil, "", http.StatusBadGateway
	}
	ct, ok := detectCoverContentType(data)
	if !ok {
		return nil, "", http.StatusBadGateway
	}

	return data, ct, http.StatusOK
}
