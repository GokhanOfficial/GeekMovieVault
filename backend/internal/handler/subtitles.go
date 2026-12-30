package handler

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"geekmovievault/internal/auth"
	"geekmovievault/internal/catalog"
	"geekmovievault/internal/httputil"
	"geekmovievault/internal/manifests"
	"geekmovievault/internal/middleware"
)

const (
	subtitleListBudget   = 10 * time.Second
	subtitleProxyBudget  = 15 * time.Second
	maxSubtitleBytes     = 4 << 20 // 4 MiB
	maxSubtitleURLCache  = 1024
	maxSubtitleBodyCache = 128
	subtitleBodyTTL      = 30 * time.Minute
	maxSubtitleListCache = 128
	subtitleListTTL      = 5 * time.Minute
)

// SubtitleTrackOut is one subtitle track returned to the browser by
// GET /api/media/media/{mediaID}/subtitles.
//
// URL is ALWAYS a same-origin signed proxy URL (/api/stream/subtitle?id=...&e=...&k=...),
// never the upstream addon URL.
type SubtitleTrackOut struct {
	ID      string `json:"id"`
	Lang    string `json:"lang"`
	SrcLang string `json:"srclang"`
	Label   string `json:"label"`
	Release string `json:"release"`
	Source  string `json:"source"`
	URL     string `json:"url"`
}

// SubtitlesOut is the response of GET /api/media/media/{mediaID}/subtitles.
type SubtitlesOut struct {
	Subtitles []SubtitleTrackOut `json:"subtitles"`
	Count     int                `json:"count"`
}

func (h *Handler) subtitleClient() *manifests.SubtitleClient {
	if h.SubtitleClient != nil {
		return h.SubtitleClient
	}
	h.subtitleMu.Lock()
	defer h.subtitleMu.Unlock()
	if h.builtSubtitleClient == nil {
		h.builtSubtitleClient = manifests.NewSubtitleClient(h.Config)
	}
	return h.builtSubtitleClient
}

// Only the addon result is shared. Each response registers and signs the
// upstream URLs again. Keep credentials out of the cache key.
func (h *Handler) subtitleTracks(ctx context.Context, id catalog.ID, season, episode int, entries []manifests.Entry) []manifests.SubtitleTrack {
	digest := sha256.New()
	for _, e := range entries {
		fmt.Fprintf(digest, "%q %q %q %q\n", e.ID, e.URL, e.Label, e.LastSHA256)
	}
	key := fmt.Sprintf("%s/%d/%d/%x", id.String(), season, episode, digest.Sum(nil))
	if tracks, ok := h.subtitleLists.Get(key); ok {
		return tracks
	}
	result := h.subtitleFlights.DoChan(key, func() (any, error) {
		if tracks, ok := h.subtitleLists.Get(key); ok {
			return tracks, nil
		}
		// A closing tab must not abort the other readers' shared request.
		base := h.SyncBase
		if base == nil {
			base = context.WithoutCancel(ctx)
		}
		lookup, cancel := context.WithTimeout(base, subtitleListBudget)
		started := time.Now()
		imdb := h.resolveIMDbID(lookup, id)
		if imdb == "" {
			cancel()
			return []manifests.SubtitleTrack(nil), nil
		}
		// The flight releases all current callers together. Store the partial
		// result before release so later readers cannot duplicate pending work.
		first := make(chan []manifests.SubtitleTrack, 2)
		go func() {
			defer cancel()
			publish := func(tracks []manifests.SubtitleTrack) {
				if lookup.Err() == nil {
					h.cacheSubtitleList(key, tracks)
				}
				first <- tracks
			}
			tracks := h.subtitleClient().FetchProgress(lookup, entries, manifests.SubtitleQuery{
				MediaType: string(id.Type), IMDbID: imdb, Season: season, Episode: episode,
			}, 2500*time.Millisecond-time.Since(started), publish)
			publish(tracks)
		}()
		return <-first, nil
	})
	select {
	case <-ctx.Done():
		return nil
	case r := <-result:
		return r.Val.([]manifests.SubtitleTrack)
	}
}

func (h *Handler) cacheSubtitleList(key string, tracks []manifests.SubtitleTrack) {
	ttl := subtitleListTTL
	if len(tracks) == 0 {
		ttl = time.Minute
	}
	h.subtitleLists.Put(key, tracks, time.Now().Add(ttl), maxSubtitleListCache)
}

// Subtitles handles GET /api/media/media/{mediaID}/subtitles.
//
// Queries all enabled manifests declaring `has_subtitles` (using the title's
// IMDb id resolved from TMDB) and returns client-safe signed proxy URLs.
func (h *Handler) Subtitles(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserFromContext(r.Context())
	if user == nil {
		httputil.ErrorCode(w, http.StatusUnauthorized, httputil.CodeAuthenticationRequired, "Altyazıları görmek için giriş yapmalısınız")
		return
	}
	id, ok := h.parseMediaID(w, r.PathValue("mediaID"), r.URL.Query().Get("type"))
	if !ok {
		return
	}
	season, episode, code, message := episodeParams(r)
	if code != "" {
		httputil.ErrorCode(w, http.StatusBadRequest, code, message)
		return
	}
	if episode > 0 && id.Type == catalog.TypeMovie {
		httputil.ErrorCode(w, http.StatusBadRequest, httputil.CodeMovieEpisodeForbidden, "Bir film için season/episode verilemez")
		return
	}

	empty := SubtitlesOut{Subtitles: []SubtitleTrackOut{}, Count: 0}
	if h.Manifests == nil {
		httputil.JSON(w, http.StatusOK, empty)
		return
	}

	entries, err := h.Manifests.List(r.Context())
	if err != nil {
		slog.Warn("subtitles: list manifests failed", "err", err)
		httputil.JSON(w, http.StatusOK, empty)
		return
	}
	var subEntries []manifests.Entry
	for _, e := range entries {
		if e.Enabled && e.HasSubtitles {
			subEntries = append(subEntries, e)
		}
	}
	if len(subEntries) == 0 {
		httputil.JSON(w, http.StatusOK, empty)
		return
	}

	tracks := h.subtitleTracks(r.Context(), id, season, episode, subEntries)
	secret := h.jwtSecret()
	if secret == "" || len(tracks) == 0 {
		httputil.JSON(w, http.StatusOK, empty)
		return
	}

	expiry := auth.SubtitleURLExpiry(auth.DefaultSubtitleURLTTL)
	expiresAt := time.Unix(expiry, 0).UTC()

	out := make([]SubtitleTrackOut, 0, len(tracks))
	for _, t := range tracks {
		trackID := auth.SubtitleTrackID(secret, t.URL)
		h.subtitleURLs.Put(trackID, t.URL, expiresAt, maxSubtitleURLCache)
		h.downloadSubtitles.Put(downloadSubtitleKey{user.ID, id, season, episode, trackID}, downloadSubtitleInfo{t.SrcLang, t.Label}, expiresAt, maxSubtitleURLCache)

		q := url.Values{}
		q.Set("id", trackID)
		q.Set("e", strconv.FormatInt(expiry, 10))
		q.Set("k", auth.SignSubtitleURL(secret, trackID, expiry))

		out = append(out, SubtitleTrackOut{
			ID:      trackID,
			Lang:    t.Lang,
			SrcLang: t.SrcLang,
			Label:   t.Label,
			Release: t.Release,
			Source:  t.Source,
			URL:     "/api/stream/subtitle?" + q.Encode(),
		})
	}

	httputil.JSON(w, http.StatusOK, SubtitlesOut{
		Subtitles: out,
		Count:     len(out),
	})
}

// SubtitleProxy handles GET /api/stream/subtitle — fetches one signed upstream
// subtitle file, converts SRT to WebVTT (with Turkish CP1254 decoding fallback),
// and serves `text/vtt; charset=utf-8` same-origin.
func (h *Handler) SubtitleProxy(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	trackID := strings.TrimSpace(q.Get("id"))
	sig := strings.TrimSpace(q.Get("k"))
	expiry, err := strconv.ParseInt(q.Get("e"), 10, 64)
	if err != nil || trackID == "" || !auth.IsValidSubtitleTokenFormat(sig) {
		httputil.ErrorCode(w, http.StatusForbidden, httputil.CodeInvalidSubtitleLink, "Geçersiz altyazı bağlantısı")
		return
	}

	secret := h.jwtSecret()
	if !auth.VerifySubtitleSignature(secret, trackID, sig, expiry) {
		httputil.ErrorCode(w, http.StatusForbidden, httputil.CodeInvalidSubtitleLink, "Geçersiz altyazı bağlantısı")
		return
	}
	if auth.SubtitleExpired(expiry, time.Now()) {
		httputil.ErrorCode(w, http.StatusForbidden, httputil.CodeSubtitleLinkExpired, "Altyazı bağlantısının süresi doldu")
		return
	}

	if h.Streamer == nil {
		httputil.ErrorCode(w, http.StatusServiceUnavailable, httputil.CodePlaybackNotConfigured, "Oynatma servisi yapılandırılmamış")
		return
	}

	vtt, err := h.subtitleBody(r.Context(), trackID)
	if errors.Is(err, errMissingSubtitle) {
		httputil.ErrorCode(w, http.StatusNotFound, httputil.CodeSubtitleNotFound, "Altyazı bulunamadı, sayfayı yenileyin")
		return
	}
	if err != nil {
		slog.Warn("subtitle proxy fetch failed", "track_id", trackID)
		httputil.ErrorCode(w, http.StatusBadGateway, httputil.CodeSubtitleDownloadFailed, "Altyazı indirilemedi")
		return
	}
	hdr := w.Header()
	hdr.Set("Content-Type", "text/vtt; charset=utf-8")
	hdr.Set("Cache-Control", "private, max-age=1800")
	hdr.Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(vtt)
}

var errMissingSubtitle = errors.New("subtitle is not registered")

func (h *Handler) subtitleBody(ctx context.Context, trackID string) ([]byte, error) {
	if cached, ok := h.subtitleBodies.Get(trackID); ok {
		return cached, nil
	}
	upstreamURL, ok := h.subtitleURLs.Get(trackID)
	if !ok {
		return nil, errMissingSubtitle
	}
	ctx, cancel := context.WithTimeout(ctx, subtitleProxyBudget)
	defer cancel()
	body, err := h.Streamer.FetchOnce(ctx, upstreamURL, nil, maxSubtitleBytes)
	if err != nil {
		return nil, err
	}
	vtt := manifests.SRTToWebVTT(body)
	h.subtitleBodies.Put(trackID, vtt, time.Now().Add(subtitleBodyTTL), maxSubtitleBodyCache)
	return vtt, nil
}
