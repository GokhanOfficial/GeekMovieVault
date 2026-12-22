package catalog

// TMDB may return the original title when a translation is missing. Request
// one English page for unreadable titles, or one English document for a
// detail or banner with no overview. A failed fallback leaves the original intact.

import (
	"context"
	"log/slog"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

const (
	langEN = "en-US"

	// englishTimeout bounds the fallback request. It decorates a page that is
	// already complete, so it may not eat the budget of the request waiting for it.
	englishTimeout = 2 * time.Second

	// A name is remembered far longer than the list it appeared in: the shelves
	// refresh every few minutes and mostly hold the same titles. An id the English
	// page did not contain (the two listings can drift) is asked again sooner.
	ttlEnglish     = 24 * time.Hour
	ttlEnglishMiss = 30 * time.Minute
)

// englishText is the English name of one title. Both fields are empty when TMDB
// has none, which is cached like any other answer.
type englishText struct{ title, overview string }

func englishKey(ctx context.Context, t MediaType, id int) string {
	return LanguageOf(ctx) + ":" + t.TMDBPath() + ":" + strconv.Itoa(id)
}

func (e englishText) applyTitle(title *string) {
	if e.title != "" && !LacksLatin(e.title) {
		*title = e.title
	}
}

// localizedName points at the field that carries the localised title.
func (r *tmdbListItem) localizedName(t MediaType) *string {
	if t.TMDBPath() == "tv" {
		return &r.Name
	}
	return &r.Title
}

func (d *tmdbDetail) localizedName(t MediaType) *string {
	if t.TMDBPath() == "tv" {
		return &d.Name
	}
	return &d.Title
}

// withEnglish returns the request's params asking for English.
func withEnglish(params url.Values) url.Values {
	out := make(url.Values, len(params))
	for k, vs := range params {
		out[k] = vs
	}
	out.Set("language", langEN)
	return out
}

// translateRows replaces the untranslated titles of a localized list in place. A
// failure leaves them as they are: the page is correct without it.
func (c *Client) translateRows(ctx context.Context, path string, params url.Values, rows []tmdbListItem, t MediaType) {
	if LanguageOf(ctx) == "en" {
		return
	}
	var untranslated []*tmdbListItem
	missing := false
	for i := range rows {
		r := &rows[i]
		if !UnreadableTitle(ctx, *r.localizedName(t)) {
			continue
		}
		untranslated = append(untranslated, r)
		if _, known := c.english.get(englishKey(ctx, t, r.ID)); !known {
			missing = true
		}
	}
	if missing {
		var en tmdbList
		if c.doEnglish(ctx, path, params, &en) {
			names := make(map[int]englishText, len(en.Results))
			for i := range en.Results {
				e := &en.Results[i]
				names[e.ID] = englishText{*e.localizedName(t), e.Overview}
			}
			for _, r := range untranslated {
				key := englishKey(ctx, t, r.ID)
				if name, ok := names[r.ID]; ok {
					c.english.set(key, name, ttlEnglish)
				} else if _, known := c.english.get(key); !known {
					c.english.set(key, englishText{}, ttlEnglishMiss)
				}
			}
		}
	}
	for _, r := range untranslated {
		if name, ok := c.english.get(englishKey(ctx, t, r.ID)); ok {
			name.applyTitle(r.localizedName(t))
		}
	}
}

// translateDetail is translateRows for a single title's own document.
func (c *Client) translateDetail(ctx context.Context, path string, params url.Values, raw *tmdbDetail, t MediaType) {
	title := raw.localizedName(t)
	replaceTitle := UnreadableTitle(ctx, *title)
	missingOverview := strings.TrimSpace(raw.Overview) == ""
	if LanguageOf(ctx) == "en" || !replaceTitle && !missingOverview {
		return
	}
	key := englishKey(ctx, t, raw.ID)
	name, ok := c.english.get(key)
	if !ok || name.overview == "" && missingOverview {
		// A page may already have supplied a usable name. An unavailable
		// overview must not discard it.
		if banner, known := c.english.get("hero:" + key); known {
			name = banner
		} else {
			var en tmdbDetail
			if c.doEnglish(ctx, path, params, &en) {
				name = englishText{*en.localizedName(t), en.Overview}
				c.english.set(key, name, ttlEnglish)
			}
		}
	}
	if replaceTitle {
		name.applyTitle(title)
	}
	if missingOverview {
		raw.Overview = name.overview
	}
}

// HeroOverview shares the fallback cache, with a separate flight from Detail.
// A banner needs one document even when the title has dozens of seasons.
func (c *Client) HeroOverview(ctx context.Context, id ID) string {
	if LanguageOf(ctx) == "en" {
		return ""
	}
	key := englishKey(ctx, id.Type, id.TMDBID)
	if text, ok := c.english.get(key); ok && text.overview != "" {
		return text.overview
	}
	path := "/" + id.Type.TMDBPath() + "/" + strconv.Itoa(id.TMDBID)
	text, err := c.hero.get(ctx, "hero:"+key, ttlEnglish, func(fctx context.Context) (englishText, error) {
		var en tmdbDetail
		fctx, cancel := context.WithTimeout(fctx, englishTimeout)
		defer cancel()
		if err := c.doAttempts(fctx, path, withEnglish(nil), &en, 1); err != nil {
			return englishText{}, err
		}
		return englishText{*en.localizedName(id.Type), en.Overview}, nil
	})
	if err != nil {
		return ""
	}
	return text.overview
}

// doEnglish issues the one fallback request and reports whether it answered.
func (c *Client) doEnglish(ctx context.Context, path string, params url.Values, out any) bool {
	ctx, cancel := context.WithTimeout(ctx, englishTimeout)
	defer cancel()
	if err := c.doAttempts(ctx, path, withEnglish(params), out, 1); err != nil {
		slog.Debug("catalog: English titles unavailable, keeping the originals", "endpoint", path, "err", err)
		return false
	}
	return true
}

// --- request accounting ---

type upstreamCountKey struct{}

// CountUpstream returns a context that counts the HTTP requests TMDB receives on
// its behalf, and a function reading the count so far. One catalogue call is not
// one request (a fan-out, a retry, the English fallback), and a caller that
// reports its upstream cost has no other way to know.
//
// A request another caller's flight made is counted for that caller only.
func CountUpstream(ctx context.Context) (context.Context, func() int) {
	var n atomic.Int64
	return context.WithValue(ctx, upstreamCountKey{}, &n), func() int { return int(n.Load()) }
}

func countUpstream(ctx context.Context) {
	if n, ok := ctx.Value(upstreamCountKey{}).(*atomic.Int64); ok {
		n.Add(1)
	}
}
