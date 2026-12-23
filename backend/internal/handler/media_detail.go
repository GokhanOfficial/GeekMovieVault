package handler

import (
	"context"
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
//
// No field here, at any depth, may carry a provider link or header.
// TestMediaDetailFieldsAreReviewed holds the list of what may be sent.
type MediaDetailOut struct {
	catalog.Detail
	Videos     []struct{} `json:"videos"`
	Downloads  []struct{} `json:"downloads"`
	IsFavorite bool       `json:"is_favorite"`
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

	httputil.JSON(w, http.StatusOK, MediaDetailOut{
		Detail:     detail,
		Videos:     []struct{}{},
		Downloads:  []struct{}{},
		IsFavorite: isFavorite,
	})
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
