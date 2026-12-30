package handler

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"geekmovievault/internal/catalog"
)

// Streaming routes also serve non-UI clients, which may omit the language header.
func downloadLanguage(r *http.Request) string {
	if lang := r.Header.Get("X-UI-Language"); catalog.ValidLanguage(lang) {
		return lang
	}
	return catalog.LanguageOf(r.Context())
}

// The detail page normally warmed the catalogue's localized detail cache.
// Metadata is best effort: a cold or unavailable catalogue must not block a download.
func (h *Handler) downloadStem(r *http.Request, target playTarget) string {
	ctx := catalog.WithLanguage(r.Context(), downloadLanguage(r))
	var detail catalog.Detail
	if h.Catalog != nil {
		lookup, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
		d, err := h.Catalog.Detail(lookup, target.id)
		cancel()
		if err == nil {
			detail = d
		}
	}
	if strings.TrimSpace(detail.Title) == "" && strings.TrimSpace(detail.OriginalTitle) == "" {
		lookup, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
		item, ok := h.mediaCache().get(lookup, target.id.String(), string(target.id.Type))
		cancel()
		if ok {
			detail.MediaItem = item
		}
	}
	return mediaDownloadStem(target.id, target.title.season, target.title.episode, detail)
}

func mediaDownloadStem(id catalog.ID, season, episode int, d catalog.Detail) string {
	// Reserve the extension even if both the show and episode have long UTF-8 titles.
	const limit = maxFilenameBytes - len(".m3u8")
	title := sanitizeFilename(d.Title)
	if title == "" {
		title = sanitizeFilename(d.OriginalTitle)
	}
	if title == "" {
		title = fmt.Sprintf("TMDB %s %d", id.Type, id.TMDBID)
	}
	var suffix string
	if episode > 0 {
		code := fmt.Sprintf("S%02dE%02d", season, episode)
		suffix = " - " + code
		name := sanitizeFilename(episodeName(d.Seasons, season, episode))
		if len(name) >= len(code) && strings.EqualFold(name[:len(code)], code) {
			name = strings.TrimLeft(name[len(code):], " -_.")
		}
		if name != "" {
			// Leave each part at least half the available space when both are long.
			budget := limit - len(suffix) - len(" - ")
			name = truncateBytes(name, max(budget/2, budget-len(title)))
			suffix += " - " + name
		}
	} else if id.Type == catalog.TypeMovie {
		year := yearInt(d.Year)
		if year == 0 {
			year = yearInt(d.ReleaseDate)
		}
		if year >= 1000 {
			suffix = fmt.Sprintf(" (%d)", year)
		}
	}
	return truncateBytes(title, limit-len(suffix)) + suffix
}

func episodeName(seasons []catalog.Season, season, episode int) string {
	for _, s := range seasons {
		if s.Number != season {
			continue
		}
		for _, e := range s.Episodes {
			if e.Number == episode {
				return e.Name
			}
		}
	}
	return ""
}
