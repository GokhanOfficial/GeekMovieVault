package handler

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"geekmovievault/internal/auth"
	"geekmovievault/internal/catalog"
	"geekmovievault/internal/httputil"
	"geekmovievault/internal/middleware"
	"geekmovievault/internal/provider"
	"geekmovievault/internal/proxy"
)

// Playback: GET /api/stream/play, GET /api/stream/direct and GET /api/stream/hls.
//
// The pair exists because a browser cannot fetch an HLS chain by itself, and the
// two routes look redundant only until you follow one request through:
//
//   - /api/stream/play takes a source id from /api/media/{id}/sources plus the
//     media identity, re-resolves the candidate server-side, and answers either
//     the bytes (MP4) or a rewritten playlist (HLS). It is the only entry point,
//     so it is the only place a provider URL is resolved.
//   - /api/stream/hls takes one signed upstream URL and fetches it. Every resource
//     line of the playlist /play produced points here, because the browser cannot
//     fetch the CDN itself: it is cross-origin with no CORS header, and a
//     text/html response on our own origin is exactly the session-riding
//     primitive config.IsMediaContentType exists to stop.
//
// The second route cannot use the session — a <video> element fetching a segment
// sends no Authorization header — so the signature IS its authentication. That is
// why the signature binds the URL, the expiry and the provider tag, and why it
// expires after auth.DefaultHLSURLTTL (4 hours).
//
// /api/stream/direct is the third, and the only one that hands the provider URL
// itself to the caller. It exists for download managers; see its own comment for
// what it costs and why the invariant is broken there and nowhere else.

const (
	// playResolveBudget is how long resolving one source may take. It is longer
	// than /sources' own budget on purpose: the user has already clicked play and
	// is watching a spinner, so waiting beats failing.
	playResolveBudget = 30 * time.Second

	// maxPlaylistBytes caps a manifest we are willing to read and rewrite. A real
	// master playlist is a few KiB and even a 2000-segment media playlist is
	// ~200 KiB; anything approaching this cap is not a playlist we should parse.
	maxPlaylistBytes = 1 << 20 // 1 MiB

	// maxSourceIDLength bounds `src` before it is split, so a megabyte of colons is
	// rejected without allocating in proportion to it.
	maxSourceIDLength = 200

	// hlsFetchBudget bounds one inner request. Segments are small and served from a
	// CDN; a slow one must not hold a connection for a whole request budget.
	hlsFetchBudget = 30 * time.Second
)

// Play serves GET /api/stream/play.
func (h *Handler) Play(w http.ResponseWriter, r *http.Request) {
	user, scope := middleware.RequireViewer(w, r)
	if user == nil {
		return
	}

	target, ok := h.resolvePlayTarget(w, r, scope)
	if !ok {
		return
	}
	mediaID, candidate := target.id, target.candidate
	cw := &countingResponseWriter{ResponseWriter: w}
	w = cw
	defer func() {
		if cw.status == http.StatusBadGateway {
			h.ready.fail(target.title, target.sourceID)
		}
	}()

	download := r.URL.Query().Get("download") == "1"
	filename := filenameFor(mediaID, candidate.URL)

	// One download log row per (user, media, type) inside 12 h, as before, kept for
	// HLS too: the log is what the admin panel counts, and "watched" is the same
	// event whether the bytes arrived as segments or as one file.
	//
	// The id has to reach a StreamOptions.LogID or the row is written and never
	// updated: `bytes_transferred` stays 0, `completed` stays 0, and
	// handler/admin.go sums that column for the dashboard's transfer total. This
	// call used to discard the id entirely, which made the whole log a table of
	// zeroes and left updateDownloadLog as dead code.
	var logID int
	if download {
		logID = h.createOrFetchDownloadLog(user.ID, mediaID.String(), string(mediaID.Type))
	}

	// Record the provider's headers for the inner requests this manifest is about
	// to generate: the playlist goes out with URLs pointing at /api/stream/hls, and
	// that route only has a signed provider tag to look them up by.
	h.rememberProviderHeaders(candidate.Provider, candidate.Headers)

	if candidate.Format == provider.FormatHLS || isPlaylistURL(candidate.URL) {
		if logID > 0 {
			h.Streamer.RecordBytes(logID, 0)
		}
		h.recordPlayStart(user.ID, target, download)
		h.serveRewrittenPlaylist(w, r, candidate, filename, download)
		return
	}

	// Non-HLS (MP4/MKV) requested as realtime remuxed HLS for in-browser playback.
	if !download && r.URL.Query().Get("hls") == "1" {
		h.recordPlayStart(user.ID, target, false)
		h.ServeRemuxHLS(w, r, candidate)
		return
	}

	// MP4 and anything else: the byte path, unchanged. Range, the stall watchdog
	// and the content-type substitution all come from the streamer.
	h.recordPlayStart(user.ID, target, download)
	defer func() {
		if n := cw.BytesWritten(); n > 0 {
			h.RecordProviderTransfer(candidate.Provider, candidate.Display, n, download)
		}
	}()
	if err := h.Streamer.ProxyStream(cw, r, candidate.URL, proxy.StreamOptions{
		Download: download,
		Filename: filename,
		Headers:  candidate.Headers,
		Range:    r.Header.Get("Range"),
		LogID:    logID,
	}); err != nil {
		// ProxyStream has written a response for every case it errors on; this is
		// the log line, not a second response.
		slog.Warn("playback proxy failed", "id", mediaID.String(), "err", err)
	}
}

// playTarget is one resolved play request.
type playTarget struct {
	id        catalog.ID
	title     titleKey
	sourceID  string // as the client asked for it
	candidate provider.Candidate
}

// resolvePlayTarget runs everything /play and /stream/direct must agree on: the
// session, the query shape, the resolve, and the media policy check. It writes the
// error response itself and returns ok=false.
//
// Shared rather than copied because the two routes are the same decision with two
// different outputs — bytes versus a redirect. A second copy of this block would
// drift the first time one of them learned a new failure (it already has: the
// 409 source_stale branch), and the drift would be a security hole in the route
// that handed out raw URLs.
//
// scope is the title a shared link was made for, nil for a signed-in user. Being here,
// it is checked on every route that resolves a title.
func (h *Handler) resolvePlayTarget(w http.ResponseWriter, r *http.Request, scope *auth.StreamScope) (playTarget, bool) {
	if h.Providers == nil || h.Streamer == nil {
		httputil.ErrorCode(w, http.StatusServiceUnavailable, httputil.CodePlaybackNotConfigured, "Oynatma servisi yapılandırılmamış")
		return playTarget{}, false
	}

	sourceID := strings.TrimSpace(r.URL.Query().Get("src"))
	if !validSourceID(sourceID) {
		httputil.ErrorCode(w, http.StatusBadRequest, httputil.CodeInvalidSourceId, "Geçersiz kaynak kimliği")
		return playTarget{}, false
	}

	// The source id alone cannot rebuild the StreamRequest: it says which
	// candidate, not which title. The sidecar is stateless and provider URLs are
	// re-signed per request, so once a candidate is no longer ready, playback has to
	// resolve it again, and that needs the media identity.
	mediaID, season, episode, ok := h.parsePlayIdentity(w, r)
	if !ok {
		return playTarget{}, false
	}
	if scope != nil && *scope != (auth.StreamScope{MediaID: mediaID.String(), Season: season, Episode: episode}) {
		middleware.WriteLinkForbidden(w)
		return playTarget{}, false
	}

	ctx, cancel := context.WithTimeout(r.Context(), playResolveBudget)
	defer cancel()

	title := playTitleKey(mediaID, season, episode)
	epoch := h.ready.begin()
	candidate, found, failed := h.ready.get(title, sourceID)
	var err error
	if !found {
		// Use the listing's pool without reserving exploration slots.
		streamReq := h.streamRequestFor(ctx, title.tmdbID, title.mediaType, season, episode, false)
		streamReq.Fresh = failed
		if candidate, err = h.Providers.Resolve(ctx, streamReq, sourceID); err == nil {
			h.ready.put(epoch, title, sourceID, candidate, time.Now().Add(resolvedSourceTTL))
		}
	}
	if err != nil {
		switch {
		case errors.Is(err, provider.ErrSourceGone):
			// The honest answer: the provider re-signed its URLs between the list
			// and the click, so the id no longer names anything. The client's
			// recovery is to ask /sources again.
			slog.Info("playback source expired", "id", mediaID.String())
			httputil.ErrorCode(w, http.StatusNotFound, httputil.CodeSourceGone, "Bu kaynak artık mevcut değil, kaynakları yenileyin")
		case errors.Is(err, provider.ErrSourceAmbiguous):
			// The id still names a provider and a quality, but the fresh fan-out
			// carries several streams there: the row is out of date, not gone. 409 with
			// a stable code is what the client can act on — refresh the source list and
			// let the viewer click again. A 404 would say the row vanished while it is
			// still on screen, and there is no recovery from that.
			//
			// ErrorCode, not Error, for the code alone: this is the one branch on this
			// route a client branches on programmatically. The other branches keep
			// today's shape.
			slog.Info("playback source stale", "id", mediaID.String())
			httputil.ErrorCode(w, http.StatusConflict, httputil.CodeSourceStale,
				"Bu kaynak artık güncel değil, kaynak listesini yenileyin")
		case errors.Is(err, provider.ErrUnavailable):
			slog.Warn("playback resolve unavailable", "id", mediaID.String(), "err", err)
			httputil.ErrorCode(w, http.StatusServiceUnavailable, httputil.CodeProviderUnavailable, "Sağlayıcı servisine ulaşılamıyor, lütfen birkaç dakika sonra tekrar deneyin")
		case errors.Is(err, provider.ErrTimeout):
			slog.Warn("playback resolve timed out", "id", mediaID.String())
			httputil.ErrorCode(w, http.StatusGatewayTimeout, httputil.CodeSourceTimeout, "Kaynak zamanında çözümlenemedi, lütfen tekrar deneyin")
		case errors.Is(err, provider.ErrBadRequest):
			slog.Warn("playback resolve rejected", "id", mediaID.String(), "err", err)
			httputil.ErrorCode(w, http.StatusBadRequest, httputil.CodePlaybackRequestRejected, "Bu içerik için oynatma isteği reddedildi")
		default:
			slog.Warn("playback resolve failed", "id", mediaID.String(), "err", err)
			httputil.ErrorCode(w, http.StatusBadGateway, httputil.CodeSourceResolutionFailed, "Kaynak çözümlenemedi")
		}
		return playTarget{}, false
	}

	// The URL came out of a third party's answer, so it goes through the same
	// policy as any other media fetch. This is the earliest place it can be
	// checked; the streamer re-checks the host before replaying the headers.
	if err := h.Streamer.ValidateMediaURL(candidate.URL); err != nil {
		slog.Warn("resolved stream URL rejected by the media policy",
			"id", mediaID.String(), "provider", candidate.Provider, "err", err)
		httputil.ErrorCode(w, http.StatusBadGateway, httputil.CodeSourceUrlForbidden, "Kaynak adresi güvenlik politikasına uymuyor")
		return playTarget{}, false
	}

	return playTarget{mediaID, title, sourceID, candidate}, true
}

// parsePlayIdentity reads which title, and which episode of it, a request names from
// `media`, `type`, `season` and `episode`. It writes the error response itself.
//
// A stream token is minted and checked through this one function, so a link cannot be
// valid for something other than what the play routes then resolve.
func (h *Handler) parsePlayIdentity(w http.ResponseWriter, r *http.Request) (id catalog.ID, season, episode int, ok bool) {
	q := r.URL.Query()
	id, ok = h.parseMediaID(w, q.Get("media"), q.Get("type"))
	if !ok {
		return catalog.ID{}, 0, 0, false
	}
	season = parseIntParam(r, "season", 0)
	episode = parseIntParam(r, "episode", 0)
	switch {
	case season < 0 || episode < 0:
		httputil.ErrorCode(w, http.StatusBadRequest, httputil.CodePositiveEpisodeRequired, "season ve episode pozitif olmalıdır")
	case (season > 0) != (episode > 0):
		httputil.ErrorCode(w, http.StatusBadRequest, httputil.CodeEpisodePairRequired, "season ve episode birlikte verilmelidir")
	case season > 0 && id.Type == catalog.TypeMovie:
		httputil.ErrorCode(w, http.StatusBadRequest, httputil.CodeMovieEpisodeForbidden, "Bir film için season/episode verilemez")
	default:
		return id, season, episode, true
	}
	return catalog.ID{}, 0, 0, false
}

// Direct serves GET /api/stream/direct — the resolved provider URL itself, handed
// to the caller so a download manager can fetch it.
//
// THIS ROUTE DELIBERATELY BREAKS THE PACKAGE'S CENTRAL INVARIANT, at the user's
// explicit instruction ("m3u'da proxied yapmaya gerek yok, kullanıcı IDM gibi bir
// uygulama kullanıyorsa indirip bilgisayarında çalıştırır"). Everywhere else a
// provider URL is server-side only. Here it is revealed in exactly two places, both
// on this handler, both behind the session, the shared stream rate limit and one
// download_logs row:
//
//   - the `Location` header of a 302 (the default), and
//   - the `{"url": …}` body of a 200 when `?as=json` is given.
//
// The JSON mode is not a convenience. A `fetch` with `redirect: 'manual'` yields an
// opaque response with no readable `Location`, and `redirect: 'follow'` would make
// the browser start downloading the film just to learn its address. The copy button
// therefore cannot use the 302, and this is the only response body anywhere in the
// API that contains a provider URL.
//
// Two modes on one handler, not two handlers, so the session check, the resolve,
// the media policy and the error vocabulary cannot drift between them.
//
// ACCEPTED COST, stated because it is the reason each row keeps two actions: a URL
// handed to a download manager travels WITHOUT the provider's Referer/Cookie, and
// several providers 403 without them (e.g. requiring
// `Referer: https://player.example/`). That is what the proxied `İndir` on the same
// row is for.
//
// Not a 301: a permanent redirect lets a browser or a proxy cache a signed,
// expiring CDN URL and hand it to somebody else later. `no-store` says the same
// thing to the caches that read headers.
func (h *Handler) Direct(w http.ResponseWriter, r *http.Request) {
	user, scope := middleware.RequireViewer(w, r)
	if user == nil {
		return
	}

	target, ok := h.resolvePlayTarget(w, r, scope)
	if !ok {
		return
	}
	mediaID, candidate := target.id, target.candidate

	// One row per (user, media, type) per 12 h, via the same helper /play uses so
	// the panel's counts stay one vocabulary. The obvious test — two presses, two
	// rows — would fail, because that helper is find-or-create and the dedup window
	// is the existing contract the dashboard's "downloads" number is built on.
	//
	// The id is deliberately discarded rather than passed on as a LogID: this
	// endpoint transfers no bytes through this server, so `bytes_transferred` stays
	// at the 0 the insert writes. Filling in the CDN's size would corrupt the
	// transfer total the panel sums, and there is no observation here to fill it
	// from. The row records that the press happened, which is what it is for.
	_ = h.createOrFetchDownloadLog(user.ID, mediaID.String(), string(mediaID.Type))

	// The media id and the provider, never the URL: a query string on a third-party
	// CDN link can carry a session token of its own (logSafeURL exists for the one
	// place a URL must be logged, and this is not it).
	slog.Info("direct link issued",
		"id", mediaID.String(), "provider", candidate.Provider, "format", candidate.Format)

	hdr := w.Header()
	hdr.Set("Cache-Control", "no-store")

	if r.URL.Query().Get("as") == "json" {
		// The one body in this API that carries a provider URL. Written with
		// json.NewEncoder rather than a struct so there is no second type a later
		// field could be added to by accident.
		hdr.Set("Content-Type", "application/json; charset=utf-8")
		hdr.Set("X-Content-Type-Options", "nosniff")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]string{"url": candidate.URL})
		return
	}

	// Both formats redirect. The format only changes what the caller's tool does
	// with the URL — an m3u8 is fetched as a playlist, an mp4 as a file — so
	// branching here would only add a way for the two to disagree.
	hdr.Set("Location", candidate.URL)
	w.WriteHeader(http.StatusFound)
}

// serveRewrittenPlaylist fetches a playlist, rewrites it and answers it.
func (h *Handler) serveRewrittenPlaylist(w http.ResponseWriter, r *http.Request, candidate provider.Candidate, filename string, download bool) {
	ctx, cancel := context.WithTimeout(r.Context(), hlsFetchBudget)
	defer cancel()

	body, finalURL, err := h.Streamer.FetchOnceWithURL(ctx, candidate.URL, candidate.Headers, maxPlaylistBytes)
	if err != nil {
		slog.Warn("playlist fetch failed", "provider", candidate.Provider, "err", err)
		httputil.ErrorCode(w, http.StatusBadGateway, httputil.CodePlaylistFetchFailed, "Oynatma listesi alınamadı")
		return
	}
	if finalURL == "" {
		finalURL = candidate.URL
	}

	h.writeRewrittenPlaylist(w, body, finalURL, candidate.Provider, filename, download,
		auth.HLSURLExpiry(auth.DefaultHLSURLTTL))
}

// writeRewrittenPlaylist rewrites a manifest and writes it as the response.
//
// Shared by the two playlist routes because they must answer identically — same
// type, same caching rule, same failure mode — and because the second one reuses
// the parent's expiry rather than minting a new one.
func (h *Handler) writeRewrittenPlaylist(w http.ResponseWriter, body []byte, baseURL, providerID, filename string, download bool, expiry int64) {
	rewritten, refs, err := proxy.RewriteHLS(body, h.hlsRewriteContext(baseURL, expiry, providerID))
	if err != nil {
		// Not a playlist: a provider error page, a captive portal, a JSON error.
		// 502 is the honest answer — the player's "stream failed" is true.
		slog.Warn("upstream did not return a playlist",
			"provider", providerID, "err", err, "bytes", len(body))
		httputil.ErrorCode(w, http.StatusBadGateway, httputil.CodeMissingPlaylist, "Sağlayıcı oynatma listesi döndürmedi")
		return
	}

	// Record every host this manifest named (plus the manifest's own final host),
	// so the segments' requests may carry the provider's headers while anything
	// else may not.
	h.rememberManifestHosts(providerID, append(refs, baseURL))

	hdr := w.Header()
	hdr.Set("Content-Type", "application/vnd.apple.mpegurl; charset=utf-8")
	// A playlist carries time-limited signed URLs, so caching it would hand a
	// later viewer stale or expired signatures.
	hdr.Set("Cache-Control", "no-store")
	hdr.Set("X-Content-Type-Options", "nosniff")
	if download {
		hdr.Set("Content-Disposition", proxy.ContentDisposition("attachment", filename+".m3u8"))
	} else {
		hdr.Set("Content-Disposition", proxy.ContentDisposition("inline", filename))
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(rewritten)
}

// HLS serves GET /api/stream/hls — one inner URL of a rewritten playlist.
//
// Authentication here is the signature, not the session: a <video> element
// fetching a segment cannot attach an Authorization header, and the signature was
// issued by this process for this exact URL, expiry and provider within
// auth.DefaultHLSURLTTL. It is therefore not an open proxy — an unsigned request is refused,
// and a signed one can only name a URL this server already decided to fetch.
//
// The nil check on h.Streamer sits AFTER authentication and BEFORE the first use of
// the field, and both halves of that placement are load-bearing.
//
// After, because the signature is this route's authentication: answering 503 to an
// unsigned request would tell an anonymous caller whether a deployment has proxy
// streaming configured, and it would break the rule stated below — an unsigned request
// is refused with 403 regardless of what else is wrong. (A test pins exactly that.)
//
// Before, because the old position was one line too late: the media-policy check
// dereferences h.Streamer, so a deployment with proxy streaming disabled answered a
// validly signed request with a nil-pointer panic inside the recovered handler (a 500)
// instead of the 503 this check exists to produce. The field is nil in exactly that
// configuration — the same 503 issued elsewhere in this file is the evidence that it is
// a supported one.
func (h *Handler) HLS(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()

	encoded := q.Get("u")
	providerID := q.Get("p")
	sig := q.Get("k")
	expiry, err := strconv.ParseInt(q.Get("e"), 10, 64)
	if err != nil || encoded == "" || !auth.IsValidHLSTokenFormat(sig) {
		httputil.ErrorCode(w, http.StatusForbidden, httputil.CodeInvalidLink, "Geçersiz bağlantı")
		return
	}

	// Signature first, then expiry, then the URL policy. Checking the policy first
	// would let an anonymous caller use this route to probe which hosts this
	// deployment can reach, one 403/400 at a time.
	if !auth.VerifyHLSSignature(h.Config.JWTSecret, encoded, sig, expiry, providerID) {
		slog.Warn("hls request with an invalid signature", "provider", providerID)
		httputil.ErrorCode(w, http.StatusForbidden, httputil.CodeInvalidLink, "Geçersiz bağlantı")
		return
	}
	if auth.HLSExpired(expiry, time.Now()) {
		// Normal, not suspicious: the player reloaded a cached playlist. The
		// client's recovery is a fresh /api/stream/play.
		httputil.ErrorCode(w, http.StatusForbidden, httputil.CodeLinkExpired, "Bağlantının süresi doldu, oynatmayı yeniden başlatın")
		return
	}

	decoded, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		httputil.ErrorCode(w, http.StatusForbidden, httputil.CodeInvalidLink, "Geçersiz bağlantı")
		return
	}
	target := string(decoded)

	// First use of the Streamer is ValidateMediaURL, two lines down.
	if h.Streamer == nil {
		httputil.ErrorCode(w, http.StatusServiceUnavailable, httputil.CodePlaybackNotConfigured, "Oynatma servisi yapılandırılmamış")
		return
	}
	if err := h.Streamer.ValidateMediaURL(target); err != nil {
		slog.Warn("hls URL rejected by the media policy", "provider", providerID, "err", err)
		httputil.ErrorCode(w, http.StatusForbidden, httputil.CodeLinkForbidden, "Bağlantıya izin verilmiyor")
		return
	}

	// `m=1` marks a reference the parent playlist named as another playlist. It
	// changes nothing about what may be fetched — that is decided by the signature
	// and the media policy — only whether the answer is rewritten or relayed.
	if q.Get("m") == "1" || isPlaylistURL(target) {
		h.serveNestedPlaylist(w, r, target, providerID, expiry)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), hlsFetchBudget)
	defer cancel()

	// ProxyStream reads r.Context() for cancellation, so the budget has to reach
	// it through the request rather than as a separate argument.
	cw := &countingResponseWriter{ResponseWriter: w}
	defer func() {
		if n := cw.BytesWritten(); n > 0 {
			h.RecordProviderTransfer(providerID, "", n, false)
		}
	}()
	if err := h.Streamer.ProxyStream(cw, r.WithContext(ctx), target, proxy.StreamOptions{
		Filename: filenameFromURL(target),
		Headers:  h.providerHeadersFor(providerID, target),
		Range:    r.Header.Get("Range"),
	}); err != nil {
		slog.Debug("hls segment proxy failed", "err", err)
	}
}

// serveNestedPlaylist fetches and rewrites a variant playlist.
func (h *Handler) serveNestedPlaylist(w http.ResponseWriter, r *http.Request, targetURL, providerID string, parentExpiry int64) {
	ctx, cancel := context.WithTimeout(r.Context(), hlsFetchBudget)
	defer cancel()

	body, finalURL, err := h.Streamer.FetchOnceWithURL(ctx, targetURL, h.providerHeadersFor(providerID, targetURL), maxPlaylistBytes)
	if err != nil {
		slog.Warn("nested playlist fetch failed", "provider", providerID, "err", err)
		httputil.ErrorCode(w, http.StatusBadGateway, httputil.CodePlaylistFetchFailed, "Oynatma listesi alınamadı")
		return
	}
	if finalURL == "" {
		finalURL = targetURL
	}

	// Reuse the parent's expiry rather than minting a new one: a player that
	// reloads a variant playlist every 30 s would otherwise extend its own
	// lifetime indefinitely, which is exactly what the expiry exists to prevent.
	h.writeRewrittenPlaylist(w, body, finalURL, providerID, filenameFromURL(finalURL), false, parentExpiry)
}

// Build the fixed query fields once per playlist, preserving url.Values
// ordering. The manifest flag is outside the signed message.
func (h *Handler) hlsRewriteContext(baseURL string, expiry int64, providerID string) proxy.RewriteContext {
	sign := auth.NewHLSURLSigner(h.Config.JWTSecret, expiry, providerID)
	prefix := "/api/stream/hls?e=" + strconv.FormatInt(expiry, 10) + "&k="
	fields := "&p=" + url.QueryEscape(providerID) + "&u="
	makeURL := func(middle string) func(string) string {
		return func(absolute string) string {
			encoded, token := sign(absolute)
			var b strings.Builder
			b.Grow(len(prefix) + len(token) + len(middle) + len(encoded))
			b.WriteString(prefix)
			b.Write(token[:])
			b.WriteString(middle)
			b.Write(encoded)
			return b.String()
		}
	}
	return proxy.RewriteContext{BaseURL: baseURL, Sign: makeURL(fields), SignManifest: makeURL("&m=1" + fields)}
}

// validSourceID checks the opaque id without trusting its content.
//
// The id is provider:quality:hash (see provider.SourceID). Exactly three segments,
// and the first two must be the lowercase slugs the sidecar emits: an id with
// anything else in those positions never came from this server, and forwarding it
// would spend a fan-out request only to learn that.
func validSourceID(id string) bool {
	if id == "" || len(id) > maxSourceIDLength {
		return false
	}
	parts := strings.Split(id, ":")
	if len(parts) != 3 {
		return false
	}
	for _, p := range parts[:2] {
		if p == "" || len(p) > 64 {
			return false
		}
		for _, r := range p {
			if !lowerAlphaNum(r) && r != '-' {
				return false
			}
		}
	}
	hash := parts[2]
	if hash == "" || len(hash) > 64 {
		return false
	}
	for _, r := range hash {
		if !lowerAlphaNum(r) {
			return false
		}
	}
	return true
}

func lowerAlphaNum(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9')
}

// isPlaylistURL reports whether a URL's path names an HLS playlist.
//
// The extension is only ever a hint: it is wrong in both directions in the real
// data (some CDNs serve MPEG-TS segments with a .html extension, and some CDNs
// serve manifests with no extension at all). The authoritative answer travels in
// the `m` flag, put there by the playlist that named the URL.
func isPlaylistURL(rawURL string) bool {
	u, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	return strings.HasSuffix(strings.ToLower(path.Ext(u.Path)), ".m3u8")
}

// filenameFor picks the download name for a play request.
//
// The media id is the only identity this handler has — the detail payload lives on
// the detail route — and it is a better name than a CDN hash. It goes through the
// sanitiser because the id's separator is a colon, which is not a legal filename
// character on Windows.
func filenameFor(id catalog.ID, rawURL string) string {
	if name := extractOriginalFilename(rawURL); name != "" {
		return name
	}
	return sanitizeFilename(id.String())
}

// filenameFromURL derives a name from an upstream URL, falling back to a neutral
// one when the path carries nothing usable (the normal case for a CDN segment).
func filenameFromURL(rawURL string) string {
	if name := extractOriginalFilename(rawURL); name != "" {
		return name
	}
	return "video"
}

// --- provider header registry ---

// providerHeaderTTL bounds how long a provider's request headers stay reachable
// after the manifest that named them was issued.
//
// It equals the URL expiry: once every inner URL has expired, holding the
// credentials any longer would only keep a secret for a manifest nobody can
// request.
const providerHeaderTTL = auth.DefaultHLSURLTTL

// maxProviderEntries bounds the registry, sized for multi-manifest pools.
const maxProviderEntries = 512

// providerRegistry is the store the inner route reads.
//
// The signature carries a provider TAG rather than the headers themselves: headers
// can be kilobytes, a playlist line can be fetched thousands of times, and putting
// them in a URL would put a Cookie into the browser's network log. The tag is
// signed, so it cannot be swapped for another provider's, and the headers never
// leave the server.
//
// IT IS KEYED BY PROVIDER, NOT BY USER, AND THAT IS AN ASSUMPTION WORTH SAYING
// OUT LOUD. Two viewers playing the same provider share one entry, so whoever
// played most recently decides which headers the other viewer's in-flight
// segments carry. That is correct exactly while a provider's headers are the same
// for everyone — true of the measured CDNs, whose Referer names the site rather
// than a session — and wrong the moment one of them issues a Cookie tied to a
// visitor. The fix at that point is a per-play nonce in the signed tag; it is not
// done here because it would cost a registry entry per playback for a property no
// current bundle needs.
type providerRegistry struct {
	mu      sync.Mutex
	entries map[string]providerEntry
}

type providerEntry struct {
	headers map[string]string
	// hosts is the set of hostnames this provider's manifests named. Only these
	// may receive the headers: a provider's Referer belongs to its own CDN, not to
	// whatever host a scraped page happened to name.
	hosts     map[string]bool
	expiresAt time.Time
}

// rememberProviderHeaders stores a resolved candidate's headers.
func (h *Handler) rememberProviderHeaders(providerID string, headers map[string]string) {
	if providerID == "" || len(headers) == 0 {
		return
	}
	copied := make(map[string]string, len(headers))
	for k, v := range headers {
		copied[k] = v
	}
	h.providerHeaders.put(providerID, copied, nil)
}

// rememberManifestHosts records the hosts a manifest named, so the inner route may
// replay the provider's headers towards exactly those.
func (h *Handler) rememberManifestHosts(providerID string, absoluteURLs []string) {
	if providerID == "" || len(absoluteURLs) == 0 {
		return
	}
	hosts := make(map[string]bool, len(absoluteURLs))
	for _, raw := range absoluteURLs {
		u, err := url.Parse(raw)
		if err != nil {
			continue
		}
		if host := strings.ToLower(u.Hostname()); host != "" {
			hosts[host] = true
		}
	}
	if len(hosts) == 0 {
		return
	}
	h.providerHeaders.put(providerID, nil, hosts)
}

// providerHeadersFor returns the headers to send to one upstream URL.
//
// Empty unless the provider's manifest named that host. The set is recorded at
// rewrite time, so it is exactly the hosts the playlist told us about — the
// some CDN chains rotate hosts (e.g. cdn1..5.example) per segment, which is why "the
// manifest's own host" would not be enough — and nothing wider. A signed URL
// pointing anywhere else therefore travels without the Referer.
func (h *Handler) providerHeadersFor(providerID, rawURL string) map[string]string {
	host := ""
	if u, err := url.Parse(rawURL); err == nil {
		host = strings.ToLower(u.Hostname())
	}
	if !h.providerHeaders.hostNamed(providerID, host) {
		return nil
	}
	return h.providerHeaders.headers(providerID)
}

// put records headers, hosts, or both for one provider.
func (r *providerRegistry) put(providerID string, headers map[string]string, hosts map[string]bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := time.Now()
	// Reclaim expired entries on write; the map is small and this is the only place
	// it grows.
	for k, v := range r.entries {
		if now.After(v.expiresAt) {
			delete(r.entries, k)
		}
	}
	if r.entries == nil {
		r.entries = make(map[string]providerEntry, 8)
	}
	entry, exists := r.entries[providerID]
	if !exists && len(r.entries) >= maxProviderEntries {
		var oldestKey string
		var oldestExp time.Time
		for k, v := range r.entries {
			if oldestKey == "" || v.expiresAt.Before(oldestExp) {
				oldestKey = k
				oldestExp = v.expiresAt
			}
		}
		if oldestKey != "" {
			delete(r.entries, oldestKey)
		}
	}
	if headers != nil {
		entry.headers = headers
	}
	if hosts != nil {
		if entry.hosts == nil {
			entry.hosts = make(map[string]bool, len(hosts))
		}
		for host := range hosts {
			entry.hosts[host] = true
		}
	}
	entry.expiresAt = now.Add(providerHeaderTTL)
	r.entries[providerID] = entry
}

// headers returns a copy of the provider's headers if it is known and unexpired.
//
// The copy matters: the caller attaches these to an http request, and a shared map
// rewritten by one request would corrupt the next.
func (r *providerRegistry) headers(providerID string) map[string]string {
	r.mu.Lock()
	defer r.mu.Unlock()
	entry, ok := r.entries[providerID]
	if !ok || time.Now().After(entry.expiresAt) || len(entry.headers) == 0 {
		return nil
	}
	out := make(map[string]string, len(entry.headers))
	for k, v := range entry.headers {
		out[k] = v
	}
	return out
}

// hostNamed reports whether this provider's manifests named a host, which is the
// condition for replaying its request headers there.
func (r *providerRegistry) hostNamed(providerID, host string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	entry, ok := r.entries[providerID]
	if !ok || time.Now().After(entry.expiresAt) {
		return false
	}
	return entry.hosts[host]
}
