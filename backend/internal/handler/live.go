package handler

// live.go plays the live-TV channels an addon bundle lists on the home page.
//
// A channel card ("tv:channel-1") has no TMDB identity, so it cannot go through the
// detail page, /sources and /stream/play, all of which are keyed on a TMDB id.
// Instead the signed card token (which already carries the bundle that listed the
// card — see auth.AddonCardPayload.Live and .Provider) is the identity:
//
//   - GET /api/addons/{token}/sources     lists the channel's streams, as opaque
//     source ids with no URL and no header, like /sources does;
//   - GET /api/stream/live/{token}/play   resolves one id server-side and serves
//     it through the same playlist-rewriting / byte proxy as /api/stream/play.
//
// What is deliberately NOT here: downloads, resume progress, favourites and the
// copy-link button. A live channel has no end and no title to track; offering them
// would be buttons that cannot work.

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"geekmovievault/internal/auth"
	"geekmovievault/internal/httputil"
	"geekmovievault/internal/middleware"
	"geekmovievault/internal/provider"
	"geekmovievault/internal/proxy"
)

const (
	// liveCacheTTL is how long one channel's stream list is reused.
	//
	// Short on purpose: live URLs are routinely tokenised and re-issued, so an old
	// list fails as a CDN 403 at playback time. Long enough that the click on a row
	// we listed seconds ago does not pay a second bundle round trip.
	liveCacheTTL = 2 * time.Minute

	// liveCacheMaxEntries bounds the map. There are a few hundred channels at most,
	// and every entry is dropped after liveCacheTTL, so the cap is a backstop
	// rather than a working limit.
	liveCacheMaxEntries = 512

	// liveResolveBudget bounds the bundle call behind one listing or one play.
	liveResolveBudget = 30 * time.Second
)

// liveCardPrefix is the id prefix live-TV bundles give their channels
// (`idPrefixes: ["tv:", ...]`).
const liveCardPrefix = "tv:"

// isLiveCardID reports whether a bundle catalogue card is a live channel.
//
// A prefix test, stated rather than hidden: the catalogue's own type is "tv" for
// both live channels and ordinary series bundles, so the type cannot tell them
// apart, while the id vocabulary can. It is only consulted for `via:"bundle"`
// catalogues (the caller checks that), and the answer is baked into the signed
// token, so it is decided once, when the shelf is built.
func isLiveCardID(cardID string) bool {
	return len(cardID) > len(liveCardPrefix) &&
		strings.EqualFold(cardID[:len(liveCardPrefix)], liveCardPrefix)
}

// liveStreamer is the one capability these routes need beyond provider.Sources.
// Narrow, for the same reason externalIDFinder is: a fake provider client in a
// test must not have to implement a method none of its other tests use.
type liveStreamer interface {
	LiveStreams(ctx context.Context, providerKey, id string) (provider.StreamsResult, error)
}

// liveEntry is one channel's cached answer.
type liveEntry struct {
	streams   provider.StreamsResult
	fetchedAt time.Time
}

// liveCache holds recent channel listings so a click on a listed row resolves
// against the answer the viewer saw.
type liveCache struct {
	mu      sync.Mutex
	entries map[string]liveEntry
}

func liveKey(providerKey, id string) string { return providerKey + "\x00" + id }

func (c *liveCache) get(key string, now time.Time) (provider.StreamsResult, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.entries[key]
	if !ok || now.Sub(entry.fetchedAt) >= liveCacheTTL {
		return provider.StreamsResult{}, false
	}
	return entry.streams, true
}

func (c *liveCache) put(key string, streams provider.StreamsResult, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = make(map[string]liveEntry)
	}
	if len(c.entries) >= liveCacheMaxEntries {
		for k, e := range c.entries {
			if now.Sub(e.fetchedAt) >= liveCacheTTL {
				delete(c.entries, k)
			}
		}
		if len(c.entries) >= liveCacheMaxEntries {
			// Still full of live entries: drop one arbitrary entry. Map order is
			// random, which is fine for a backstop that should never be reached.
			for k := range c.entries {
				delete(c.entries, k)
				break
			}
		}
	}
	c.entries[key] = liveEntry{streams: streams, fetchedAt: now}
}

// liveStreams returns the channel's candidates, from the cache unless fresh is
// set. A transport failure is not cached.
func (h *Handler) liveStreams(ctx context.Context, card auth.AddonCardPayload, fresh bool) (provider.StreamsResult, error) {
	streamer, ok := h.Providers.(liveStreamer)
	if !ok {
		return provider.StreamsResult{}, errors.New("handler: provider client cannot list live streams")
	}
	key := liveKey(card.Provider, card.ID)
	if !fresh {
		if cached, hit := h.live.get(key, time.Now()); hit {
			return cached, nil
		}
	}
	callCtx, cancel := context.WithTimeout(ctx, liveResolveBudget)
	defer cancel()
	streams, err := streamer.LiveStreams(callCtx, card.Provider, card.ID)
	if err != nil {
		return provider.StreamsResult{}, err
	}
	h.live.put(key, streams, time.Now())
	return streams, nil
}

// liveCard verifies the token and requires it to name a live channel. It writes
// the error response itself.
func (h *Handler) liveCard(w http.ResponseWriter, r *http.Request) (auth.AddonCardPayload, bool) {
	payload, err := auth.VerifyAddonToken(h.jwtSecret(), r.PathValue("token"))
	if err != nil {
		httputil.ErrorCode(w, http.StatusBadRequest, httputil.CodeInvalidCardLink, "Kart bağlantısı geçersiz")
		return auth.AddonCardPayload{}, false
	}
	if !payload.Live || strings.TrimSpace(payload.Provider) == "" {
		// A signed, well-formed card that is simply not a channel: the TMDB route is
		// the one that answers it.
		httputil.ErrorCode(w, http.StatusNotFound, httputil.CodeNotLiveChannel, "Bu kart canlı bir kanal değil")
		return auth.AddonCardPayload{}, false
	}
	if h.Providers == nil {
		httputil.ErrorCode(w, http.StatusServiceUnavailable, httputil.CodePlaybackNotConfigured, "Oynatma servisi yapılandırılmamış")
		return auth.AddonCardPayload{}, false
	}
	return payload, true
}

// LiveSources serves GET /api/addons/{token}/sources: the channel's streams.
//
// The answer has the shape of /api/media/{id}/sources and, like it, carries no URL
// and no header values — only opaque ids for /api/stream/live/{token}/play.
func (h *Handler) LiveSources(w http.ResponseWriter, r *http.Request) {
	card, ok := h.liveCard(w, r)
	if !ok {
		return
	}
	streams, err := h.liveStreams(r.Context(), card, true)
	if err != nil {
		if r.Context().Err() != nil {
			return
		}
		h.writeLiveError(w, card, err)
		return
	}
	httputil.JSON(w, http.StatusOK, provider.NewSourcesResult(streams))
}

// LivePlay serves GET /api/stream/live/{token}/play?src=<source id>.
func (h *Handler) LivePlay(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserFromContext(r.Context())
	if user == nil {
		httputil.ErrorCode(w, http.StatusUnauthorized, httputil.CodeAuthenticationRequired, "İzlemek için giriş yapmalısınız")
		return
	}
	if h.Streamer == nil {
		httputil.ErrorCode(w, http.StatusServiceUnavailable, httputil.CodePlaybackNotConfigured, "Oynatma servisi yapılandırılmamış")
		return
	}
	card, ok := h.liveCard(w, r)
	if !ok {
		return
	}
	sourceID := strings.TrimSpace(r.URL.Query().Get("src"))
	if !validSourceID(sourceID) {
		httputil.ErrorCode(w, http.StatusBadRequest, httputil.CodeInvalidSourceId, "Geçersiz kaynak kimliği")
		return
	}

	candidate, err := h.liveCandidate(r.Context(), card, sourceID)
	if err != nil {
		if r.Context().Err() != nil {
			return
		}
		switch {
		case errors.Is(err, provider.ErrSourceGone):
			httputil.ErrorCode(w, http.StatusNotFound, httputil.CodeSourceGone, "Bu kaynak artık mevcut değil, kaynakları yenileyin")
		case errors.Is(err, provider.ErrSourceAmbiguous):
			httputil.ErrorCode(w, http.StatusConflict, httputil.CodeSourceStale,
				"Bu kaynak artık güncel değil, kaynak listesini yenileyin")
		default:
			h.writeLiveError(w, card, err)
		}
		return
	}

	// Same gate as /api/stream/play: the URL came out of a third party's answer.
	if err := h.Streamer.ValidateMediaURL(candidate.URL); err != nil {
		slog.Warn("live stream URL rejected by the media policy",
			"provider", candidate.Provider, "err", err)
		httputil.ErrorCode(w, http.StatusBadGateway, httputil.CodeSourceUrlForbidden, "Kaynak adresi güvenlik politikasına uymuyor")
		return
	}

	rememberProviderHeaders(candidate.Provider, candidate.Headers)
	filename := sanitizeFilename(card.Title)
	if filename == "" {
		filename = "canli-tv"
	}

	h.RecordProviderStart(candidate.Provider, candidate.Display, false)
	if candidate.Format == provider.FormatHLS || isPlaylistURL(candidate.URL) {
		h.serveRewrittenPlaylist(w, r, candidate, filename, false)
		return
	}

	cw := &countingResponseWriter{ResponseWriter: w}
	defer func() {
		if n := cw.BytesWritten(); n > 0 {
			h.RecordProviderTransfer(candidate.Provider, candidate.Display, n, false)
		}
	}()
	if err := h.Streamer.ProxyStream(cw, r, candidate.URL, proxy.StreamOptions{
		Filename: filename,
		Headers:  candidate.Headers,
		Range:    r.Header.Get("Range"),
	}); err != nil {
		slog.Warn("live playback proxy failed", "provider", candidate.Provider, "err", err)
	}
}

// liveCandidate finds the candidate behind a source id.
//
// The listing the viewer saw is tried first; on a miss the bundle is asked again,
// because a live URL that was re-issued between the list and the click has a new
// digest but the same provider and quality. That identity match mirrors
// provider.Client.Resolve: exactly one hit plays, several are ErrSourceAmbiguous
// (the row is out of date and the client should refresh), none is ErrSourceGone.
func (h *Handler) liveCandidate(ctx context.Context, card auth.AddonCardPayload, sourceID string) (provider.Candidate, error) {
	for _, fresh := range []bool{false, true} {
		streams, err := h.liveStreams(ctx, card, fresh)
		if err != nil {
			return provider.Candidate{}, err
		}
		for _, c := range streams.Candidates {
			if provider.SourceID(c) == sourceID {
				return c, nil
			}
		}
		if !fresh {
			// Cached and not found: one fresh ask below before concluding anything.
			continue
		}
		var matches []provider.Candidate
		want := sourceIdentity(sourceID)
		for _, c := range streams.Candidates {
			if sourceIdentity(provider.SourceID(c)) == want {
				matches = append(matches, c)
			}
		}
		switch len(matches) {
		case 1:
			return matches[0], nil
		case 0:
			return provider.Candidate{}, provider.ErrSourceGone
		default:
			return provider.Candidate{}, provider.ErrSourceAmbiguous
		}
	}
	return provider.Candidate{}, provider.ErrSourceGone
}

// sourceIdentity is a source id without its URL digest: "provider:quality".
func sourceIdentity(id string) string {
	if i := strings.LastIndexByte(id, ':'); i >= 0 {
		return id[:i]
	}
	return id
}

// writeLiveError maps a bundle failure onto the same vocabulary /sources uses.
func (h *Handler) writeLiveError(w http.ResponseWriter, card auth.AddonCardPayload, err error) {
	slog.Warn("live channel resolve failed", "provider", card.Provider, "err", err)
	switch {
	case errors.Is(err, provider.ErrTimeout):
		httputil.ErrorCode(w, http.StatusGatewayTimeout, httputil.CodeChannelTimeout, "Kanal zamanında çözümlenemedi, lütfen tekrar deneyin")
	case errors.Is(err, provider.ErrUnavailable):
		httputil.ErrorCode(w, http.StatusServiceUnavailable, httputil.CodeProviderUnavailable, "Sağlayıcı servisine ulaşılamıyor, lütfen birkaç dakika sonra tekrar deneyin")
	default:
		httputil.ErrorCode(w, http.StatusBadGateway, httputil.CodeChannelResolutionFailed, "Kanal şu anda çözümlenemedi")
	}
}
