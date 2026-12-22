package handler

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sync/errgroup"

	"geekmovievault/internal/catalog"
	"geekmovievault/internal/httputil"
	"geekmovievault/internal/integrations"
	"geekmovievault/internal/middleware"
	"geekmovievault/internal/models"
)

// Returns latest in-progress titles (and series/anime ready for their next
// episode) ordered by updated_at DESC. A completed film never appears, and neither
// does a series whose last listed episode is done; the latter is worked out on every
// request, so a show comes back by itself when the catalogue lists a new episode.
func (h *Handler) GetContinueWatching(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserFromContext(r.Context())
	if user == nil {
		httputil.ErrorCode(w, http.StatusUnauthorized, httputil.CodeAuthenticationRequired, "Not authenticated")
		return
	}
	if !h.trackingReady(w) {
		return
	}

	limit := clampInt(parseIntParam(r, "limit", trackingDefaultContinueLimit), 1, trackingMaxContinueLimit, trackingDefaultContinueLimit)

	svc := h.TrackingService()
	candidates, err := svc.Store.ListContinueCandidates(r.Context(), user.ID)
	if err != nil {
		httputil.ErrorCode(w, http.StatusInternalServerError, httputil.CodeDatabaseError, "Database error")
		return
	}

	// The page is filled after finished series are dropped, batch by batch, so the
	// limit counts titles the user can actually continue. One budget covers every
	// batch: whatever it does not reach is "unknown", and an unknown title is kept
	// (see integrations.ResolveNextEpisode).
	budgetCtx, cancel := context.WithTimeout(r.Context(), trackingNextEpisodeBudget)
	defer cancel()

	items := make([]integrations.ProgressItem, 0, limit)
	for len(candidates) > 0 && len(items) < limit {
		n := min(max(limit-len(items), trackingContinueMinBatch), len(candidates))
		finished := h.hydrateContinueItems(budgetCtx, user.ID, candidates[:n])
		for i, item := range candidates[:n] {
			if !finished[i] && len(items) < limit {
				items = append(items, item)
			}
		}
		candidates = candidates[n:]
	}

	httputil.JSON(w, http.StatusOK, map[string]any{
		"items": items,
	})
}

// hydrateContinueItems fills missing artwork and the next episode in place, and
// reports which items are finished: the last thing watched is complete and the
// catalogue lists nothing after it.
func (h *Handler) hydrateContinueItems(ctx context.Context, userID int, items []integrations.ProgressItem) []bool {
	svc := h.TrackingService()
	finished := make([]bool, len(items))

	// Fill any missing title/poster/backdrop from local media_cache without
	// making upstream calls.
	for i := range items {
		if items[i].Title == "" || items[i].Poster == "" || items[i].Backdrop == "" {
			if cached, ok := h.cachedMedia(items[i].MediaID, items[i].MediaType); ok {
				changed := false
				if items[i].Title == "" && cached.Title != "" {
					items[i].Title = cached.Title
					changed = true
				}
				if items[i].Poster == "" && cached.Poster != "" {
					items[i].Poster = cached.Poster
					changed = true
				}
				if items[i].Backdrop == "" && cached.Backdrop != "" {
					items[i].Backdrop = cached.Backdrop
					changed = true
				}
				if changed {
					_ = svc.Store.UpdateProgressArtwork(ctx, userID, items[i].MediaID, items[i].Season, items[i].Episode, items[i].Title, items[i].Poster, items[i].Backdrop)
				}
			}
		}
	}

	// Best-effort artwork hydration + next-episode calculation in a single
	// Catalog.Detail call per item (movies and series alike).
	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(4)
	for i := range items {
		i := i
		needsNext := items[i].Completed && (items[i].MediaType == string(catalog.TypeSerie) || items[i].MediaType == string(catalog.TypeAnime))
		needsArtwork := items[i].Poster == "" || items[i].Backdrop == "" || items[i].Title == ""
		if !needsNext && !needsArtwork {
			continue
		}
		g.Go(func() error {
			var detail catalog.Detail
			var detailOK bool
			if h.Catalog != nil {
				if id, ok := catalog.ParseID(items[i].MediaID); ok {
					callCtx, callCancel := context.WithTimeout(gctx, trackingNextEpisodeCallTimeout)
					d, derr := h.Catalog.Detail(callCtx, id)
					callCancel()
					if derr == nil {
						detail = d
						detailOK = true
						if detail.MediaItem.ID == "" {
							detail.MediaItem.ID = id.String()
						}
						if !detail.MediaItem.Type.Valid() {
							detail.MediaItem.Type = id.Type
						}
					}
				}
			}

			if detailOK {
				if needsArtwork {
					if items[i].Title == "" && detail.Title != "" {
						items[i].Title = detail.Title
					}
					if items[i].Poster == "" && detail.Poster != "" {
						items[i].Poster = detail.Poster
					}
					if items[i].Backdrop == "" && detail.Backdrop != "" {
						items[i].Backdrop = detail.Backdrop
					}
					if detail.Title != "" || detail.Poster != "" || detail.Backdrop != "" {
						_ = svc.Store.UpdateProgressArtwork(gctx, userID, items[i].MediaID, items[i].Season, items[i].Episode, detail.Title, detail.Poster, detail.Backdrop)
						h.cacheMedia(detail.MediaItem)
					}
				}
				if needsNext {
					ns, ne, state := integrations.ResolveNextEpisode(items[i].MediaType, items[i].Season, items[i].Episode, items[i].Completed, detail.Seasons)
					items[i].NextSeason = ns
					items[i].NextEpisode = ne
					finished[i] = state == integrations.NextEpisodeNone
				}
				return nil
			}

			if needsNext {
				ns, ne := integrations.NextEpisodeSuggestion(items[i].MediaType, items[i].Season, items[i].Episode, items[i].Completed, nil)
				items[i].NextSeason = ns
				items[i].NextEpisode = ne
			}
			return nil
		})
	}
	_ = g.Wait()
	return finished
}

// GetMediaProgress handles GET /api/user/progress/{mediaID}.
// Returns all episode/movie progress rows for one title, plus the latest row
// and a next-episode suggestion when applicable.
func (h *Handler) GetMediaProgress(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserFromContext(r.Context())
	if user == nil {
		httputil.ErrorCode(w, http.StatusUnauthorized, httputil.CodeAuthenticationRequired, "Not authenticated")
		return
	}
	if !h.trackingReady(w) {
		return
	}

	parsed, ok := catalog.ParseID(mediaIDParam(r))
	if !ok {
		httputil.ErrorCode(w, http.StatusBadRequest, httputil.CodeInvalidMediaId, "Invalid media ID")
		return
	}

	svc := h.TrackingService()
	rows, err := svc.Store.GetMediaProgress(r.Context(), user.ID, parsed.String())
	if err != nil {
		httputil.ErrorCode(w, http.StatusInternalServerError, httputil.CodeDatabaseError, "Database error")
		return
	}

	var latest *integrations.ProgressItem
	var nextSeason, nextEpisode *int
	if len(rows) > 0 {
		first := rows[0]
		if first.Completed && (first.MediaType == string(catalog.TypeSerie) || first.MediaType == string(catalog.TypeAnime)) {
			nextSeason, nextEpisode = h.resolveNextEpisode(r.Context(), first)
			first.NextSeason = nextSeason
			first.NextEpisode = nextEpisode
		}
		latest = &first
	}

	httputil.JSON(w, http.StatusOK, map[string]any{
		"media_id":     parsed.String(),
		"items":        rows,
		"latest":       latest,
		"next_season":  nextSeason,
		"next_episode": nextEpisode,
	})
}

// UpsertProgress handles PUT /api/user/progress.
// Saves playback position, auto-completes at >= 90%, adds completed movies to
// the user's watched list, and asynchronously mirrors to enabled Trakt/SIMKL.
func (h *Handler) UpsertProgress(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserFromContext(r.Context())
	if user == nil {
		httputil.ErrorCode(w, http.StatusUnauthorized, httputil.CodeAuthenticationRequired, "Not authenticated")
		return
	}
	if !h.trackingReady(w) {
		return
	}

	var req struct {
		MediaID         string  `json:"media_id"`
		MediaType       string  `json:"media_type"`
		Season          int     `json:"season"`
		Episode         int     `json:"episode"`
		PositionSeconds float64 `json:"position_seconds"`
		DurationSeconds float64 `json:"duration_seconds"`
		Completed       bool    `json:"completed"`
		Title           string  `json:"title"`
		Poster          string  `json:"poster"`
		Backdrop        string  `json:"backdrop"`
		SourceProvider  string  `json:"source_provider"`
		SourceQuality   string  `json:"source_quality"`
		SourceLang      string  `json:"source_lang"`
	}
	if err := httputil.ReadJSONWithWriter(w, r, &req); err != nil {
		httputil.BadRequest(w, r, err)
		return
	}

	parsed, ok := catalog.ParseID(strings.TrimSpace(req.MediaID))
	if !ok {
		httputil.ErrorCode(w, http.StatusBadRequest, httputil.CodeInvalidMediaId, "media_id must be a canonical catalogue id such as tmdb:movie:603")
		return
	}

	mediaType := strings.TrimSpace(req.MediaType)
	if mediaType == "" {
		mediaType = string(parsed.Type)
	} else {
		var valid bool
		mediaType, valid = parseMediaType(mediaType)
		if !valid || mediaType == "" {
			httputil.ErrorCode(w, http.StatusBadRequest, httputil.CodeInvalidMediaType, "media_type must be movie, serie or anime")
			return
		}
	}

	if req.Season < 0 || req.Episode < 0 || req.PositionSeconds < 0 || req.DurationSeconds < 0 {
		httputil.ErrorCode(w, http.StatusBadRequest, httputil.CodeNegativeProgress, "season, episode, position_seconds, and duration_seconds must be non-negative")
		return
	}

	title := strings.TrimSpace(req.Title)
	poster := models.SecureImageURL(req.Poster)
	backdrop := models.SecureImageURL(req.Backdrop)
	var cachedYear string
	var cachedVote float64
	if cached, hit := h.cachedMedia(parsed.String(), mediaType); hit {
		if title == "" {
			title = cached.Title
		}
		if poster == "" {
			poster = cached.Poster
		}
		if backdrop == "" {
			backdrop = cached.Backdrop
		}
		cachedYear = cached.Year
		cachedVote = cached.VoteAverage
	}

	completed := req.Completed || integrations.ShouldMarkCompleted(req.PositionSeconds, req.DurationSeconds)

	svc := h.TrackingService()
	var aired []integrations.EpisodeKey
	if completed {
		if detail := h.watchDetail(r.Context(), parsed); detail != nil {
			aired, _ = integrations.SplitEpisodes(detail.Seasons, time.Now())
		}
	}
	saved, err := svc.Store.UpsertProgressWithCatalog(r.Context(), integrations.ProgressItem{
		UserID:          user.ID,
		MediaID:         parsed.String(),
		MediaType:       mediaType,
		Season:          req.Season,
		Episode:         req.Episode,
		PositionSeconds: req.PositionSeconds,
		DurationSeconds: req.DurationSeconds,
		Completed:       completed,
		Title:           title,
		Poster:          poster,
		Backdrop:        backdrop,
		SourceProvider:  req.SourceProvider,
		SourceQuality:   req.SourceQuality,
		SourceLang:      req.SourceLang,
	}, integrations.ListItem{TMDBID: parsed.TMDBID, Year: cachedYear, VoteAverage: cachedVote}, aired)
	if err != nil {
		httputil.ErrorCode(w, http.StatusInternalServerError, httputil.CodeDatabaseError, "Database error")
		return
	}

	httputil.JSON(w, http.StatusOK, map[string]any{
		"item": saved,
	})
}

// DeleteProgress handles DELETE /api/user/progress/{mediaID} (optional ?season=&episode=).
func (h *Handler) DeleteProgress(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserFromContext(r.Context())
	if user == nil {
		httputil.ErrorCode(w, http.StatusUnauthorized, httputil.CodeAuthenticationRequired, "Not authenticated")
		return
	}
	if !h.trackingReady(w) {
		return
	}

	rawID := mediaIDParam(r)
	if rawID == "" || len(rawID) > catalog.MaxIDLength {
		httputil.ErrorCode(w, http.StatusBadRequest, httputil.CodeInvalidMediaId, "Invalid media ID")
		return
	}
	mediaID := rawID
	if !catalog.IsLegacy(rawID) {
		parsed, ok := catalog.ParseID(rawID)
		if !ok {
			httputil.ErrorCode(w, http.StatusBadRequest, httputil.CodeInvalidMediaId, "Invalid media ID")
			return
		}
		mediaID = parsed.String()
	}

	var seasonPtr, episodePtr *int
	if sRaw := strings.TrimSpace(r.URL.Query().Get("season")); sRaw != "" {
		s, err := strconv.Atoi(sRaw)
		if err != nil || s < 0 {
			httputil.ErrorCode(w, http.StatusBadRequest, httputil.CodeInvalidSeason, "Invalid season parameter")
			return
		}
		seasonPtr = &s
	}
	if eRaw := strings.TrimSpace(r.URL.Query().Get("episode")); eRaw != "" {
		e, err := strconv.Atoi(eRaw)
		if err != nil || e < 0 {
			httputil.ErrorCode(w, http.StatusBadRequest, httputil.CodeInvalidEpisode, "Invalid episode parameter")
			return
		}
		episodePtr = &e
	}

	svc := h.TrackingService()
	deleted, err := svc.Store.DeleteProgress(r.Context(), user.ID, mediaID, seasonPtr, episodePtr)
	if err != nil {
		httputil.ErrorCode(w, http.StatusInternalServerError, httputil.CodeDatabaseError, "Database error")
		return
	}

	httputil.JSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"deleted": deleted,
	})
}

// GetMediaTrackingStatus handles GET /api/user/media/{mediaID}/status.
// Fast single-call summary for MediaDetailPage.
func (h *Handler) GetMediaTrackingStatus(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserFromContext(r.Context())
	if user == nil {
		httputil.ErrorCode(w, http.StatusUnauthorized, httputil.CodeAuthenticationRequired, "Not authenticated")
		return
	}
	if !h.trackingReady(w) {
		return
	}

	parsed, ok := catalog.ParseID(mediaIDParam(r))
	if !ok {
		httputil.ErrorCode(w, http.StatusBadRequest, httputil.CodeInvalidMediaId, "Invalid media ID")
		return
	}

	svc := h.TrackingService()
	inWatchlist, isWatched, collectionIDs, err := svc.Store.GetMediaListMembership(r.Context(), user.ID, parsed.String())
	if err != nil {
		httputil.ErrorCode(w, http.StatusInternalServerError, httputil.CodeDatabaseError, "Database error")
		return
	}
	progressRows, err := svc.Store.GetMediaProgress(r.Context(), user.ID, parsed.String())
	if err != nil {
		httputil.ErrorCode(w, http.StatusInternalServerError, httputil.CodeDatabaseError, "Database error")
		return
	}

	watched, err := svc.Store.ListWatched(r.Context(), user.ID, parsed.String())
	if err != nil {
		httputil.ErrorCode(w, http.StatusInternalServerError, httputil.CodeDatabaseError, "Database error")
		return
	}
	detail := h.watchDetail(r.Context(), parsed)
	next := nextUp(detail, watched, progressRows, time.Now())
	var latest *integrations.ProgressItem
	if len(progressRows) > 0 {
		first := progressRows[0]
		if first.Completed && (first.MediaType == string(catalog.TypeSerie) || first.MediaType == string(catalog.TypeAnime)) {
			var seasons []catalog.Season
			if detail != nil {
				seasons = detail.Seasons
			}
			ns, ne := integrations.NextEpisodeSuggestion(first.MediaType, first.Season, first.Episode, first.Completed, seasons)
			if next != nil && (next.Reason == "next" || next.Reason == "resume") {
				ns, ne = &next.Season, &next.Episode
			}
			first.NextSeason = ns
			first.NextEpisode = ne
		}
		latest = &first
	}

	httputil.JSON(w, http.StatusOK, map[string]any{
		"watched_episodes": watched,
		"next_up":          next,
		"media_id":         parsed.String(),
		"in_watchlist":     inWatchlist,
		"is_watched":       isWatched,
		"collection_ids":   collectionIDs,
		"progress":         progressRows,
		"latest_progress":  latest,
	})
}

// resolveNextEpisode looks up seasons from h.Catalog best-effort and delegates
// to integrations.NextEpisodeSuggestion. Falls back to episode+1 on any error.
func (h *Handler) resolveNextEpisode(ctx context.Context, item integrations.ProgressItem) (*int, *int) {
	if !item.Completed || (item.MediaType != string(catalog.TypeSerie) && item.MediaType != string(catalog.TypeAnime)) {
		return nil, nil
	}
	var seasons []catalog.Season
	if h != nil && h.Catalog != nil {
		if id, ok := catalog.ParseID(item.MediaID); ok {
			callCtx, cancel := context.WithTimeout(ctx, trackingNextEpisodeCallTimeout)
			detail, err := h.Catalog.Detail(callCtx, id)
			cancel()
			if err == nil {
				seasons = detail.Seasons
			}
		}
	}
	return integrations.NextEpisodeSuggestion(item.MediaType, item.Season, item.Episode, item.Completed, seasons)
}
