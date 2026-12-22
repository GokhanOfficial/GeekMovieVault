package handler

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"golang.org/x/sync/errgroup"

	"geekmovievault/internal/catalog"
	"geekmovievault/internal/httputil"
	"geekmovievault/internal/integrations"
	"geekmovievault/internal/middleware"
	"geekmovievault/internal/models"
)

// ListUserLists handles GET /api/user/lists.
// Ensures default local watchlist and watched lists exist and returns all local
// and synced collections with item counts.
func (h *Handler) ListUserLists(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserFromContext(r.Context())
	if user == nil {
		httputil.ErrorCode(w, http.StatusUnauthorized, httputil.CodeAuthenticationRequired, "Not authenticated")
		return
	}
	if !h.trackingReady(w) {
		return
	}

	svc := h.TrackingService()
	lists, err := svc.Store.ListUserLists(r.Context(), user.ID)
	if err != nil {
		httputil.ErrorCode(w, http.StatusInternalServerError, httputil.CodeDatabaseError, "Database error")
		return
	}

	httputil.JSON(w, http.StatusOK, map[string]any{
		"lists": lists,
	})
}

// GetUserListItems handles GET /api/user/lists/{listID}/items.
// Supports numeric list ID OR system slugs "watchlist" / "watched".
func (h *Handler) GetUserListItems(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserFromContext(r.Context())
	if user == nil {
		httputil.ErrorCode(w, http.StatusUnauthorized, httputil.CodeAuthenticationRequired, "Not authenticated")
		return
	}
	if !h.trackingReady(w) {
		return
	}

	listRef := pathParam(r, "listID", "kindOrID")
	svc := h.TrackingService()
	list, err := svc.Store.GetUserList(r.Context(), user.ID, listRef)
	if err != nil {
		if errors.Is(err, integrations.ErrNotFound) {
			httputil.ErrorCode(w, http.StatusNotFound, httputil.CodeListNotFound, "List not found")
			return
		}
		httputil.ErrorCode(w, http.StatusInternalServerError, httputil.CodeDatabaseError, "Database error")
		return
	}

	items, err := svc.Store.ListItems(r.Context(), list.ID)
	if err != nil {
		httputil.ErrorCode(w, http.StatusInternalServerError, httputil.CodeDatabaseError, "Database error")
		return
	}

	missingIdx := make([]int, 0)
	for i := range items {
		if items[i].Title == "" || items[i].Poster == "" || items[i].Year == "" || items[i].VoteAverage <= 0 {
			if cached, hit := h.cachedMedia(items[i].MediaID, items[i].MediaType); hit {
				changed := false
				if items[i].Title == "" && cached.Title != "" {
					items[i].Title = cached.Title
					changed = true
				}
				if items[i].Poster == "" && cached.Poster != "" {
					items[i].Poster = cached.Poster
					changed = true
				}
				if items[i].Year == "" && cached.Year != "" {
					items[i].Year = cached.Year
					changed = true
				}
				if items[i].VoteAverage <= 0 && cached.VoteAverage > 0 {
					items[i].VoteAverage = cached.VoteAverage
					changed = true
				}
				if changed {
					_ = svc.Store.UpdateListItemMetadata(r.Context(), list.ID, items[i].MediaID, items[i].Title, items[i].Poster, items[i].Year, items[i].VoteAverage)
				}
			}
		}
		if items[i].Poster == "" || items[i].VoteAverage <= 0 {
			missingIdx = append(missingIdx, i)
		}
	}

	if len(missingIdx) > 0 && h.Catalog != nil {
		syncBatch := missingIdx
		if len(syncBatch) > trackingListHydrateMaxSync {
			syncBatch = syncBatch[:trackingListHydrateMaxSync]
		}

		budgetCtx, cancel := context.WithTimeout(r.Context(), trackingListHydrateBudget)
		g, gctx := errgroup.WithContext(budgetCtx)
		g.SetLimit(8)
		for _, idx := range syncBatch {
			idx := idx
			g.Go(func() error {
				parsedID, ok := catalog.ParseID(items[idx].MediaID)
				if !ok {
					return nil
				}
				callCtx, callCancel := context.WithTimeout(gctx, trackingListHydrateCallTimeout)
				detail, derr := h.Catalog.Detail(callCtx, parsedID)
				callCancel()
				if derr != nil {
					return nil
				}
				if detail.MediaItem.ID == "" {
					detail.MediaItem.ID = parsedID.String()
				}
				if !detail.MediaItem.Type.Valid() {
					detail.MediaItem.Type = parsedID.Type
				}
				if items[idx].Title == "" && detail.Title != "" {
					items[idx].Title = detail.Title
				}
				if items[idx].Poster == "" && detail.Poster != "" {
					items[idx].Poster = detail.Poster
				}
				if items[idx].Year == "" && detail.Year != "" {
					items[idx].Year = detail.Year
				}
				if items[idx].VoteAverage <= 0 && detail.VoteAverage > 0 {
					items[idx].VoteAverage = detail.VoteAverage
				}
				_ = svc.Store.UpdateListItemMetadata(gctx, list.ID, items[idx].MediaID, detail.Title, detail.Poster, detail.Year, detail.VoteAverage)
				h.cacheMedia(detail.MediaItem)
				return nil
			})
		}
		_ = g.Wait()
		cancel()

		if len(missingIdx) > trackingListHydrateMaxSync {
			h.enqueueMetadataHydration(user.ID)
		}
	}

	httputil.JSON(w, http.StatusOK, map[string]any{
		"list":  list,
		"items": items,
	})
}

// CreateUserList handles POST /api/user/lists.
func (h *Handler) CreateUserList(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserFromContext(r.Context())
	if user == nil {
		httputil.ErrorCode(w, http.StatusUnauthorized, httputil.CodeAuthenticationRequired, "Not authenticated")
		return
	}
	if !h.trackingReady(w) {
		return
	}

	var req struct {
		Name string `json:"name"`
	}
	if err := httputil.ReadJSONWithWriter(w, r, &req); err != nil {
		httputil.BadRequest(w, r, err)
		return
	}

	svc := h.TrackingService()
	created, err := svc.Store.CreateCustomList(r.Context(), user.ID, req.Name)
	if err != nil {
		if errors.Is(err, integrations.ErrInvalidInput) {
			httputil.ErrorCode(w, http.StatusBadRequest, httputil.CodeInvalidListName, "Liste adı 1 ile 120 karakter arasında olmalı")
			return
		}
		httputil.ErrorCode(w, http.StatusInternalServerError, httputil.CodeDatabaseError, "Database error")
		return
	}

	httputil.JSON(w, http.StatusCreated, map[string]any{
		"list": created,
	})
}

// DeleteUserList handles DELETE /api/user/lists/{listID}.
// Refuses deleting the protected system watchlist and watched lists.
func (h *Handler) DeleteUserList(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserFromContext(r.Context())
	if user == nil {
		httputil.ErrorCode(w, http.StatusUnauthorized, httputil.CodeAuthenticationRequired, "Not authenticated")
		return
	}
	if !h.trackingReady(w) {
		return
	}

	listRef := pathParam(r, "listID", "kindOrID")
	if listRef == integrations.DefaultWatchlistSlug || listRef == integrations.DefaultWatchedSlug {
		httputil.ErrorCode(w, http.StatusBadRequest, httputil.CodeSystemListProtected, "Sistem listeleri silinemez")
		return
	}
	listID, err := strconv.Atoi(listRef)
	if err != nil || listID <= 0 {
		httputil.ErrorCode(w, http.StatusBadRequest, httputil.CodeInvalidListId, "Invalid list ID")
		return
	}

	svc := h.TrackingService()
	if err := svc.Store.DeleteUserList(r.Context(), user.ID, listID); err != nil {
		if errors.Is(err, integrations.ErrProtectedList) {
			httputil.ErrorCode(w, http.StatusBadRequest, httputil.CodeSystemListProtected, "Sistem listeleri silinemez")
			return
		}
		if errors.Is(err, integrations.ErrNotFound) {
			httputil.ErrorCode(w, http.StatusNotFound, httputil.CodeListNotFound, "List not found")
			return
		}
		httputil.ErrorCode(w, http.StatusInternalServerError, httputil.CodeDatabaseError, "Database error")
		return
	}

	httputil.JSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// PutUserListItem handles PUT /api/user/lists/{listID}/items.
// Supports numeric list ID OR "watchlist" / "watched". Best-effort mirrors
// watchlist/watched additions to enabled Trakt/SIMKL integrations.
func (h *Handler) PutUserListItem(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserFromContext(r.Context())
	if user == nil {
		httputil.ErrorCode(w, http.StatusUnauthorized, httputil.CodeAuthenticationRequired, "Not authenticated")
		return
	}
	if !h.trackingReady(w) {
		return
	}

	listRef := pathParam(r, "listID", "kindOrID")
	svc := h.TrackingService()
	list, err := svc.Store.GetUserList(r.Context(), user.ID, listRef)
	if err != nil {
		if errors.Is(err, integrations.ErrNotFound) {
			httputil.ErrorCode(w, http.StatusNotFound, httputil.CodeListNotFound, "List not found")
			return
		}
		httputil.ErrorCode(w, http.StatusInternalServerError, httputil.CodeDatabaseError, "Database error")
		return
	}

	var req struct {
		MediaID     string  `json:"media_id"`
		MediaType   string  `json:"media_type"`
		IMDbID      string  `json:"imdb_id"`
		TMDBID      int     `json:"tmdb_id"`
		Title       string  `json:"title"`
		Poster      string  `json:"poster"`
		Year        string  `json:"year"`
		VoteAverage float64 `json:"vote_average"`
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

	tmdbID := req.TMDBID
	if tmdbID <= 0 {
		tmdbID = parsed.TMDBID
	}

	item := integrations.ListItem{
		ListID:      list.ID,
		MediaID:     parsed.String(),
		MediaType:   mediaType,
		IMDbID:      strings.TrimSpace(req.IMDbID),
		TMDBID:      tmdbID,
		Title:       strings.TrimSpace(req.Title),
		Poster:      models.SecureImageURL(req.Poster),
		Year:        strings.TrimSpace(req.Year),
		VoteAverage: req.VoteAverage,
	}
	if cached, hit := h.cachedMedia(item.MediaID, item.MediaType); hit {
		if item.Title == "" {
			item.Title = cached.Title
		}
		if item.Poster == "" {
			item.Poster = cached.Poster
		}
		if item.Year == "" {
			item.Year = cached.Year
		}
		if item.VoteAverage == 0 {
			item.VoteAverage = cached.VoteAverage
		}
	}

	if err := svc.Store.UpsertListItem(r.Context(), list.ID, item); err != nil {
		httputil.ErrorCode(w, http.StatusInternalServerError, httputil.CodeDatabaseError, "Database error")
		return
	}

	httputil.JSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"list_id": list.ID,
		"item":    item,
	})
}

// RemoveUserListItem handles DELETE /api/user/lists/{listID}/items/{mediaID}.
// Removes an item from the specified list and best-effort mirrors removals on
// watchlist/watched to enabled Trakt/SIMKL integrations.
func (h *Handler) RemoveUserListItem(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserFromContext(r.Context())
	if user == nil {
		httputil.ErrorCode(w, http.StatusUnauthorized, httputil.CodeAuthenticationRequired, "Not authenticated")
		return
	}
	if !h.trackingReady(w) {
		return
	}

	listRef := pathParam(r, "listID", "kindOrID")
	rawMediaID := mediaIDParam(r)
	if rawMediaID == "" || len(rawMediaID) > catalog.MaxIDLength {
		httputil.ErrorCode(w, http.StatusBadRequest, httputil.CodeInvalidMediaId, "Invalid media ID")
		return
	}

	mediaID := rawMediaID
	var parsedID catalog.ID

	if !catalog.IsLegacy(rawMediaID) {
		var ok bool
		parsedID, ok = catalog.ParseID(rawMediaID)
		if !ok {
			httputil.ErrorCode(w, http.StatusBadRequest, httputil.CodeInvalidMediaId, "Invalid media ID")
			return
		}
		mediaID = parsedID.String()

	}

	svc := h.TrackingService()
	list, err := svc.Store.GetUserList(r.Context(), user.ID, listRef)
	if err != nil {
		if errors.Is(err, integrations.ErrNotFound) {
			httputil.ErrorCode(w, http.StatusNotFound, httputil.CodeListNotFound, "List not found")
			return
		}
		httputil.ErrorCode(w, http.StatusInternalServerError, httputil.CodeDatabaseError, "Database error")
		return
	}

	removed, err := svc.Store.RemoveListItem(r.Context(), list.ID, mediaID)
	if err != nil {
		httputil.ErrorCode(w, http.StatusInternalServerError, httputil.CodeDatabaseError, "Database error")
		return
	}

	httputil.JSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"removed": removed,
	})
}
