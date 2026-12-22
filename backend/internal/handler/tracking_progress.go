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
	lookups := make(progressLookups)
	for len(candidates) > 0 && len(items) < limit {
		n := min(max(limit-len(items), trackingContinueMinBatch), len(candidates))
		checks := h.hydrateContinueItems(budgetCtx, candidates[:n])
		for i, item := range candidates[:n] {
			if !checks[i].finished && len(items) < limit {
				if checks[i].attempted {
					lookups[item.MediaID] = checks[i].item
				}
				items = append(items, item)
			}
		}
		candidates = candidates[n:]
	}

	h.localizeProgress(r.Context(), items, lookups)
	httputil.JSON(w, http.StatusOK, map[string]any{
		"items": items,
	})
}

type episodeCheck struct {
	attempted, finished bool
	item                catalog.MediaItem
}

// Resolve completed series before applying the page limit. Reuse that same
// lookup to render the visible rows.
func (h *Handler) hydrateContinueItems(ctx context.Context, items []integrations.ProgressItem) []episodeCheck {
	checks := make([]episodeCheck, len(items))
	var g errgroup.Group
	g.SetLimit(savedConcurrency)
	for i, item := range items {
		if !item.Completed || (item.MediaType != string(catalog.TypeSerie) && item.MediaType != string(catalog.TypeAnime)) {
			continue
		}
		g.Go(func() error {
			checks[i].attempted = true
			var seasons []catalog.Season
			if id, ok := catalog.ParseID(item.MediaID); ok && ctx.Err() == nil {
				if detail := h.watchDetail(ctx, id); detail != nil {
					seasons = detail.Seasons
					checks[i].item = displayMetadata(id, detail)
				}
			}
			ns, ne, state := integrations.ResolveNextEpisode(item.MediaType, item.Season, item.Episode, true, seasons)
			items[i].NextSeason, items[i].NextEpisode = ns, ne
			checks[i].finished = state == integrations.NextEpisodeNone
			return nil
		})
	}
	_ = g.Wait()
	return checks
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
		var lookups progressLookups
		if rows[0].Completed && parsed.Type != catalog.TypeMovie {
			detail := h.watchDetail(r.Context(), parsed)
			lookups = progressLookups{parsed.String(): displayMetadata(parsed, detail)}
			var seasons []catalog.Season
			if detail != nil {
				seasons = detail.Seasons
			}
			nextSeason, nextEpisode = integrations.NextEpisodeSuggestion(rows[0].MediaType, rows[0].Season, rows[0].Episode, true, seasons)
		}
		h.localizeProgress(r.Context(), rows, lookups)
		first := rows[0]
		first.NextSeason, first.NextEpisode = nextSeason, nextEpisode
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
	if cached, hit := h.cachedMedia(r.Context(), parsed.String(), mediaType); hit {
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
	var lookups progressLookups
	if len(progressRows) > 0 && parsed.Type != catalog.TypeMovie {
		lookups = progressLookups{parsed.String(): displayMetadata(parsed, detail)}
	}
	h.localizeProgress(r.Context(), progressRows, lookups)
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
