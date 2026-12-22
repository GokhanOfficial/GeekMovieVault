package handler

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode"

	"golang.org/x/sync/singleflight"

	"geekmovievault/internal/catalog"
	"geekmovievault/internal/httputil"
	"geekmovievault/internal/middleware"
	"geekmovievault/internal/provider"
	"geekmovievault/internal/remux"
)

const (
	maxProbeSources = 20
	probeWorkers    = 4
	probeTimeout    = 5 * time.Second
	probeCacheLimit = 512
)

type probeRequest struct {
	Media   string   `json:"media"`
	Type    string   `json:"type"`
	Season  int      `json:"season"`
	Episode int      `json:"episode"`
	IDs     []string `json:"source_ids"`
}

type trackInfo struct {
	Language string `json:"language,omitempty"`
	Title    string `json:"title,omitempty"`
	Codec    string `json:"codec,omitempty"`
	Channels int    `json:"channels,omitempty"`
}

// Only these fields cross the wire. In particular never serialize a Candidate,
// ffprobe error, playlist URI, provider headers, or arbitrary format tags.
type sourceInfo struct {
	ID         string      `json:"id"`
	Bitrate    float64     `json:"bitrateMbps,omitempty"`
	VideoCodec string      `json:"videoCodec,omitempty"`
	Height     int         `json:"height,omitempty"`
	Audio      []trackInfo `json:"audioTracks,omitempty"`
	Subtitles  []trackInfo `json:"subtitleTracks,omitempty"`
	Direct     bool        `json:"directPlayable"`
}

type probeEntry struct {
	info    sourceInfo
	expires time.Time
}
type sourceProbeCache struct {
	once    sync.Once
	slots   chan struct{}
	mu      sync.Mutex
	entries map[[32]byte]probeEntry
	flights singleflight.Group
}

// ProbeSources streams one safe metadata row per successful probe. Only
// candidates from the matching scan or listing may trigger upstream work.
func (h *Handler) ProbeSources(w http.ResponseWriter, r *http.Request) {
	if middleware.UserFromContext(r.Context()) == nil {
		httputil.ErrorCode(w, http.StatusUnauthorized, httputil.CodeAuthenticationRequired, "Giriş yapmalısınız")
		return
	}
	if h.Providers == nil || h.Streamer == nil {
		httputil.ErrorCode(w, http.StatusServiceUnavailable, httputil.CodePlaybackNotConfigured, "Oynatma servisi yapılandırılmamış")
		return
	}
	var q probeRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
	dec.DisallowUnknownFields()
	if dec.Decode(&q) != nil || dec.Decode(new(any)) != io.EOF || len(q.IDs) == 0 || len(q.IDs) > maxProbeSources {
		httputil.ErrorCode(w, http.StatusBadRequest, httputil.CodeInvalidSourceRequest, "Geçersiz kaynak isteği")
		return
	}
	id, ok := h.parseMediaID(w, q.Media, q.Type)
	if !ok {
		return
	}
	if q.Season < 0 || q.Episode < 0 || (q.Season > 0) != (q.Episode > 0) || q.Season > 0 && id.Type == catalog.TypeMovie {
		httputil.ErrorCode(w, http.StatusBadRequest, httputil.CodeInvalidSeasonOrEpisode, "Geçersiz sezon veya bölüm")
		return
	}
	ids := make(map[string]bool, len(q.IDs))
	for _, key := range q.IDs {
		if !validSourceID(key) || ids[key] {
			httputil.ErrorCode(w, http.StatusBadRequest, httputil.CodeInvalidSourceId, "Geçersiz kaynak kimliği")
			return
		}
		ids[key] = true
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	req := h.streamRequestFor(ctx, id.TMDBID, providerMediaType(id.Type), q.Season, q.Episode, false)
	key := h.Providers.CacheKey(req)
	cached, _ := h.Providers.CachedSources(req)
	listed := make(map[string]bool, len(cached.Sources))
	for _, src := range cached.Sources {
		listed[src.ID] = true
	}
	h.probes.once.Do(func() {
		h.probes.slots = make(chan struct{}, probeWorkers)
		h.probes.entries = make(map[[32]byte]probeEntry)
	})
	results := make(chan sourceInfo, len(ids))
	for _, sid := range q.IDs {
		go func() {
			var info sourceInfo
			defer func() { results <- info }()
			select {
			case h.probes.slots <- struct{}{}:
				defer func() { <-h.probes.slots }()
			case <-ctx.Done():
				return
			}
			probeCtx, stop := context.WithTimeout(ctx, probeTimeout)
			defer stop()
			candidate, found := h.findStreamCandidate(key, sid)
			if !found {
				if !listed[sid] {
					return
				}
				var err error
				candidate, err = h.Providers.Resolve(probeCtx, req, sid)
				if err != nil {
					return
				}
			}
			if h.Streamer.ValidateMediaURL(candidate.URL) != nil {
				return
			}
			if data, ok := h.probeCandidate(probeCtx, candidate); ok {
				info = data
				info.ID = sid
			}
		}()
	}
	stream := strings.Contains(r.Header.Get("Accept"), "application/x-ndjson")
	w.Header().Set("Cache-Control", "no-store")
	if stream {
		w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
		w.Header().Set("X-Accel-Buffering", "no")
		w.WriteHeader(http.StatusOK)
	}
	rc := http.NewResponseController(w)
	enc := json.NewEncoder(w)
	rows := make([]sourceInfo, 0, len(ids))
	for range ids {
		select {
		case <-ctx.Done():
			return
		case row := <-results:
			if row.ID == "" {
				continue
			}
			if stream {
				if enc.Encode(row) != nil || rc.Flush() != nil {
					return
				}
			} else {
				rows = append(rows, row)
			}
		}
	}
	if !stream {
		httputil.JSON(w, http.StatusOK, rows)
	}
}

func (h *Handler) probeCandidate(ctx context.Context, c provider.Candidate) (sourceInfo, bool) {
	// Digest the effective inputs, including any differing playback credentials.
	raw, _ := json.Marshal(c)
	key := sha256.Sum256(raw)
	cache := &h.probes
	ch := cache.flights.DoChan(string(key[:]), func() (any, error) {
		cache.mu.Lock()
		entry := cache.entries[key]
		cache.mu.Unlock()
		if time.Now().Before(entry.expires) {
			return entry.info, nil
		}
		probeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), probeTimeout)
		defer cancel()
		var p remux.ProbeResult
		var err error
		if c.Format == provider.FormatHLS || isPlaylistURL(c.URL) {
			body, _, fetchErr := h.Streamer.FetchOnceWithURL(probeCtx, c.URL, c.Headers, 1<<20)
			if fetchErr != nil {
				return nil, fetchErr
			}
			p, err = remux.ProbePlaylist(body)
		} else {
			sample, size, fetchErr := h.Streamer.FetchSample(probeCtx, c.URL, c.Headers)
			if fetchErr != nil {
				return nil, fetchErr
			}
			p, err = remux.ProbeSampleWithBinary(probeCtx, "ffprobe", sample, size)
		}
		if err != nil {
			return nil, err
		}
		info := sourceMetadata(p, c.URL)
		cache.mu.Lock()
		defer cache.mu.Unlock()
		if len(cache.entries) >= probeCacheLimit {
			var oldest [32]byte
			var expiry time.Time
			for k, v := range cache.entries {
				if expiry.IsZero() || v.expires.Before(expiry) {
					oldest, expiry = k, v.expires
				}
			}
			delete(cache.entries, oldest)
		}
		cache.entries[key] = probeEntry{info, time.Now().Add(30 * time.Minute)}
		return info, nil
	})
	select {
	case <-ctx.Done():
		return sourceInfo{}, false
	case res := <-ch:
		if res.Err != nil {
			return sourceInfo{}, false
		}
		return res.Val.(sourceInfo), true
	}
}

// Track names are untrusted metadata. Retain short display labels only.
func probeLabel(s string) string {
	if len(s) > 96 {
		return ""
	}
	for _, r := range s {
		if !unicode.IsLetter(r) && !unicode.IsNumber(r) && !strings.ContainsRune(" -_.,+()[]", r) {
			return ""
		}
	}
	return s
}

func probeLang(s string) string {
	clean := strings.ToLower(strings.TrimSpace(probeLabel(s)))
	switch clean {
	case "", "und", "unk", "unknown", "none", "null", "na", "n-a", "zxx":
		return ""
	}
	return clean
}

func probeTrackTitle(s string) string {
	clean := strings.TrimSpace(probeLabel(s))
	switch strings.ToLower(clean) {
	case "", "und", "unk", "unknown", "none", "null", "na", "n-a", "untitled":
		return ""
	}
	return clean
}

func sourceMetadata(p remux.ProbeResult, raw string) sourceInfo {
	info := sourceInfo{Bitrate: float64(p.BitRate) / 1e6, VideoCodec: probeLabel(p.VideoCodec), Height: p.VideoHeight, Direct: p.DirectPlayable(raw)}
	for _, a := range p.AudioTracks[:min(64, len(p.AudioTracks))] {
		info.Audio = append(info.Audio, trackInfo{Language: probeLang(a.Language), Title: probeTrackTitle(a.Title), Codec: probeLabel(a.Codec), Channels: a.Channels})
	}
	for _, s := range p.SubtitleTracks[:min(64, len(p.SubtitleTracks))] {
		info.Subtitles = append(info.Subtitles, trackInfo{Language: probeLang(s.Language), Title: probeTrackTitle(s.Title), Codec: probeLabel(s.Codec)})
	}
	return info
}
