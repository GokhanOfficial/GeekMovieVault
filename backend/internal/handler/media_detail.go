package handler

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"geekmovievault/internal/catalog"
	"geekmovievault/internal/httputil"
	"geekmovievault/internal/middleware"
	"geekmovievault/internal/provider"
)

// --- Media detail ---

// MediaDetailOut is the payload of GET /api/media/media/{mediaID}.
//
// It embeds catalog.Detail so the fields the grid and the detail page share are
// declared exactly once. Videos and Downloads are always empty arrays: they
// described the old panel's per-title source list, which no longer exists. They
// are kept (rather than removed) so the frontend's MediaDetail type stays valid;
// playback goes through /sources and /api/stream/play.
type MediaDetailOut struct {
	catalog.Detail
	Videos     []any `json:"videos"`
	Downloads  []any `json:"downloads"`
	IsFavorite bool  `json:"is_favorite"`
}

// MediaDetail handles GET /api/media/media/{mediaID}
//
// The path really is doubled ("/media/media"): the route is registered inside
// the /media route group, which already contributes the first "media" segment.
// The frontend has always called this path (frontend/src/api/media.ts,
// `/media/media/${mediaId}`), so it is kept for backwards compatibility — do not
// "fix" the route to match a /api/media/{id} expectation without moving the
// frontend in the same change, or the detail page and the similar shelf 404.
//
// The `type` parameter is now OPTIONAL, because the id carries its own kind
// ("tmdb:movie:603"). When it is supplied it must agree with the id; a mismatch is
// a 400 rather than a silent choice of one of the two, since a client that asked
// for a series and got a film's page has a real bug the status code should expose.
func (h *Handler) MediaDetail(w http.ResponseWriter, r *http.Request) {
	id, ok := h.parseMediaID(w, r.PathValue("mediaID"), r.URL.Query().Get("type"))
	if !ok {
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), upstreamCallBudget)
	defer cancel()

	detail, err := h.Catalog.Detail(ctx, id)
	if err != nil {
		if catalog.IsNotFound(err) {
			httputil.ErrorCode(w, http.StatusNotFound, httputil.CodeMediaNotFound, "Media not found")
			return
		}
		slog.Warn("media detail failed", "id", id.String(), "err", err)
		httputil.ErrorCode(w, http.StatusBadGateway, httputil.CodeCatalogUnavailable, "Katalog servisine ulaşılamadı")
		return
	}

	// Log page visit if user is authenticated.
	//
	// Off the request path (an INSERT per detail view would put a write lock
	// acquisition in front of every page load) but no longer an unbounded `go`:
	// see recordPageVisit for the nil-database guard, the bounded context and the
	// worker pool that replaced it.
	var isFavorite bool
	if user := middleware.UserFromContext(r.Context()); user != nil {
		h.recordPageVisit(user.ID, id.String(), string(id.Type))

		// is_favorite: the detail page initialised its heart button to `false`
		// unconditionally, so an already-favourited title showed "add" and the
		// subsequent POST was swallowed. One extra indexed lookup (the UNIQUE
		// constraint on favorites covers it) is far cheaper than the confusion.
		var count int
		if err := h.DB.Get(&count,
			"SELECT COUNT(*) FROM favorites WHERE user_id = ? AND media_id = ? AND media_type = ?",
			user.ID, id.String(), string(id.Type)); err == nil {
			isFavorite = count > 0
		} else {
			slog.Debug("favorite lookup failed", "err", err)
		}
	}

	// The season list and the cast/crew lists must never be null: the frontend
	// renders `.length` on them unconditionally, and the client documents the same
	// invariant. A catalogue that omitted them (a hand-built fake, a partial
	// response) would otherwise ship null and crash the page.
	if detail.Seasons == nil {
		detail.Seasons = []catalog.Season{}
	}
	if detail.Cast == nil {
		detail.Cast = []catalog.Person{}
	}
	if detail.Crew == nil {
		detail.Crew = []catalog.Person{}
	}
	if detail.Genres == nil {
		detail.Genres = []catalog.GenreRef{}
	}
	if detail.GenreIDs == nil {
		detail.GenreIDs = []int{}
	}

	// Enrich the cached metadata store so similar/browse/favourites work from local
	// data later.
	h.cacheMedia(ctx, detail.MediaItem)

	// Strip every URL-bearing field before the payload reaches the browser.
	//
	// This is not redundant with the typed payload: the point of the scrub is that
	// a field added to catalog.Detail (or to Person, or to Episode) in a later
	// change cannot start shipping a provider link without someone deliberately
	// allowing the key here. Playback must always go through /api/stream/*.
	out := MediaDetailOut{
		Detail:     detail,
		Videos:     []any{},
		Downloads:  []any{},
		IsFavorite: isFavorite,
	}
	httputil.JSON(w, http.StatusOK, scrubDetailPayload(out))
}

// --- Sources ---

// SourcesOut is the response of GET /api/media/{id}/sources.
//
// It carries provider.Source values, which have no URL and no headers by
// construction (see internal/provider/types.go). `partial` is true when at least
// one provider did not answer but others did — a state the UI renders as "some
// sources are missing", never as a failure, because the sources that did answer
// are playable.
type SourcesOut struct {
	Sources []provider.Source `json:"sources"`
	Count   int               `json:"count"`
	Partial bool              `json:"partial"`
	Missing []string          `json:"missing_providers"`
}

// Sources handles GET /api/media/{mediaID}/sources
//
// It is authenticated and rate-limited because it is a metered fan-out: one call
// can make a dozen requests to a dozen third-party sites, each of which can take
// up to the sidecar's per-provider deadline.
//
// The deadline is the provider client's own budget, NOT a second one here. The
// client already returns a partial answer when its budget expires, and a caller
// deadline of exactly the same length would race that answer and turn a documented
// success into an error (see provider.Client.Sources and the task-4 ruling). So
// this handler passes r.Context() through and lets the client own the number.
func (h *Handler) Sources(w http.ResponseWriter, r *http.Request) {
	// The route also sits behind h.Auth.Required, so in production the middleware
	// rejects an anonymous request before this runs. The check is kept here anyway
	// for two reasons: the handler is the unit that owns the contract (a test that
	// calls it directly must see the same 401 the route produces), and its position
	// matters — ahead of the provider-client check and the id validation, so an
	// anonymous caller cannot learn from the shape of the error whether the
	// deployment has a sidecar configured.
	if middleware.UserFromContext(r.Context()) == nil {
		httputil.ErrorCode(w, http.StatusUnauthorized, httputil.CodeAuthenticationRequired, "Kaynakları görmek için giriş yapmalısınız")
		return
	}
	if h.Providers == nil {
		httputil.ErrorCode(w, http.StatusServiceUnavailable, httputil.CodeProviderNotConfigured, "Sağlayıcı servisi yapılandırılmamış")
		return
	}

	id, ok := h.parseMediaID(w, r.PathValue("mediaID"), r.URL.Query().Get("type"))
	if !ok {
		return
	}

	season := parseIntParam(r, "season", 0)
	episode := parseIntParam(r, "episode", 0)
	if (season > 0) != (episode > 0) {
		httputil.ErrorCode(w, http.StatusBadRequest, httputil.CodeEpisodePairRequired, "season ve episode birlikte verilmelidir")
		return
	}
	if season > 0 && id.Type == catalog.TypeMovie {
		httputil.ErrorCode(w, http.StatusBadRequest, httputil.CodeMovieEpisodeForbidden, "Bir film için season/episode verilemez")
		return
	}

	rawProvider := r.URL.Query().Get("provider")
	providerID := strings.TrimSpace(rawProvider)
	if strings.IndexFunc(rawProvider, unicode.IsControl) >= 0 || !utf8.ValidString(providerID) || utf8.RuneCountInString(providerID) > 128 {
		httputil.ErrorCode(w, http.StatusBadRequest, httputil.CodeInvalidProviderId, "Geçersiz sağlayıcı kimliği")
		return
	}

	req := h.streamRequestFor(r.Context(), id.TMDBID, providerMediaType(id.Type), season, episode, false)
	if providerID != "" {
		// A single-provider retry bypasses both reads and writes of the listing cache.
		req.Filter = []string{providerID}
		req.Order = nil
		req.Exclude = nil
		req.Cap = 0
		req.DynamicOrder = false
	}
	result, err := h.Providers.Sources(r.Context(), req)
	if err != nil {
		switch {
		case errors.Is(err, provider.ErrUnavailable):
			// The one case where a retry is the right user action.
			slog.Warn("provider fan-out unavailable", "id", id.String(), "err", err)
			httputil.ErrorCode(w, http.StatusServiceUnavailable, httputil.CodeProviderUnavailable, "Sağlayıcı servisine ulaşılamıyor, lütfen birkaç dakika sonra tekrar deneyin")
			return
		case errors.Is(err, provider.ErrTimeout):
			// A timeout is not an error the UI should render as one: it means "no
			// provider answered inside the budget". The shape is the same as a
			// partial answer with nothing in it.
			slog.Warn("provider fan-out timed out", "id", id.String())
			httputil.JSON(w, http.StatusOK, SourcesOut{
				Sources: []provider.Source{}, Count: 0, Partial: true, Missing: []string{},
			})
			return
		case errors.Is(err, provider.ErrBadRequest):
			slog.Warn("provider rejected the request", "id", id.String(), "err", err)
			httputil.ErrorCode(w, http.StatusBadRequest, httputil.CodeSourceRequestRejected, "Bu içerik için kaynak isteği reddedildi")
			return
		default:
			slog.Warn("provider fan-out failed", "id", id.String(), "err", err)
			httputil.ErrorCode(w, http.StatusBadGateway, httputil.CodeSourcesUnavailable, "Kaynaklar alınamadı")
			return
		}
	}

	sources := result.Sources
	if sources == nil {
		sources = []provider.Source{}
	}
	if len(sources) > 0 {
		usage := h.GetProviderUsageMap(r.Context())
		if len(usage) > 0 {
			enriched := make([]provider.Source, len(sources))
			copy(enriched, sources)
			for i := range enriched {
				if u, ok := usage[enriched[i].Provider]; ok {
					enriched[i].UsageBytes = u.BytesStreamed + u.BytesDownloaded
				}
			}
			sources = enriched
		}
	}
	missing := result.Missing
	if missing == nil {
		missing = []string{}
	}

	httputil.JSON(w, http.StatusOK, SourcesOut{
		Sources: sources,
		Count:   len(sources),
		Partial: result.Partial,
		Missing: missing,
	})
}

// providerMediaType maps a project media type onto the wire value the sidecar's
// /streams endpoint accepts.
//
// The three wire values are "movie", "series" and "anime" — NOT "serie" and not
// "tv". provider/client.go documents this and the sidecar rejects anything else
// with a 400, so this mapping is the only place the translation happens.
func providerMediaType(t catalog.MediaType) string {
	switch t {
	case catalog.TypeSerie:
		return "series"
	case catalog.TypeAnime:
		return "anime"
	default:
		return "movie"
	}
}

// imdbIDLookup is the narrow interface for resolving a TMDB id to an IMDb "tt..." id.
// Kept separate from catalog.Catalog so existing test fakes do not have to grow it.
type imdbIDLookup interface {
	IMDbID(ctx context.Context, id catalog.ID) (string, error)
}

const imdbLookupTimeout = 3 * time.Second

func (h *Handler) resolveIMDbID(ctx context.Context, id catalog.ID) string {
	lookup, ok := h.Catalog.(imdbIDLookup)
	if !ok {
		return ""
	}
	lctx, cancel := context.WithTimeout(ctx, imdbLookupTimeout)
	defer cancel()
	imdb, err := lookup.IMDbID(lctx, id)
	if err != nil {
		slog.Debug("imdb id lookup failed", "id", id.String(), "err", err)
		return ""
	}
	return strings.TrimSpace(imdb)
}

func (h *Handler) hasEnabledHTTPStreamManifest(ctx context.Context) bool {
	if h.Manifests == nil {
		return false
	}
	entries, err := h.Manifests.List(ctx)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if e.Enabled && e.HasHTTPStreams {
			return true
		}
	}
	return false
}

func catalogMediaTypeFromProvider(mediaType string) catalog.MediaType {
	switch mediaType {
	case "series":
		return catalog.TypeSerie
	case "anime":
		return catalog.TypeAnime
	default:
		return catalog.TypeMovie
	}
}

func (h *Handler) streamRequestFor(ctx context.Context, tmdbID int, mediaType string, season, episode int, explore bool) provider.StreamRequest {
	req := provider.StreamRequest{
		TMDBID:    tmdbID,
		MediaType: mediaType,
		Season:    season,
		Episode:   episode,
	}
	if h.Manifests == nil {
		return req
	}
	if h.hasEnabledHTTPStreamManifest(ctx) {
		req.IMDbID = h.resolveIMDbID(ctx, catalog.ID{
			Type:   catalogMediaTypeFromProvider(mediaType),
			TMDBID: tmdbID,
		})
	}
	order, excluded, err := h.Manifests.ProviderPlan(ctx, mediaType, explore)
	if err != nil {
		slog.Warn("provider order unavailable; the sidecar will use its own", "media_type", mediaType, "err", err)
		return req
	}
	req.Order = order
	req.Exclude = excluded
	req.DynamicOrder = true
	return req
}

// --- Detail scrubbing ---

// detailAllowedKeys is the positive allow-list of top-level detail fields.
//
// SECURITY: a field that is not listed here is dropped, so a link can only reach
// the browser through an explicit, reviewable change to this list. It is applied
// to the MARSHALLED payload rather than to a raw upstream map, because the payload
// is now typed: this is the guard against a future field being added to
// catalog.Detail (or to Person, or to Episode) and shipping something the provider
// side owns.
var detailAllowedKeys = map[string]bool{
	"id":             true,
	"title":          true,
	"type":           true,
	"year":           true,
	"poster":         true,
	"backdrop":       true,
	"overview":       true,
	"vote_average":   true,
	"release_date":   true,
	"original_title": true,
	"genre_ids":      true,
	"genres":         true,
	"videos":         true,
	"downloads":      true,
	"seasons":        true,
	"cast":           true,
	"crew":           true,
	"runtime":        true,
	"tagline":        true,
	"status":         true,
	"is_favorite":    true,
}

// detailDeniedKeys is the recursive deny-list applied to every nested object.
//
// Video/CDN links must only ever leave the server through /api/stream/*; handing a
// raw provider link to the browser both bypasses our access logs and leaks the
// provider's catalogue structure. Keys are matched case-insensitively and with
// separators stripped, so `embed_url`, `embedUrl` and `embedURL` are all caught.
//
// "key" is deliberately NOT here even though a stream key would be exactly the
// kind of thing this list exists to hide. It is not a link-shaped name: a genre
// chip carries {"key": "action", "label_tr": "Aksiyon"}, and dropping it left the
// detail payload with genre labels that no filter could act on. A future nested
// object with a real `key` belongs in the allow-list discussion instead — the
// deny-list is for names that are always a URL.
var detailDeniedKeys = map[string]bool{
	"link":        true,
	"links":       true,
	"youtubelink": true,
	"embed":       true,
	"embedurl":    true,
	"url":         true,
	"homepage":    true,
	"source":      true,
	"src":         true,
	"href":        true,
	"iframe":      true,
	"trailer":     true,
	"videourl":    true,
	"downloadurl": true,
	"externalurl": true,
	"stream":      true,
	"file":        true,
	"filepath":    true,
	"headers":     true,
}

// scrubDetailPayload runs the two-layer guard over a detail payload and returns it
// as a map, which is what the response body is built from.
//
// Two layers, on purpose:
//  1. top-level positive allow-list — unknown fields never ship;
//  2. recursive deny-list — no nested object (seasons, episodes, cast, crew, or any
//     future structure) can smuggle a URL through.
//
// Marshalling to a map and back is the cost of keeping the guard independent of the
// struct's shape; the detail endpoint is cached and not hot, and a guard that has to
// be re-audited whenever a field is added is the failure this prevents.
func scrubDetailPayload(v any) map[string]any {
	raw, err := json.Marshal(v)
	if err != nil {
		// Cannot happen for these types; a 500 would be worse than an empty page.
		slog.Error("detail payload could not be marshalled", "err", err)
		return map[string]any{}
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		slog.Error("detail payload could not be re-read", "err", err)
		return map[string]any{}
	}
	scrubMap(out)
	return out
}

func scrubMap(detail map[string]any) {
	for k := range detail {
		if !detailAllowedKeys[k] {
			delete(detail, k)
		}
	}
	scrubValue(detail)
}

func scrubValue(v any) {
	switch val := v.(type) {
	case map[string]any:
		for k, inner := range val {
			if isDeniedKey(k) {
				delete(val, k)
				continue
			}
			scrubValue(inner)
		}
	case []any:
		for _, item := range val {
			scrubValue(item)
		}
	}
}

func isDeniedKey(k string) bool {
	return detailDeniedKeys[normalizeKey(k)]
}

// normalizeKey lowercases a key and drops separators so that url / URL / u_r_l /
// url-style variants all collapse to the same comparison token.
func normalizeKey(k string) string {
	var b strings.Builder
	b.Grow(len(k))
	for _, r := range strings.ToLower(k) {
		if r == '_' || r == '-' || r == ' ' {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}
