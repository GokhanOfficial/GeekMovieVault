package handler

import (
	"context"
	"path"
	"strings"

	"geekmovievault/internal/catalog"
)

// legacySearchPages bounds how far one title is searched before its uniqueness is
// given up on.
const legacySearchPages = 3

// legacyFavorite is a migrated row plus the metadata the old media_cache kept for it.
type legacyFavorite struct {
	rowID     int
	mediaID   string
	mediaType catalog.MediaType
	cached    catalog.MediaItem
}

// adoptLegacyFavorites re-points migrated favourites at their TMDB title, off the
// request path, where that can be proved.
//
// A `legacy:<n>` id maps to nothing: the panel that issued the number is gone and no
// table records what it meant. The one thing migration 005 kept is the media_cache
// row, written while the old source was live and re-keyed along with the favourite.
// Where that row exists it has a title and a year, which TMDB can be asked about;
// where it does not, there is nothing to ask and the row is left alone.
func (h *Handler) adoptLegacyFavorites(items []FavoriteDetailOut) {
	if h == nil || h.DB == nil || h.Catalog == nil {
		return
	}
	var pending []legacyFavorite
	for _, it := range items {
		if !it.Resolved || !catalog.IsLegacy(it.MediaID) {
			continue
		}
		mediaType, ok := catalog.ParseMediaType(it.MediaType)
		if !ok || normalizeTitle(it.Item.Title) == "" || yearInt(it.Item.Year) == 0 {
			continue
		}
		pending = append(pending, legacyFavorite{
			rowID: it.Favorite.ID, mediaID: it.MediaID, mediaType: mediaType, cached: it.Item,
		})
	}
	if len(pending) == 0 {
		return
	}
	h.background().Submit("favorite_legacy_adopt", func(ctx context.Context) error {
		for _, fav := range pending {
			if err := h.adoptLegacyFavorite(ctx, fav); err != nil {
				return err
			}
		}
		return nil
	})
}

// adoptLegacyFavorite resolves one row and rewrites its media_id in place.
//
// Safe to repeat: the answer (found or not) is remembered in media_aliases, and the
// UPDATE only matches a row that is still legacy. OR IGNORE covers the user who
// already saved the same title again — the UNIQUE constraint would be violated, and
// the legacy row then stays for them to remove. Nothing here deletes.
func (h *Handler) adoptLegacyFavorite(ctx context.Context, fav legacyFavorite) error {
	// The old panel numbered each kind separately, so the kind is part of the key.
	key := "favorite:" + string(fav.mediaType) + ":" + fav.mediaID
	target, hit, err := h.lookupAlias(ctx, key)
	if err != nil {
		return err
	}
	if !hit {
		item, found, err := h.matchLegacyTitle(ctx, fav)
		if err != nil {
			// A failed search says nothing about the title, so it is not remembered.
			return err
		}
		if found {
			target, _ = catalog.ParseID(item.ID)
			h.cacheMedia(ctx, item)
		}
		if err := h.storeAlias(ctx, key, target, found); err != nil {
			return err
		}
	}
	if target.TMDBID == 0 {
		return nil
	}
	_, err = h.DB.ExecContext(ctx,
		`UPDATE OR IGNORE favorites SET media_id = ? WHERE id = ? AND media_id = ?`,
		target.String(), fav.rowID, fav.mediaID)
	return err
}

// matchLegacyTitle asks TMDB for the one title with this exact name, year and kind.
//
// A favourite quietly pointing at the wrong film is worse than an unresolved one, so
// anything short of certain is a miss: a single exact match counts only when the
// whole result set was read, and otherwise — several matches, or results left unread
// — the poster the old source showed has to settle it. That only works when it was
// one of TMDB's own image files, whose names are unique to a title.
func (h *Handler) matchLegacyTitle(ctx context.Context, fav legacyFavorite) (catalog.MediaItem, bool, error) {
	wantTitle, wantYear := normalizeTitle(fav.cached.Title), yearInt(fav.cached.Year)

	var matches []catalog.MediaItem
	seen := map[string]bool{}
	exhausted := false
	for page := 1; page <= legacySearchPages && !exhausted; page++ {
		res, err := h.Catalog.Search(ctx, strings.TrimSpace(fav.cached.Title), fav.mediaType, page)
		if err != nil {
			return catalog.MediaItem{}, false, err
		}
		for _, item := range res.Items {
			id, ok := catalog.ParseID(item.ID)
			if !ok || id.Type != fav.mediaType || seen[item.ID] || yearInt(item.Year) != wantYear {
				continue
			}
			if normalizeTitle(item.Title) == wantTitle || normalizeTitle(item.OriginalTitle) == wantTitle {
				seen[item.ID] = true
				matches = append(matches, item)
			}
		}
		exhausted = !res.HasNext()
	}

	if len(matches) == 1 && exhausted {
		return matches[0], true, nil
	}
	poster := tmdbImageFile(fav.cached.Poster)
	if poster == "" {
		return catalog.MediaItem{}, false, nil
	}
	var chosen []catalog.MediaItem
	for _, item := range matches {
		if tmdbImageFile(item.Poster) == poster {
			chosen = append(chosen, item)
		}
	}
	if len(chosen) != 1 {
		return catalog.MediaItem{}, false, nil
	}
	return chosen[0], true, nil
}

// normalizeTitle folds case and whitespace, nothing else: dropping punctuation or
// diacritics would start to merge different titles.
func normalizeTitle(title string) string {
	return strings.ToLower(strings.Join(strings.Fields(title), " "))
}

// tmdbImageFile is the file name of a TMDB image, whatever its size, or "".
func tmdbImageFile(raw string) string {
	if !strings.Contains(raw, "//image.tmdb.org/t/p/") {
		return ""
	}
	return path.Base(raw)
}
