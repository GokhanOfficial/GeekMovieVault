package handler

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"hash"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path"
	"strconv"
	"strings"
	"time"

	"geekmovievault/internal/httputil"
	"geekmovievault/internal/middleware"
	"geekmovievault/internal/provider"
	"geekmovievault/internal/proxy"
	"geekmovievault/internal/remux"
)

const (
	remuxSignatureBytes = 16
	remuxURLTTL         = 4 * time.Hour
)

// remuxManager returns the handler's remux.Manager, built on first use because
// most tests and many deployments never remux anything.
func (h *Handler) remuxManager() *remux.Manager {
	h.remuxMu.Lock()
	defer h.remuxMu.Unlock()
	if h.builtRemux == nil {
		cfg := remux.Config{}
		if h.Streamer != nil {
			cfg.URLValidator = h.Streamer.ValidateMediaURL
		}
		h.builtRemux = remux.NewManager(cfg)
	}
	return h.builtRemux
}

// ShutdownRemux stops every running ffmpeg process and removes its session
// directory.
func (h *Handler) ShutdownRemux() {
	h.remuxMu.Lock()
	mgr := h.builtRemux
	h.builtRemux = nil
	h.remuxMu.Unlock()
	if mgr != nil {
		mgr.Shutdown()
	}
}

// --- HMAC URL signing for /api/stream/remux/{sessionID}/{filename} ---

func remuxSigningKey(secret string) []byte {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte("geekmovievault/remux-asset/v1"))
	return mac.Sum(nil)
}

func remuxSignedMessage(sessionID, filename string, expiry int64) string {
	return sessionID + "/" + filename + "\n" + strconv.FormatInt(expiry, 10)
}

func signRemuxAsset(secret, sessionID, filename string, expiry int64) string {
	return remuxSignature(hmac.New(sha256.New, remuxSigningKey(secret)), sessionID, filename, expiry)
}
func remuxSignature(mac hash.Hash, sessionID, filename string, expiry int64) string {
	mac.Reset()
	mac.Write([]byte(remuxSignedMessage(sessionID, filename, expiry)))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil)[:remuxSignatureBytes])
}

func verifyRemuxAsset(secret, sessionID, filename, sig string, expiry int64) bool {
	if secret == "" || sessionID == "" || filename == "" || sig == "" {
		return false
	}
	want := signRemuxAsset(secret, sessionID, filename, expiry)
	return hmac.Equal([]byte(want), []byte(sig))
}

func isValidRemuxTokenFormat(sig string) bool {
	if len(sig) != base64.RawURLEncoding.EncodedLen(remuxSignatureBytes) {
		return false
	}
	_, err := base64.RawURLEncoding.DecodeString(sig)
	return err == nil && !strings.ContainsAny(sig, " \t\r\n")
}

func remuxURLExpiry(ttl time.Duration) int64 {
	if ttl <= 0 {
		ttl = remuxURLTTL
	}
	return time.Now().UTC().Add(ttl).Unix()
}

func remuxURLExpired(expiry int64, now time.Time) bool {
	if expiry <= 0 {
		return true
	}
	return now.Unix() >= expiry
}

// downloadStream writes the media for either a direct request or a prepared download.
//
// For HLS sources, it performs a realtime pure-remux (ffmpeg -c copy, zero
// temp disk) into Matroska (format=mkv, default) or fragmented MP4 (format=mp4),
// preserving all audio tracks (DUAL) and built-in subtitles.
// Direct files without a selected external track bypass the muxer.
func (h *Handler) downloadStream(w http.ResponseWriter, r *http.Request) error {
	user, scope := middleware.RequireViewer(w, r)
	if user == nil {
		return nil
	}

	if scope != nil && r.URL.Query().Has("subtitle") {
		middleware.WriteLinkForbidden(w)
		return nil
	}
	target, ok := h.resolvePlayTarget(w, r, scope)
	if !ok {
		return nil
	}
	mediaID, candidate := target.id, target.candidate

	format := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("format")))
	if format == "" {
		format = "mkv"
	}
	if format != "mkv" && format != "mp4" {
		httputil.ErrorCode(w, http.StatusBadRequest, httputil.CodeInvalidDownloadFormat, "Desteklenmeyen indirme formatı (mkv veya mp4 olmalıdır)")
		return nil
	}

	isHLS := candidate.Format == provider.FormatHLS || isPlaylistURL(candidate.URL)
	remuxDownload := isHLS || r.URL.Query().Has("subtitle")
	var sub *remux.HLSSubtitleInput
	var vtt []byte
	if remuxDownload {
		if !h.acquireRemuxDownload(w) {
			return nil
		}
		defer h.downloads.remux.Add(-1)
		if r.URL.Query().Has("subtitle") {
			sub, vtt = h.downloadSubtitle(r, user.ID, target)
			if sub == nil {
				writeDownloadSubtitleError(w)
				return nil
			}
		}
	}
	logID := h.createOrFetchDownloadLog(user.ID, mediaID.String(), string(mediaID.Type))
	baseName := filenameFor(mediaID, candidate.URL)
	h.recordPlayStart(user.ID, target, true)

	// Direct MP4/MKV sources stream straight through without spawning ffmpeg.
	if !remuxDownload {
		cw := &countingResponseWriter{ResponseWriter: w}
		defer func() {
			if n := cw.BytesWritten(); n > 0 {
				h.RecordProviderTransfer(candidate.Provider, candidate.Display, n, true)
			}
		}()
		if err := h.Streamer.ProxyStream(cw, r, candidate.URL, proxy.StreamOptions{
			Download: true,
			Filename: baseName,
			Headers:  candidate.Headers,
			Range:    r.Header.Get("Range"),
			LogID:    logID,
		}); err != nil {
			slog.Warn("direct download proxy failed", "id", mediaID.String())
			if cw.BytesWritten() > 0 && r.Context().Err() == nil {
				return err
			}
		}
		return nil
	}

	// Only the bridge sees provider headers and remote media addresses.
	bridge, err := h.Streamer.NewDownloadBridge(r.Context(), candidate.URL, withDefaultAccept(candidate.Headers), isHLS, vtt)
	if err != nil {
		httputil.ErrorCode(w, http.StatusBadGateway, httputil.CodeDownloadStartFailed, "Akış indirme başlatılamadı, lütfen tekrar deneyin")
		return nil
	}
	defer bridge.Close()
	if sub != nil {
		sub.URL = bridge.SubtitleURL
	}
	downloadName := replaceOrAppendExt(baseName, "."+format)
	contentType := "video/x-matroska"
	if format == "mp4" {
		contentType = "video/mp4"
	}

	lw := &lazyRemuxWriter{
		w:           w,
		contentType: contentType,
		disposition: proxy.ContentDisposition("attachment", downloadName),
	}

	written, err := h.remuxManager().StreamBridgedDownload(r.Context(), lw, bridge.InputURL, format, bridge.ValidateURL, sub)
	if written > 0 {
		h.RecordProviderTransfer(candidate.Provider, candidate.Display, written, true)
	}
	if logID > 0 {
		h.Streamer.RecordBytes(logID, written)
	}
	if err != nil {
		if !lw.started {
			if errors.Is(err, context.Canceled) {
				return nil
			}
			if errors.Is(err, remux.ErrSelectedSubtitle) {
				writeDownloadSubtitleError(w)
				return nil
			}
			slog.Warn("remux download failed before first byte",
				"id", mediaID.String(), "provider", candidate.Provider, "format", format, "err", err)
			httputil.ErrorCode(w, http.StatusBadGateway, httputil.CodeDownloadStartFailed, "Akış indirme başlatılamadı, lütfen tekrar deneyin")
			return nil
		}
		if !errors.Is(err, context.Canceled) {
			slog.Warn("remux download interrupted",
				"id", mediaID.String(), "provider", candidate.Provider, "format", format, "bytes", written, "err", err)
			// A normal EOF would make a partial chunked download look complete.
			return err
		}
	}
	return nil
}

// ServeRemuxHLS starts or reuses a realtime MP4/MKV -> HLS pure-remux session
// and serves its signed master.m3u8 playlist.
func (h *Handler) ServeRemuxHLS(w http.ResponseWriter, r *http.Request, candidate provider.Candidate) {
	if h.Streamer == nil {
		httputil.ErrorCode(w, http.StatusServiceUnavailable, httputil.CodePlaybackNotConfigured, "Oynatma servisi yapılandırılmamış")
		return
	}
	if err := h.Streamer.ValidateMediaURL(candidate.URL); err != nil {
		slog.Warn("remux HLS URL rejected by media policy", "provider", candidate.Provider, "err", err)
		httputil.ErrorCode(w, http.StatusBadGateway, httputil.CodeSourceUrlForbidden, "Kaynak adresi güvenlik politikasına uymuyor")
		return
	}

	cacheKey := remuxCacheKey(candidate.Provider, candidate.URL)
	headers := withDefaultAccept(candidate.Headers)

	sess, err := h.remuxManager().StartOrGet(r.Context(), cacheKey, candidate.Provider, candidate.URL, headers)
	if err != nil {
		if errors.Is(err, remux.ErrAtCapacity) {
			w.Header().Set("Retry-After", "5")
			httputil.ErrorCode(w, http.StatusServiceUnavailable, httputil.CodeServerBusy, "Sunucu şu anda yoğun, lütfen kısa süre sonra tekrar deneyin")
			return
		}
		if errors.Is(err, context.Canceled) {
			return
		}
		slog.Warn("remux HLS session start failed", "provider", candidate.Provider, "err", err)
		httputil.ErrorCode(w, http.StatusBadGateway, httputil.CodePlaybackStartFailed, "Oynatma akışı başlatılamadı")
		return
	}

	expiry := remuxURLExpiry(remuxURLTTL)
	h.serveRemuxPlaylistFile(w, sess, "master.m3u8", expiry)
}

// RemuxAsset serves GET /api/stream/remux/{sessionID}/{filename}?e=...&k=...
//
// Authentication is the HMAC signature binding sessionID, filename, and expiry.
// Playlist files (.m3u8) are rewritten so every inner URI carries its own
// signed /api/stream/remux URL; segments (.ts/.m4s) and subtitles (.vtt) are
// streamed directly from the isolated session directory.
func (h *Handler) RemuxAsset(w http.ResponseWriter, r *http.Request) {
	sessionID := r.PathValue("sessionID")
	filename := r.PathValue("filename")

	q := r.URL.Query()
	sig := q.Get("k")
	expiry, err := strconv.ParseInt(q.Get("e"), 10, 64)
	if err != nil || sessionID == "" || filename == "" || !isValidRemuxTokenFormat(sig) {
		httputil.ErrorCode(w, http.StatusForbidden, httputil.CodeInvalidLink, "Geçersiz bağlantı")
		return
	}

	// Signature first, then expiry, then path validation — identical to Handler.HLS.
	if !verifyRemuxAsset(h.jwtSecret(), sessionID, filename, sig, expiry) {
		httputil.ErrorCode(w, http.StatusForbidden, httputil.CodeInvalidLink, "Geçersiz bağlantı")
		return
	}
	if remuxURLExpired(expiry, time.Now()) {
		httputil.ErrorCode(w, http.StatusForbidden, httputil.CodeLinkExpired, "Bağlantının süresi doldu, oynatmayı yeniden başlatın")
		return
	}
	if !remux.IsValidSessionID(sessionID) || !remux.IsValidAssetFilename(filename) {
		httputil.ErrorCode(w, http.StatusForbidden, httputil.CodeInvalidFilePath, "Geçersiz dosya yolu")
		return
	}

	mgr := h.remuxManager()
	sess, ok := mgr.GetSession(sessionID)
	if !ok {
		httputil.ErrorCode(w, http.StatusNotFound, httputil.CodePlaybackSessionNotFound, "Oynatma oturumu bulunamadı")
		return
	}

	// Companion WebVTT subtitle playlist (e.g. sub_0.m3u8) generated on demand.
	for _, sub := range sess.Subtitles() {
		if sub.PlaylistFilename == filename {
			raw := remux.BuildSubtitlePlaylist(sub, sess.Duration())
			h.writeRewrittenRemuxPlaylist(w, raw, sessionID, expiry)
			return
		}
	}

	if strings.HasSuffix(strings.ToLower(filename), ".m3u8") {
		h.serveRemuxPlaylistFile(w, sess, filename, expiry)
		return
	}

	absPath, contentType, providerKey, found := mgr.ReadFile(sessionID, filename)
	if !found {
		httputil.ErrorCode(w, http.StatusNotFound, httputil.CodeStreamFileNotFound, "Akış dosyası bulunamadı")
		return
	}

	f, err := os.Open(absPath)
	if err != nil {
		httputil.ErrorCode(w, http.StatusNotFound, httputil.CodeStreamFileNotFound, "Akış dosyası bulunamadı")
		return
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		httputil.ErrorCode(w, http.StatusNotFound, httputil.CodeStreamFileNotFound, "Akış dosyası bulunamadı")
		return
	}

	hdr := w.Header()
	hdr.Set("Content-Type", contentType)
	hdr.Set("X-Content-Type-Options", "nosniff")
	hdr.Set("X-Accel-Buffering", "no")
	if strings.HasSuffix(strings.ToLower(filename), ".vtt") {
		hdr.Set("Cache-Control", "no-store")
	} else {
		hdr.Set("Cache-Control", "private, max-age=300")
	}
	cw := &countingResponseWriter{ResponseWriter: w}
	defer func() {
		if n := cw.BytesWritten(); n > 0 && providerKey != "" {
			h.RecordProviderTransfer(providerKey, "", n, false)
		}
	}()
	http.ServeContent(cw, r, filename, info.ModTime(), f)
}

func (h *Handler) serveRemuxPlaylistFile(w http.ResponseWriter, sess *remux.Session, filename string, expiry int64) {
	absPath, _, _, found := h.remuxManager().ReadFile(sess.ID, filename)
	if !found {
		httputil.ErrorCode(w, http.StatusNotFound, httputil.CodePlaylistNotFound, "Oynatma listesi bulunamadı")
		return
	}

	f, err := os.Open(absPath)
	if err != nil {
		httputil.ErrorCode(w, http.StatusNotFound, httputil.CodePlaylistNotFound, "Oynatma listesi bulunamadı")
		return
	}
	body, readErr := io.ReadAll(io.LimitReader(f, maxPlaylistBytes+1))
	_ = f.Close()
	if readErr != nil || int64(len(body)) > maxPlaylistBytes {
		httputil.ErrorCode(w, http.StatusBadGateway, httputil.CodePlaylistReadFailed, "Oynatma listesi okunamadı")
		return
	}

	if filename == "master.m3u8" {
		if subs := sess.Subtitles(); len(subs) > 0 {
			body = remux.InjectSubtitlesIntoMaster(body, subs)
		} else if !strings.Contains(string(body), "#EXT-X-STREAM-INF:") {
			// Wrap single-variant EVENT media playlists in a multivariant master
			// pointing to media.m3u8 so hls.js refreshes /api/stream/remux/{id}/media.m3u8
			// instead of re-requesting /api/stream/play (which re-resolves upstream URLs
			// and would fail or exhaust session slots after ~30 seconds).
			body = []byte("#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-STREAM-INF:BANDWIDTH=4000000\nmedia.m3u8\n")
		}
	}

	h.writeRewrittenRemuxPlaylist(w, body, sess.ID, expiry)
}

func (h *Handler) writeRewrittenRemuxPlaylist(w http.ResponseWriter, body []byte, sessionID string, expiry int64) {
	const syntheticBase = "https://remux.local/"
	mac := hmac.New(sha256.New, remuxSigningKey(h.jwtSecret()))
	prefix := "/api/stream/remux/" + url.PathEscape(sessionID) + "/"
	suffix := "?e=" + strconv.FormatInt(expiry, 10) + "&k="
	signLocal := func(abs string) string {
		u, err := url.Parse(abs)
		if err != nil {
			return abs
		}
		name := path.Base(u.Path)
		if !remux.IsValidAssetFilename(name) {
			return abs
		}
		return prefix + url.PathEscape(name) + suffix + remuxSignature(mac, sessionID, name, expiry)
	}

	rewritten, _, err := proxy.RewriteHLS(body, proxy.RewriteContext{
		BaseURL:      syntheticBase,
		Sign:         signLocal,
		SignManifest: signLocal,
	})
	if err != nil {
		slog.Warn("remux playlist rewrite failed", "session", sessionID, "err", err)
		httputil.ErrorCode(w, http.StatusBadGateway, httputil.CodePlaylistPrepareFailed, "Oynatma listesi hazırlanamadı")
		return
	}

	hdr := w.Header()
	hdr.Set("Content-Type", "application/vnd.apple.mpegurl; charset=utf-8")
	hdr.Set("Cache-Control", "no-store")
	hdr.Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(rewritten)
}

func remuxCacheKey(providerID, upstreamURL string) string {
	sum := sha256.Sum256([]byte(providerID + "\n" + upstreamURL))
	return hex.EncodeToString(sum[:16])
}

func withDefaultAccept(headers map[string]string) map[string]string {
	out := make(map[string]string, len(headers)+1)
	hasAccept := false
	for k, v := range headers {
		out[k] = v
		if strings.EqualFold(strings.TrimSpace(k), "Accept") {
			hasAccept = true
		}
	}
	if !hasAccept {
		out["Accept"] = "*/*"
	}
	return out
}

func replaceOrAppendExt(filename, ext string) string {
	curExt := path.Ext(filename)
	if mediaExtensions[strings.ToLower(curExt)] {
		filename = strings.TrimSuffix(filename, curExt)
	}
	filename = strings.TrimSpace(filename)
	if filename == "" {
		filename = "video"
	}
	return filename + ext
}

// lazyRemuxWriter defers sending HTTP 200 and download headers until ffmpeg
// produces its first byte, so an immediate startup error can still answer 502.
type lazyRemuxWriter struct {
	w           http.ResponseWriter
	contentType string
	disposition string
	started     bool
}

func (l *lazyRemuxWriter) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if !l.started {
		hdr := l.w.Header()
		hdr.Set("Content-Type", l.contentType)
		hdr.Set("Content-Disposition", l.disposition)
		hdr.Set("Cache-Control", "no-store")
		hdr.Set("X-Content-Type-Options", "nosniff")
		hdr.Set("X-Accel-Buffering", "no")
		l.w.WriteHeader(http.StatusOK)
		l.started = true
	}
	n, err := l.w.Write(p)
	if flusher, ok := l.w.(http.Flusher); ok {
		flusher.Flush()
	}
	return n, err
}
