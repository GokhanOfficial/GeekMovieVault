package proxy

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"maps"
	"net"
	"net/http"
	"net/url"
	"path"
	"strings"
	"sync"
	"time"

	"geekmovievault/internal/ttlcache"
)

// DownloadBridge gives a single remux process and its probe access to exactly
// one media tree. Only Go follows provider URLs, including HLS keys and redirects.
type DownloadBridge struct {
	InputURL, SubtitleURL string

	ctx      context.Context
	cancel   context.CancelFunc
	server   *http.Server
	streamer *Streamer
	headers  map[string]string
	subtitle []byte
	prefix   string
	expires  time.Time

	mu         sync.Mutex
	routeBytes int
	routes     ttlcache.Cache[string, downloadRoute]
}

type downloadRoute struct {
	upstream  string
	playlist  bool
	subtitles bool
}

var errDownloadRoute = errors.New("proxy: unavailable download resource")

// NewDownloadBridge binds only loopback. A random path isolates concurrent
// downloads even when the OS reuses the same port after a listener closes.
func (s *Streamer) NewDownloadBridge(ctx context.Context, inputURL string, headers map[string]string, isHLS bool, subtitleVTT []byte) (*DownloadBridge, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if s.ValidateMediaURL(inputURL) != nil {
		return nil, errDownloadRoute
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	expires := time.Now().Add(4 * time.Hour)
	ctx, cancel := context.WithDeadline(ctx, expires)
	b := &DownloadBridge{
		ctx: ctx, cancel: cancel, expires: expires,
		streamer: s, headers: maps.Clone(headers), subtitle: subtitleVTT,
		prefix: "http://" + ln.Addr().String() + "/" + rand.Text() + "/",
	}
	b.server = &http.Server{
		Handler: b, BaseContext: func(net.Listener) context.Context { return ctx },
		ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second,
		MaxHeaderBytes: 16 << 10,
	}
	ext := ".mp4"
	if isHLS {
		ext = ".m3u8"
	} else if u, e := url.Parse(inputURL); e == nil && strings.EqualFold(path.Ext(u.Path), ".mkv") {
		ext = ".mkv"
	}
	b.InputURL, err = b.register(downloadRoute{upstream: inputURL, playlist: isHLS}, ext)
	if err != nil {
		cancel()
		_ = ln.Close()
		return nil, err
	}
	if len(subtitleVTT) > 0 {
		b.SubtitleURL = b.prefix + "selected.vtt"
	}
	context.AfterFunc(ctx, func() { _ = b.server.Close() })
	go func() { _ = b.server.Serve(ln) }()
	return b, nil
}

func (b *DownloadBridge) Close() {
	b.cancel()
	_ = b.server.Close()
}

// ValidateURL is scoped to this bridge. It does not relax the upstream URL policy.
func (b *DownloadBridge) ValidateURL(raw string) error {
	if b.ctx.Err() == nil && raw != "" {
		if raw == b.SubtitleURL {
			return nil
		}
		if _, ok := b.routes.Get(raw); ok {
			return nil
		}
	}
	return errDownloadRoute
}

// A probe and a remux can each request the same playlists. Issue stable
// references within the download, and fail closed instead of evicting an
// earlier segment when an untrusted playlist exceeds the route budget.
func (b *DownloadBridge) register(route downloadRoute, ext string) (string, error) {
	const maxRoutes = 64 << 10
	if len(route.upstream) > 16<<10 || b.streamer.ValidateMediaURL(route.upstream) != nil {
		return "", errDownloadRoute
	}
	hash := sha256.Sum256([]byte(route.upstream))
	raw := b.prefix + hex.EncodeToString(hash[:16]) + ext
	if route.subtitles {
		raw = b.prefix + "sub-" + hex.EncodeToString(hash[:16]) + ext
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, ok := b.routes.Get(raw); !ok {
		if b.routes.Len() >= maxRoutes || b.routeBytes+len(route.upstream) > 16<<20 {
			return "", errDownloadRoute
		}
		b.routeBytes += len(route.upstream)
		b.routes.Put(raw, route, b.expires, maxRoutes)
	}
	return raw, nil
}

func (b *DownloadBridge) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw := "http://" + r.Host + r.RequestURI
	if r.Method != http.MethodGet || b.ValidateURL(raw) != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if raw == b.SubtitleURL {
		w.Header().Set("Content-Type", "text/vtt; charset=utf-8")
		http.ServeContent(w, r, "selected.vtt", time.Time{}, bytes.NewReader(b.subtitle))
		return
	}
	resource, ok := b.routes.Get(raw)
	if !ok || b.streamer.ValidateMediaURL(resource.upstream) != nil {
		http.NotFound(w, r)
		return
	}
	if resource.playlist {
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		body, base, err := b.streamer.FetchOnceWithURL(ctx, resource.upstream, b.headers, 1<<20)
		if err == nil {
			if resource.subtitles && bytes.HasPrefix(bytes.TrimPrefix(bytes.TrimSpace(body), []byte("\xef\xbb\xbf")), []byte("WEBVTT")) {
				w.Header().Set("Content-Type", "text/vtt; charset=utf-8")
			} else {
				body, err = b.rewritePlaylist(body, base, resource.subtitles)
				w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			}
		}
		if err != nil {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		_, _ = w.Write(body)
		return
	}
	// ProxyStream preserves Range/Content-Range and applies the same stream
	// semaphore, guarded dialer, header gate and redirect checks as playback.
	_ = b.streamer.ProxyStream(w, r, resource.upstream, StreamOptions{Headers: b.headers, Range: r.Header.Get("Range")})
}
