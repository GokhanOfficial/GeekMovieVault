package handler

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/errgroup"

	"geekmovievault/internal/catalog"
	"geekmovievault/internal/httputil"
	"geekmovievault/internal/middleware"
	"geekmovievault/internal/models"
)

const (
	// favoritesBudget bounds the whole favourites assembly. A favourite whose
	// catalogue lookup misses is rendered from the persistent media cache (or as a
	// bare placeholder) instead of blocking the page.
	favoritesBudget = 5 * time.Second
	// favoritesDetailConcurrency caps simultaneous catalogue detail lookups.
	favoritesDetailConcurrency = 4
	// favoritesListLimit caps the number of favourites one request enriches.
	favoritesListLimit = 100
)

// unresolvedFavoriteTitle is what an unresolvable favourite is called on screen.
//
// Two kinds of row land here: a `legacy:` id migrated from the old panel (see
// migration 005 — the integer it replaced has no TMDB counterpart) and a row whose
// catalogue lookup failed inside the budget. Neither has a title of its own, and a
// tile that says "Media #42" invents a title the user never saved; this says what
// actually happened.
const unresolvedFavoriteTitle = "Bu öğe artık kullanılamıyor"

// FavoriteDetailOut is one row of GET /api/favorites.
type FavoriteDetailOut struct {
	models.Favorite

	Item   catalog.MediaItem  `json:"item"`
	Genres []catalog.GenreRef `json:"genres"`
	// Resolved reports whether item data was found in the catalogue or in the
	// cache. False rows are still returned so the grid keeps its layout.
	Resolved bool `json:"resolved"`
}

// FavoritesOut is the response of GET /api/favorites.
type FavoritesOut struct {
	Items  []FavoriteDetailOut `json:"items"`
	Counts map[string]int      `json:"counts"`
	Total  int                 `json:"total"`
	// Counted is the number of favourites actually included in Counts; it can be
	// lower than Total when the list was truncated by ?limit=.
	Counted   int    `json:"counted"`
	Sort      string `json:"sort"`
	Type      string `json:"type"`
	Upstream  int    `json:"upstream_calls"`
	Unresolve int    `json:"unresolved"`
	Degraded  bool   `json:"degraded"`
}

// ListFavorites handles GET /api/favorites
//
// The previous version returned only id/user_id/media_id/media_type/created_at,
// so the client had to call getMediaDetail() once per favourite — 20 favourites
// meant 20 upstream requests, each returning every season, every episode and
// every video source, purely to print a poster and a title. The detail is now
// enriched server-side, reusing the same cached catalogue call.
func (h *Handler) ListFavorites(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserFromContext(r.Context())
	if user == nil {
		httputil.ErrorCode(w, http.StatusUnauthorized, httputil.CodeAuthenticationRequired, "Not authenticated")
		return
	}

	// Backward compatibility escape hatch: an old client that still expects a
	// bare JSON array can ask for it explicitly. The default is the enriched
	// object, which is what removes the N+1.
	if r.URL.Query().Get("legacy") == "1" {
		h.listFavoritesLegacy(w, user)
		return
	}

	sortKey := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("sort")))
	if sortKey == "" {
		sortKey = "created_at"
	}
	switch sortKey {
	case "created_at", "title", "year", "rating":
	default:
		httputil.ErrorCode(w, http.StatusBadRequest, httputil.CodeInvalidFavoritesSort, "Invalid sort (created_at|title|year|rating)")
		return
	}

	mediaType, ok := parseMediaType(r.URL.Query().Get("type"))
	if !ok {
		httputil.ErrorCode(w, http.StatusBadRequest, httputil.CodeInvalidMediaType, "Invalid type (movie|serie|anime)")
		return
	}

	limit := clampInt(parseIntParam(r, "limit", favoritesListLimit), 1, favoritesListLimit, favoritesListLimit)

	var favorites []models.Favorite
	query := "SELECT id, user_id, media_id, media_type, created_at FROM favorites WHERE user_id = ?"
	args := []any{user.ID}
	if mediaType != "" {
		query += " AND media_type = ?"
		args = append(args, mediaType)
	}
	query += " ORDER BY created_at DESC LIMIT ?"
	args = append(args, limit)

	if err := h.DB.Select(&favorites, query, args...); err != nil {
		httputil.ErrorCode(w, http.StatusInternalServerError, httputil.CodeDatabaseError, "Database error")
		return
	}
	if favorites == nil {
		favorites = []models.Favorite{}
	}

	ctx, cancel := context.WithTimeout(r.Context(), favoritesBudget)
	defer cancel()

	items, upstreamCalls := h.enrichFavorites(ctx, favorites)
	h.adoptLegacyFavorites(items)
	sortFavoriteItems(items, sortKey)

	counts := make(map[string]int)
	for _, it := range items {
		for _, ref := range it.Genres {
			counts[ref.Key]++
		}
	}

	unresolved := 0
	for _, it := range items {
		if !it.Resolved {
			unresolved++
		}
	}

	httputil.JSON(w, http.StatusOK, FavoritesOut{
		Items:     items,
		Counts:    counts,
		Total:     len(items),
		Counted:   len(items),
		Sort:      sortKey,
		Type:      mediaType,
		Upstream:  upstreamCalls,
		Unresolve: unresolved,
		Degraded:  unresolved > 0,
	})
}

// listFavoritesLegacy serves the pre-enrichment array shape.
func (h *Handler) listFavoritesLegacy(w http.ResponseWriter, user *models.User) {
	var favorites []models.Favorite
	if err := h.DB.Select(&favorites,
		"SELECT id, user_id, media_id, media_type, created_at FROM favorites WHERE user_id = ? ORDER BY created_at DESC",
		user.ID); err != nil {
		httputil.ErrorCode(w, http.StatusInternalServerError, httputil.CodeDatabaseError, "Database error")
		return
	}
	if favorites == nil {
		favorites = []models.Favorite{}
	}
	httputil.JSON(w, http.StatusOK, favorites)
}

// enrichFavorites resolves display metadata for each favourite in parallel.
//
// Resolution order per item: persistent media cache first (no upstream), then the
// catalogue detail call (which itself is memoised in the client's LRU and shared
// with any concurrent viewer of the same title).
//
// A `legacy:` row is answered from the database alone. There is no TMDB id behind
// it, so ParseID rejects it before any request is made — the alternative is to
// spend an upstream call proving what the prefix already says.
func (h *Handler) enrichFavorites(ctx context.Context, favorites []models.Favorite) ([]FavoriteDetailOut, int) {
	items := make([]FavoriteDetailOut, len(favorites))
	var upstreamCalls int
	var mu sync.Mutex

	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(favoritesDetailConcurrency)
	for i := range favorites {
		i := i
		fav := favorites[i]
		g.Go(func() error {
			if cached, hit := h.cachedMedia(fav.MediaID, fav.MediaType); hit {
				items[i] = buildFavoriteDetail(fav, cached, true)
				return nil
			}

			id, ok := catalog.ParseID(fav.MediaID)
			if !ok || h.Catalog == nil {
				items[i] = buildFavoriteDetail(fav, catalog.MediaItem{}, false)
				return nil
			}

			mu.Lock()
			upstreamCalls++
			mu.Unlock()

			detail, err := h.Catalog.Detail(gctx, id)
			if err != nil {
				// Unresolved rows are still returned so the grid keeps its layout.
				slog.Debug("favorite detail unresolved",
					"media_id", fav.MediaID, "media_type", fav.MediaType, "err", err)
				items[i] = buildFavoriteDetail(fav, catalog.MediaItem{}, false)
				return nil
			}

			item := detail.MediaItem
			// Enqueued, not written: this runs inside the errgroup, so a synchronous
			// upsert here meant up to favoritesListLimit serialised SQLite writes on
			// the request's critical path — the exact path that produced SQLITE_BUSY
			// and, because the failure was logged at Debug level, a silently empty
			// cache and a grid of placeholders.
			h.cacheMedia(item)
			items[i] = buildFavoriteDetail(fav, item, true)
			return nil
		})
	}
	_ = g.Wait()

	mu.Lock()
	calls := upstreamCalls
	mu.Unlock()
	return items, calls
}

// buildFavoriteDetail assembles one row. An empty item means the metadata could
// not be resolved; the row keeps its stored id and type and gets the explanatory
// title, so the client can still offer "remove" on it.
func buildFavoriteDetail(fav models.Favorite, item catalog.MediaItem, resolved bool) FavoriteDetailOut {
	if item.ID == "" {
		item = catalog.MediaItem{
			ID:    fav.MediaID,
			Type:  catalog.MediaType(fav.MediaType),
			Title: unresolvedFavoriteTitle,
		}
	}
	genres := item.Genres
	if genres == nil {
		genres = []catalog.GenreRef{}
	}
	return FavoriteDetailOut{
		Favorite: fav,
		Item:     item,
		Genres:   genres,
		Resolved: resolved,
	}
}

func sortFavoriteItems(items []FavoriteDetailOut, key string) {
	switch key {
	case "title":
		sort.SliceStable(items, func(i, j int) bool {
			return strings.ToLower(items[i].Item.Title) < strings.ToLower(items[j].Item.Title)
		})
	case "year":
		sort.SliceStable(items, func(i, j int) bool {
			return yearInt(items[i].Item.Year) > yearInt(items[j].Item.Year)
		})
	case "rating":
		sort.SliceStable(items, func(i, j int) bool {
			return items[i].Item.VoteAverage > items[j].Item.VoteAverage
		})
	default: // created_at
		// Already ordered by the query; keep the sort stable for the other cases.
	}
}

// mediaIDParam reads the {mediaID} path segment, or "" when it is not decodable.
//
// chi matches on the escaped path when there is one, so an id whose colon was sent
// as %3A arrives undecoded. The tracking client sends exactly that
// (encodeURIComponent); nginx decodes it on the way in, but nothing does when the
// server is reached directly or through the dev proxy.
func mediaIDParam(r *http.Request) string {
	id, err := url.PathUnescape(r.PathValue("mediaID"))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(id)
}

// favoriteTarget parses the {mediaID}/{mediaType} pair shared by the single-row
// favourite routes.
//
// It is deliberately one helper for all four handlers: the four used to carry four
// copies of `strconv.Atoi` and the messages had already started to drift.
//
// allowLegacy separates removal from the rest. A migrated `legacy:` row can never
// be added or looked up again — there is no catalogue title behind it — but the
// user must still be able to delete it, and refusing would strand the row in the
// grid forever.
func (h *Handler) favoriteTarget(w http.ResponseWriter, r *http.Request, allowLegacy bool) (string, string, bool) {
	mediaID := mediaIDParam(r)
	if mediaID == "" || len(mediaID) > catalog.MaxIDLength {
		httputil.ErrorCode(w, http.StatusBadRequest, httputil.CodeInvalidMediaId, "Invalid media ID")
		return "", "", false
	}
	mediaType, ok := parseMediaType(r.PathValue("mediaType"))
	if !ok || mediaType == "" {
		httputil.ErrorCode(w, http.StatusBadRequest, httputil.CodeInvalidMediaType, "Invalid media type")
		return "", "", false
	}

	if catalog.IsLegacy(mediaID) {
		if allowLegacy {
			return mediaID, mediaType, true
		}
		httputil.ErrorCode(w, http.StatusGone, httputil.CodeLegacyMediaUnavailable, "Bu öğe eski sağlayıcıya ait ve artık çözümlenemiyor")
		return "", "", false
	}
	if _, ok := catalog.ParseID(mediaID); !ok {
		httputil.ErrorCode(w, http.StatusBadRequest, httputil.CodeInvalidMediaId, "Invalid media ID")
		return "", "", false
	}
	return mediaID, mediaType, true
}

// GetFavorite handles GET /api/favorites/{mediaID}/{mediaType}
//
// Used by the detail page to initialise its heart button; the previous detail
// payload had no is_favorite at all, so the button always started as "add".
func (h *Handler) GetFavorite(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserFromContext(r.Context())
	if user == nil {
		httputil.ErrorCode(w, http.StatusUnauthorized, httputil.CodeAuthenticationRequired, "Not authenticated")
		return
	}

	mediaID, mediaType, ok := h.favoriteTarget(w, r, false)
	if !ok {
		return
	}

	var fav models.Favorite
	err := h.DB.Get(&fav,
		"SELECT id, user_id, media_id, media_type, created_at FROM favorites WHERE user_id = ? AND media_id = ? AND media_type = ?",
		user.ID, mediaID, mediaType)
	if err != nil {
		if isNoRows(err) {
			httputil.ErrorCode(w, http.StatusNotFound, httputil.CodeFavoriteNotFound, "Favorite not found")
			return
		}
		httputil.ErrorCode(w, http.StatusInternalServerError, httputil.CodeDatabaseError, "Database error")
		return
	}

	httputil.JSON(w, http.StatusOK, map[string]any{
		"is_favorite": true,
		"favorite":    fav,
		"item":        h.resolveFavoriteItem(r.Context(), mediaID, mediaType),
	})
}

// PutFavorite handles PUT /api/favorites/{mediaID}/{mediaType}
//
// Idempotent upsert. The POST endpoint answered 409 for a duplicate, which the
// clients had to swallow; the PUT form is idempotent and reports whether the row
// was created or already existed.
func (h *Handler) PutFavorite(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserFromContext(r.Context())
	if user == nil {
		httputil.ErrorCode(w, http.StatusUnauthorized, httputil.CodeAuthenticationRequired, "Not authenticated")
		return
	}

	mediaID, mediaType, ok := h.favoriteTarget(w, r, false)
	if !ok {
		return
	}

	// Single statement upsert — see AddFavorite for why the count-then-insert
	// pattern was replaced.
	result, err := h.DB.Exec(`
		INSERT INTO favorites (user_id, media_id, media_type) VALUES (?, ?, ?)
		ON CONFLICT (user_id, media_id, media_type) DO NOTHING`,
		user.ID, mediaID, mediaType)
	if err != nil {
		httputil.ErrorCode(w, http.StatusInternalServerError, httputil.CodeDatabaseError, "Database error")
		return
	}

	rows, err := result.RowsAffected()
	if err != nil {
		httputil.ErrorCode(w, http.StatusInternalServerError, httputil.CodeDatabaseError, "Database error")
		return
	}

	// Refresh the cached metadata while we are here, so the favourites grid does
	// not have to fetch it later. Bounded by the background pool, because this is
	// an upstream call started by a write: unbounded, it is a way to make a script
	// spend somebody else's API quota from one session.
	h.warmFavoriteItem(mediaID, mediaType)

	httputil.JSON(w, http.StatusOK, map[string]any{
		"is_favorite": true,
		"created":     rows > 0,
		"user_id":     user.ID,
		"media_id":    mediaID,
		"media_type":  mediaType,
	})
}

// AddFavorite handles POST /api/favorites
func (h *Handler) AddFavorite(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserFromContext(r.Context())
	if user == nil {
		httputil.ErrorCode(w, http.StatusUnauthorized, httputil.CodeAuthenticationRequired, "Not authenticated")
		return
	}

	var req struct {
		MediaID   string `json:"media_id"`
		MediaType string `json:"media_type"`
	}
	// httputil.BadRequest, like the login handlers: a hardcoded 400 collapsed
	// every reason into one answer, so a 2 MB body read as "your JSON is broken"
	// (413) and a form post as the same thing (415). A client cannot tell "shrink
	// your payload" from "fix your JSON" that way, and the two have completely
	// different fixes.
	if err := httputil.ReadJSONWithWriter(w, r, &req); err != nil {
		httputil.BadRequest(w, r, err)
		return
	}
	mediaID, ok := canonicalFavoriteID(req.MediaID)
	if !ok {
		httputil.ErrorCode(w, http.StatusBadRequest, httputil.CodeInvalidMediaId, "media_id must be a catalogue id such as tmdb:movie:603")
		return
	}
	mediaType, ok := parseMediaType(req.MediaType)
	if !ok || mediaType == "" {
		httputil.ErrorCode(w, http.StatusBadRequest, httputil.CodeInvalidMediaType, "media_type must be movie, serie or anime")
		return
	}

	// TOCTOU fix.
	//
	// The old code did SELECT COUNT(*) and then INSERT. Two concurrent requests
	// (double click, two tabs) both saw 0, both inserted, and the loser got a
	// raw UNIQUE-constraint violation surfaced as HTTP 500. Doing it in one
	// statement makes the database arbitrate, and the UNIQUE constraint declared
	// in 001_initial.sql becomes the single source of truth. The error from
	// h.DB.Get was also never checked.
	result, err := h.DB.Exec(`
		INSERT INTO favorites (user_id, media_id, media_type) VALUES (?, ?, ?)
		ON CONFLICT (user_id, media_id, media_type) DO NOTHING`,
		user.ID, mediaID, mediaType)
	if err != nil {
		httputil.ErrorCode(w, http.StatusInternalServerError, httputil.CodeDatabaseError, "Database error")
		return
	}

	rows, err := result.RowsAffected()
	if err != nil {
		httputil.ErrorCode(w, http.StatusInternalServerError, httputil.CodeDatabaseError, "Database error")
		return
	}
	if rows == 0 {
		httputil.ErrorCode(w, http.StatusConflict, httputil.CodeAlreadyFavorite, "Already in favorites")
		return
	}

	id, _ := result.LastInsertId()
	h.warmFavoriteItem(mediaID, mediaType)

	httputil.JSON(w, http.StatusOK, map[string]any{
		"id":         id,
		"user_id":    user.ID,
		"media_id":   mediaID,
		"media_type": mediaType,
	})
}

// RemoveFavorite handles DELETE /api/favorites/{mediaID}/{mediaType}
func (h *Handler) RemoveFavorite(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserFromContext(r.Context())
	if user == nil {
		httputil.ErrorCode(w, http.StatusUnauthorized, httputil.CodeAuthenticationRequired, "Not authenticated")
		return
	}

	// Legacy ids are removable: they are the rows the user most wants to clear.
	mediaID, mediaType, ok := h.favoriteTarget(w, r, true)
	if !ok {
		return
	}

	result, err := h.DB.Exec(
		"DELETE FROM favorites WHERE user_id = ? AND media_id = ? AND media_type = ?",
		user.ID, mediaID, mediaType)
	if err != nil {
		httputil.ErrorCode(w, http.StatusInternalServerError, httputil.CodeDatabaseError, "Database error")
		return
	}

	// The DELETE itself succeeded, so the error that matters is the one from
	// asking how many rows it touched. That error used to be discarded, leaving
	// rows at its zero value: a successful delete answered 404 "Favorite not
	// found" while the row was in fact gone. Anything else is a server fault and
	// has to say so, because the client's next action differs per case — retry on
	// a 5xx, but not on a 404.
	rows, err := result.RowsAffected()
	if err != nil {
		slog.Error("favorites: could not read the delete result",
			"user_id", user.ID, "media_id", mediaID, "media_type", mediaType, "err", err)
		httputil.ErrorCode(w, http.StatusInternalServerError, httputil.CodeDatabaseError, "Database error")
		return
	}
	if rows == 0 {
		httputil.ErrorCode(w, http.StatusNotFound, httputil.CodeFavoriteNotFound, "Favorite not found")
		return
	}

	httputil.JSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// --- helpers ---

// canonicalFavoriteID accepts an id from a write request and returns the spelling
// that will be stored.
//
// It round-trips through ParseID/String on purpose. The stored form is what the
// UNIQUE (user_id, media_id, media_type) constraint deduplicates on, so a client
// that sends a second spelling of the same title must be folded onto the first
// rather than creating a second row that is_favorite (computed from the
// catalogue's canonical id) would never light up on.
func canonicalFavoriteID(raw string) (string, bool) {
	id, ok := catalog.ParseID(strings.TrimSpace(raw))
	if !ok {
		return "", false
	}
	return id.String(), true
}

// resolveFavoriteItem returns display metadata for a single favourite.
//
// Unlike enrichFavorites this one is on the request path, so it is bounded by
// upstreamCallBudget and answers the unresolved shape on any failure: the heart
// button has already been decided by the database row at this point, and a
// catalogue timeout must not turn a successful favourite lookup into an error.
func (h *Handler) resolveFavoriteItem(ctx context.Context, mediaID, mediaType string) catalog.MediaItem {
	if cached, hit := h.cachedMedia(mediaID, mediaType); hit {
		return cached
	}
	id, ok := catalog.ParseID(mediaID)
	if !ok || h.Catalog == nil {
		return catalog.MediaItem{
			ID:    mediaID,
			Type:  catalog.MediaType(mediaType),
			Title: unresolvedFavoriteTitle,
		}
	}
	callCtx, cancel := context.WithTimeout(ctx, upstreamCallBudget)
	defer cancel()
	detail, err := h.Catalog.Detail(callCtx, id)
	if err != nil {
		return catalog.MediaItem{
			ID:    mediaID,
			Type:  catalog.MediaType(mediaType),
			Title: unresolvedFavoriteTitle,
		}
	}
	h.cacheMedia(detail.MediaItem)
	return detail.MediaItem
}

// refreshFavoriteItem warms the metadata cache in the background so the next
// favourites render needs no upstream call at all.
//
// ctx is the caller's bounded context, not a fresh one: this runs on a background
// worker (see warmFavoriteItem) whose deadline exists precisely so a stalled
// upstream cannot pin the worker. A nil ctx would be a panic, so it is
// substituted rather than trusted.
func (h *Handler) refreshFavoriteItem(ctx context.Context, mediaID, mediaType string) {
	if ctx == nil {
		ctx = context.Background()
	}
	id, ok := catalog.ParseID(mediaID)
	if !ok || h.Catalog == nil {
		return
	}
	callCtx, cancel := context.WithTimeout(ctx, upstreamCallBudget)
	defer cancel()
	detail, err := h.Catalog.Detail(callCtx, id)
	if err != nil {
		return
	}
	h.cacheMedia(detail.MediaItem)
}

// isNoRows reports whether err is sql.ErrNoRows.
func isNoRows(err error) bool { return errors.Is(err, sql.ErrNoRows) }
