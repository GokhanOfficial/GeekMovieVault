package handler

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"geekmovievault/internal/catalog"
	"geekmovievault/internal/httputil"
	"geekmovievault/internal/integrations"
	"geekmovievault/internal/middleware"
)

type watchRequest struct {
	Action  string `json:"action"`
	Scope   string `json:"scope"`
	Season  *int   `json:"season"` // 0 is the specials; absent is not 0
	Episode int    `json:"episode"`
}

func (req watchRequest) season() int {
	if req.Season == nil {
		return 0
	}
	return *req.Season
}

// special reports a request that names the specials.
func (req watchRequest) special() bool {
	return req.Season != nil && *req.Season == 0 && (req.Scope == "season" || req.Scope == "episode")
}

func (req watchRequest) valid(movie bool) bool {
	if req.Action != "mark" && req.Action != "unmark" || req.season() < 0 || req.Episode < 0 {
		return false
	}
	switch req.Scope {
	case "show":
		return true
	case "season":
		return !movie && req.Season != nil
	case "episode":
		return !movie && req.Season != nil && req.Episode > 0
	case "through":
		// The specials are not part of the run, so nothing is "up to" one.
		return !movie && req.season() > 0 && req.Episode > 0
	}
	return false
}

func (req watchRequest) expand(aired []integrations.EpisodeKey) []integrations.EpisodeKey {
	target := integrations.EpisodeKey{Season: req.season(), Episode: req.Episode}
	var keys []integrations.EpisodeKey
	for _, k := range aired {
		switch {
		case req.Scope == "show",
			req.Scope == "season" && k.Season == req.season(),
			req.Scope == "episode" && k == target,
			req.Scope == "through" && k.Compare(target) <= 0:
			keys = append(keys, k)
		}
	}
	return keys
}

func (h *Handler) watchDetail(ctx context.Context, id catalog.ID) *catalog.Detail {
	if id.Type == catalog.TypeMovie || h.Catalog == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, trackingNextEpisodeCallTimeout)
	defer cancel()
	detail, err := h.Catalog.Detail(ctx, id)
	if err != nil {
		return nil
	}
	return &detail
}

func nextUp(d *catalog.Detail, watched []integrations.WatchedItem, progress []integrations.ProgressItem, now time.Time) *integrations.NextUp {
	if d == nil {
		return nil
	}
	ended := d.Status == "Ended" || d.Status == "Canceled" || d.Status == "Cancelled"
	next := integrations.ResolveNextUp(d.Seasons, watched, progress, ended, now)
	return &next
}

func (h *Handler) UpdateWatched(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	user := middleware.RequireUser(w, r)
	if user == nil {
		return
	}
	if !h.trackingReady(w) {
		return
	}
	id, ok := catalog.ParseID(mediaIDParam(r))
	if !ok {
		httputil.ErrorCode(w, http.StatusBadRequest, httputil.CodeInvalidMediaId, "Invalid media ID")
		return
	}
	var req watchRequest
	if err := httputil.ReadJSONWithWriter(w, r, &req); err != nil {
		httputil.BadRequest(w, r, err)
		return
	}
	movie := id.Type == catalog.TypeMovie
	if !req.valid(movie) {
		httputil.ErrorCode(w, http.StatusBadRequest, httputil.CodeInvalidWatchAction, "Invalid watch action, scope or episode")
		return
	}
	now := time.Now().UTC()
	detail := h.watchDetail(ctx, id)
	var aired []integrations.EpisodeKey
	keys := []integrations.EpisodeKey{{}}
	var metadata catalog.MediaItem
	if movie {
		metadata, _ = h.cachedMedia(ctx, id.String(), string(id.Type))
	} else {
		if detail == nil {
			httputil.ErrorCode(w, http.StatusBadGateway, httputil.CodeCatalogUnavailable, "Catalogue unavailable")
			return
		}
		metadata = detail.MediaItem
		aired, _ = integrations.SplitEpisodes(detail.Seasons, now)
		pool := aired
		if req.special() {
			pool = integrations.AiredSpecials(detail.Seasons, now)
		}
		keys = req.expand(pool)
		if len(keys) == 0 && req.Scope != "show" {
			httputil.JSON(w, http.StatusNotFound, map[string]string{"code": httputil.CodeEpisodeUnavailable, "error": "episode not found or not aired"})
			return
		}
	}
	item := integrations.ListItem{MediaID: id.String(), MediaType: string(id.Type), TMDBID: id.TMDBID, Title: metadata.Title, Poster: metadata.Poster, Year: metadata.Year, VoteAverage: metadata.VoteAverage}
	store := h.TrackingService().Store
	if _, err := store.ChangeWatched(ctx, user.ID, item, keys, aired, req.Action); err != nil {
		httputil.ErrorCode(w, http.StatusInternalServerError, httputil.CodeDatabaseError, "Database error")
		return
	}
	rows, err := store.ListWatched(ctx, user.ID, id.String())
	if err != nil {
		httputil.ErrorCode(w, http.StatusInternalServerError, httputil.CodeDatabaseError, "Database error")
		return
	}
	progress, err := store.GetMediaProgress(ctx, user.ID, id.String())
	if err != nil {
		httputil.ErrorCode(w, http.StatusInternalServerError, httputil.CodeDatabaseError, "Database error")
		return
	}
	httputil.JSON(w, http.StatusOK, map[string]any{"watched_episodes": rows, "next_up": nextUp(detail, rows, progress, now)})
}

// Process the committed changes outside the pull reservation. Never hold a
// SQLite transaction while fetching seasons.
func (h *Handler) reconcilePulledSeries(ctx context.Context, userID int, changed map[string]integrations.ListItem, store *integrations.Store, pool *backgroundPool) {
	for mediaID, item := range changed {
		if ctx.Err() != nil {
			return
		}
		id, ok := catalog.ParseID(mediaID)
		if !ok {
			continue
		}
		if !pool.acquireLookup(ctx) {
			return
		}
		detail := h.watchDetail(ctx, id)
		pool.releaseLookup()
		if detail == nil {
			continue
		}
		aired, _ := integrations.SplitEpisodes(detail.Seasons, time.Now().UTC())
		if detail.Title != "" {
			item.Title = detail.Title
		}
		item.Poster, item.VoteAverage = detail.Poster, detail.VoteAverage
		if detail.Year != "" {
			item.Year = detail.Year
		}
		if err := store.ReconcileSeries(ctx, userID, item, aired); err != nil && ctx.Err() == nil {
			slog.Warn("could not update watched series membership", "user_id", userID, "media_id", mediaID, "err", err)
		}
	}
}
