package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"geekmovievault/internal/provider"
	"geekmovievault/internal/proxy"
	"geekmovievault/internal/remux"
)

func downloadURL(sourceID, media, mediaType, extra string) string {
	return strings.Replace(playURL(sourceID, media, mediaType, extra), "/api/stream/play", "/api/stream/download", 1)
}

func writeFakeRemuxBinaries(t *testing.T, dir string, argsOut string) (ffmpegPath, ffprobePath string) {
	t.Helper()

	ffprobePath = filepath.Join(dir, "ffprobe")
	probeScript := `#!/bin/sh
cat <<'EOF'
{"format":{"duration":"120.0"},"streams":[
  {"index":0,"codec_type":"video","codec_name":"h264","width":1920,"height":1080},
  {"index":1,"codec_type":"audio","codec_name":"aac","tags":{"language":"tur","title":"Turkish"},"disposition":{"default":1}},
  {"index":2,"codec_type":"audio","codec_name":"aac","tags":{"language":"eng","title":"English"}},
  {"index":3,"codec_type":"subtitle","codec_name":"subrip","tags":{"language":"tur","title":"Türkçe"},"disposition":{"default":1}}
]}
EOF
`
	if err := os.WriteFile(ffprobePath, []byte(probeScript), 0o755); err != nil {
		t.Fatalf("write fake ffprobe: %v", err)
	}

	ffmpegPath = filepath.Join(dir, "ffmpeg")
	ffmpegScript := `#!/bin/sh
if [ -n "` + argsOut + `" ]; then
  printf '%s\n' "$@" >> "` + argsOut + `"
fi
last=""
out=""
for arg in "$@"; do
  last="$arg"
  case "$arg" in
    *.m3u8) out="$arg" ;;
  esac
done
if [ "$last" = "pipe:1" ]; then
  printf 'REMUXED_BINARY_STREAM_BYTES'
  exit 0
fi
dir="$(dirname "$out")"
cat > "$dir/master.m3u8" <<'EOF'
#EXTM3U
#EXT-X-VERSION:3
#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID="group_aud",NAME="Turkish",LANGUAGE="tur",DEFAULT=YES,URI="stream_0.m3u8"
#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID="group_aud",NAME="English",LANGUAGE="eng",DEFAULT=NO,URI="stream_1.m3u8"
#EXT-X-STREAM-INF:BANDWIDTH=4000000,AUDIO="group_aud"
stream_2.m3u8
EOF
printf '#EXTM3U\n#EXT-X-TARGETDURATION:4\n#EXTINF:4.0,\nseg_2_00000.ts\n' > "$dir/stream_2.m3u8"
printf '\107SEGMENT_TS_PAYLOAD' > "$dir/seg_2_00000.ts"
printf 'WEBVTT\n\n00:00:01.000 --> 00:00:02.000\nSelam\n' > "$dir/sub_0.vtt"
sleep 30
`
	if err := os.WriteFile(ffmpegPath, []byte(ffmpegScript), 0o755); err != nil {
		t.Fatalf("write fake ffmpeg: %v", err)
	}
	return ffmpegPath, ffprobePath
}

func attachTestRemuxManager(t *testing.T, h *Handler, cfg remux.Config) *remux.Manager {
	t.Helper()
	mgr := remux.NewManager(cfg)
	h.builtRemux = mgr
	t.Cleanup(mgr.Shutdown)
	return mgr
}

func TestDownloadRefusesAnonymousAndBadFormat(t *testing.T) {
	h, fake := playbackHandler(t, nil)

	// Anonymous -> 401
	rec := doGet(h.Download, downloadURL("stub:1080p:abcdef0123456789", "tmdb:movie:603", "movie", ""))
	statusIs(t, rec, http.StatusUnauthorized)
	if len(fake.resolvedIDs()) != 0 {
		t.Fatal("anonymous request should not resolve provider")
	}

	// Authenticated with unsupported format -> 400
	user := newUser(t, h.DB, "alice", false)
	recBad := doGet(h.Download, downloadURL("stub:1080p:abcdef0123456789", "tmdb:movie:603", "movie", "&format=avi"), withUser(&user))
	statusIs(t, recBad, http.StatusBadRequest)
}

func TestDownloadHLSRemuxMKVAndMP4(t *testing.T) {
	tmp := t.TempDir()
	argsFile := filepath.Join(tmp, "args.txt")
	ffmpegPath, ffprobePath := writeFakeRemuxBinaries(t, tmp, argsFile)

	var upstreamHits atomic.Int32
	upstream := hlsServer(t, func(w http.ResponseWriter, r *http.Request) {
		upstreamHits.Add(1)
		if r.Header.Get("Accept") != "*/*" || r.Header.Get("Referer") != "https://player.example/" {
			t.Errorf("missing upstream headers: %v", r.Header)
		}
		_, _ = w.Write([]byte("#EXTM3U\n#EXT-X-TARGETDURATION:5\n#EXTINF:5,\npart?index=1\n#EXT-X-ENDLIST\n"))
	})
	h, fake := playbackHandler(t, nil)
	fake.candidate = provider.Candidate{
		Provider: "stub",
		URL:      upstream.URL + "/streams/movie.m3u8",
		Format:   provider.FormatHLS,
		Headers:  map[string]string{"Referer": "https://player.example/"},
	}
	attachTestRemuxManager(t, h, remux.Config{
		TempDir:     filepath.Join(tmp, "remux"),
		FFmpegPath:  ffmpegPath,
		FFprobePath: ffprobePath,
	})
	user := newUser(t, h.DB, "alice", false)

	t.Run("default mkv", func(t *testing.T) {
		rec := doGet(h.Download, downloadURL("stub:1080p:abcdef0123456789", "tmdb:movie:603", "movie", ""), withUser(&user))
		statusIs(t, rec, http.StatusOK)

		if ct := rec.Header().Get("Content-Type"); ct != "video/x-matroska" {
			t.Errorf("Content-Type = %q, want video/x-matroska", ct)
		}
		if cd := rec.Header().Get("Content-Disposition"); !strings.Contains(cd, "attachment") || !strings.Contains(cd, ".mkv") {
			t.Errorf("Content-Disposition = %q, want attachment with .mkv", cd)
		}
		if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("missing nosniff header")
		}
		if rec.Header().Get("X-Accel-Buffering") != "no" {
			t.Errorf("missing X-Accel-Buffering: no")
		}
		const wantBody = "REMUXED_BINARY_STREAM_BYTES"
		if rec.Body.String() != wantBody {
			t.Errorf("body = %q, want %q", rec.Body.String(), wantBody)
		}

		// Verify download_logs recorded exact remuxed bytes.
		var logged int64
		if err := h.DB.Get(&logged, `SELECT bytes_transferred FROM download_logs WHERE user_id = ?`, user.ID); err != nil {
			t.Fatalf("read download_logs: %v", err)
		}
		if logged != int64(len(wantBody)) {
			t.Errorf("bytes_transferred = %d, want %d", logged, len(wantBody))
		}

		argsRaw, err := os.ReadFile(argsFile)
		if err != nil {
			t.Fatalf("read ffmpeg args: %v", err)
		}
		if upstreamHits.Load() == 0 || !strings.Contains(string(argsRaw), "http://127.0.0.1:") || strings.Contains(string(argsRaw), upstream.URL) || strings.Contains(string(argsRaw), "player.example") || strings.Contains(string(argsRaw), "-headers") || strings.Contains(string(argsRaw), "-allowed_extensions") {
			t.Errorf("expected only local bridge addresses and default extension checks in ffmpeg args:\n%s", string(argsRaw))
		}
		if !strings.Contains(string(argsRaw), "matroska") {
			t.Errorf("expected matroska format in ffmpeg args:\n%s", string(argsRaw))
		}
	})

	t.Run("explicit mp4", func(t *testing.T) {
		_ = os.Remove(argsFile)
		rec := doGet(h.Download, downloadURL("stub:1080p:abcdef0123456789", "tmdb:movie:603", "movie", "&format=mp4"), withUser(&user))
		statusIs(t, rec, http.StatusOK)

		if ct := rec.Header().Get("Content-Type"); ct != "video/mp4" {
			t.Errorf("Content-Type = %q, want video/mp4", ct)
		}
		if cd := rec.Header().Get("Content-Disposition"); !strings.Contains(cd, "attachment") || !strings.Contains(cd, ".mp4") {
			t.Errorf("Content-Disposition = %q, want attachment with .mp4", cd)
		}
		argsRaw, _ := os.ReadFile(argsFile)
		if !strings.Contains(string(argsRaw), "frag_keyframe+delay_moov+default_base_moof") {
			t.Errorf("expected fMP4 movflags in ffmpeg args:\n%s", string(argsRaw))
		}
	})
}

func TestDownloadDirectMP4BypassesFFmpeg(t *testing.T) {
	const payload = "DIRECT_MP4_FILE_BYTES_0123456789"
	upstream := hlsServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "video/mp4")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(payload))
	})

	h, fake := playbackHandler(t, nil)
	fake.candidate = provider.Candidate{
		Provider: "stub",
		URL:      upstream.URL + "/Film-2024.mp4",
		Format:   provider.FormatMP4,
	}
	// Point ffmpeg at a nonexistent binary to prove it is never invoked for MP4.
	attachTestRemuxManager(t, h, remux.Config{
		TempDir:     filepath.Join(t.TempDir(), "remux"),
		FFmpegPath:  "/nonexistent/ffmpeg",
		FFprobePath: "/nonexistent/ffprobe",
	})
	user := newUser(t, h.DB, "bob", false)

	rec := doGet(h.Download, downloadURL("stub:1080p:abcdef0123456789", "tmdb:movie:603", "movie", ""), withUser(&user))
	statusIs(t, rec, http.StatusOK)
	if rec.Body.String() != payload {
		t.Errorf("body = %q, want %q", rec.Body.String(), payload)
	}
	if cd := rec.Header().Get("Content-Disposition"); !strings.Contains(cd, "attachment") {
		t.Errorf("Content-Disposition = %q, want attachment", cd)
	}
}

func TestRemuxServeHLSAndSignedAssets(t *testing.T) {
	tmp := t.TempDir()
	ffmpegPath, ffprobePath := writeFakeRemuxBinaries(t, tmp, "")

	h, _ := playbackHandler(t, nil)
	attachTestRemuxManager(t, h, remux.Config{
		TempDir:        filepath.Join(tmp, "remux"),
		FFmpegPath:     ffmpegPath,
		FFprobePath:    ffprobePath,
		MaxSessions:    2,
		StartupTimeout: 5 * time.Second,
	})

	candidate := provider.Candidate{
		Provider: "stub",
		URL:      "https://cdn.example/dual-audio.mkv",
		Format:   provider.FormatMP4,
		Headers:  map[string]string{"Referer": "https://cdn.example/"},
	}

	req := httptest.NewRequest(http.MethodGet, "/api/stream/play?hls=1", nil)
	rec := httptest.NewRecorder()
	h.ServeRemuxHLS(rec, req, candidate)

	statusIs(t, rec, http.StatusOK)
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "application/vnd.apple.mpegurl") {
		t.Errorf("Content-Type = %q, want mpegurl", ct)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", cc)
	}

	master := rec.Body.String()
	if !strings.Contains(master, "#EXT-X-MEDIA:TYPE=SUBTITLES") {
		t.Fatalf("expected injected subtitle track in master.m3u8:\n%s", master)
	}

	// Extract signed stream_2.m3u8 URL and sub_0.m3u8 URL from master playlist.
	streamURL := findSignedRemuxURL(master, "stream_2.m3u8")
	if streamURL == "" {
		t.Fatalf("missing signed stream_2.m3u8 URL in master:\n%s", master)
	}
	subPlURL := findSignedRemuxURL(master, "sub_0.m3u8")
	if subPlURL == "" {
		t.Fatalf("missing signed sub_0.m3u8 URL in master:\n%s", master)
	}

	// Fetch signed variant playlist -> must contain signed segment URL.
	varRec := callRemuxAsset(t, h, streamURL)
	statusIs(t, varRec, http.StatusOK)
	segURL := findSignedRemuxURL(varRec.Body.String(), "seg_2_00000.ts")
	if segURL == "" {
		t.Fatalf("missing signed seg_2_00000.ts URL in variant playlist:\n%s", varRec.Body.String())
	}

	// Fetch signed TS segment -> must return video/mp2t and exact payload.
	segRec := callRemuxAsset(t, h, segURL)
	statusIs(t, segRec, http.StatusOK)
	if ct := segRec.Header().Get("Content-Type"); ct != "video/mp2t" {
		t.Errorf("segment Content-Type = %q, want video/mp2t", ct)
	}
	if segRec.Body.String() != "\107SEGMENT_TS_PAYLOAD" {
		t.Errorf("unexpected segment body: %q", segRec.Body.String())
	}

	// Fetch signed subtitle playlist -> must contain signed sub_0.vtt URL.
	subPlRec := callRemuxAsset(t, h, subPlURL)
	statusIs(t, subPlRec, http.StatusOK)
	vttURL := findSignedRemuxURL(subPlRec.Body.String(), "sub_0.vtt")
	if vttURL == "" {
		t.Fatalf("missing signed sub_0.vtt URL in subtitle playlist:\n%s", subPlRec.Body.String())
	}

	// Fetch signed WebVTT file -> must return text/vtt.
	vttRec := callRemuxAsset(t, h, vttURL)
	statusIs(t, vttRec, http.StatusOK)
	if ct := vttRec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/vtt") {
		t.Errorf("subtitle Content-Type = %q, want text/vtt", ct)
	}
	if !strings.Contains(vttRec.Body.String(), "WEBVTT") || !strings.Contains(vttRec.Body.String(), "Selam") {
		t.Errorf("unexpected VTT body: %q", vttRec.Body.String())
	}
}

func TestRemuxAssetSecurityAndTraversal(t *testing.T) {
	tmp := t.TempDir()
	ffmpegPath, ffprobePath := writeFakeRemuxBinaries(t, tmp, "")

	h, _ := playbackHandler(t, nil)
	mgr := attachTestRemuxManager(t, h, remux.Config{
		TempDir:        filepath.Join(tmp, "remux"),
		FFmpegPath:     ffmpegPath,
		FFprobePath:    ffprobePath,
		StartupTimeout: 5 * time.Second,
	})

	// Create a secret file outside the session directory to ensure traversal cannot read it.
	secretFile := filepath.Join(tmp, "remux", "secret.txt")
	if err := os.WriteFile(secretFile, []byte("TOP_SECRET"), 0o600); err != nil {
		t.Fatal(err)
	}

	sess, err := mgr.StartOrGet(context.Background(), "sec-test", "stub", "https://cdn.example/movie.mkv", nil)
	if err != nil {
		t.Fatalf("StartOrGet: %v", err)
	}
	futureExp := time.Now().Add(time.Hour).Unix()
	pastExp := time.Now().Add(-time.Minute).Unix()

	cases := []struct {
		name      string
		sessionID string
		filename  string
		exp       int64
		sig       string
		wantCode  int
	}{
		{
			name:      "missing signature",
			sessionID: sess.ID,
			filename:  "master.m3u8",
			exp:       futureExp,
			sig:       "",
			wantCode:  http.StatusForbidden,
		},
		{
			name:      "forged signature",
			sessionID: sess.ID,
			filename:  "master.m3u8",
			exp:       futureExp,
			sig:       signRemuxAsset("wrong-secret", sess.ID, "master.m3u8", futureExp),
			wantCode:  http.StatusForbidden,
		},
		{
			name:      "replayed signature for another file",
			sessionID: sess.ID,
			filename:  "seg_2_00000.ts",
			exp:       futureExp,
			sig:       signRemuxAsset(h.jwtSecret(), sess.ID, "master.m3u8", futureExp),
			wantCode:  http.StatusForbidden,
		},
		{
			name:      "expired signature",
			sessionID: sess.ID,
			filename:  "master.m3u8",
			exp:       pastExp,
			sig:       signRemuxAsset(h.jwtSecret(), sess.ID, "master.m3u8", pastExp),
			wantCode:  http.StatusForbidden,
		},
		{
			name:      "signed path traversal filename",
			sessionID: sess.ID,
			filename:  "../secret.txt",
			exp:       futureExp,
			sig:       signRemuxAsset(h.jwtSecret(), sess.ID, "../secret.txt", futureExp),
			wantCode:  http.StatusForbidden,
		},
		{
			name:      "signed disallowed extension",
			sessionID: sess.ID,
			filename:  "secret.txt",
			exp:       futureExp,
			sig:       signRemuxAsset(h.jwtSecret(), sess.ID, "secret.txt", futureExp),
			wantCode:  http.StatusForbidden,
		},
		{
			name:      "signed path traversal session id",
			sessionID: "../remux",
			filename:  "master.m3u8",
			exp:       futureExp,
			sig:       signRemuxAsset(h.jwtSecret(), "../remux", "master.m3u8", futureExp),
			wantCode:  http.StatusForbidden,
		},
		{
			name:      "unknown session with valid signature",
			sessionID: "abcdef0123456789abcdef01",
			filename:  "master.m3u8",
			exp:       futureExp,
			sig:       signRemuxAsset(h.jwtSecret(), "abcdef0123456789abcdef01", "master.m3u8", futureExp),
			wantCode:  http.StatusNotFound,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			q := url.Values{}
			q.Set("e", strconv.FormatInt(tc.exp, 10))
			if tc.sig != "" {
				q.Set("k", tc.sig)
			}
			rec := doGet(
				h.RemuxAsset,
				"/api/stream/remux/placeholder/placeholder?"+q.Encode(),
				withPathValue("sessionID", tc.sessionID),
				withPathValue("filename", tc.filename),
			)
			statusIs(t, rec, tc.wantCode)
			if strings.Contains(rec.Body.String(), "TOP_SECRET") {
				t.Fatal("leaked secret file contents!")
			}
		})
	}
}

func TestRemuxServeHLSCapacityAndShutdown(t *testing.T) {
	tmp := t.TempDir()
	ffmpegPath, ffprobePath := writeFakeRemuxBinaries(t, tmp, "")

	h, _ := playbackHandler(t, func(_ *fakeSources, _ *proxy.Streamer) {})
	mgr := remux.NewManager(remux.Config{
		TempDir:        filepath.Join(tmp, "remux"),
		FFmpegPath:     ffmpegPath,
		FFprobePath:    ffprobePath,
		MaxSessions:    1,
		StartupTimeout: 5 * time.Second,
	})
	h.builtRemux = mgr

	// First session occupies the single slot.
	rec1 := httptest.NewRecorder()
	h.ServeRemuxHLS(rec1, httptest.NewRequest(http.MethodGet, "/api/stream/play?hls=1", nil), provider.Candidate{
		Provider: "stub",
		URL:      "https://cdn.example/one.mkv",
		Format:   provider.FormatMP4,
	})
	statusIs(t, rec1, http.StatusOK)

	// Second distinct URL must answer 503 + Retry-After.
	rec2 := httptest.NewRecorder()
	h.ServeRemuxHLS(rec2, httptest.NewRequest(http.MethodGet, "/api/stream/play?hls=1", nil), provider.Candidate{
		Provider: "stub",
		URL:      "https://cdn.example/two.mkv",
		Format:   provider.FormatMP4,
	})
	statusIs(t, rec2, http.StatusServiceUnavailable)
	if rec2.Header().Get("Retry-After") == "" {
		t.Error("expected Retry-After header on 503 capacity response")
	}

	h.ShutdownRemux()
	if mgr.ActiveCount() != 0 {
		t.Errorf("expected ActiveCount == 0 after ShutdownRemux, got %d", mgr.ActiveCount())
	}
}

func findSignedRemuxURL(playlist, filename string) string {
	needle := "/" + filename + "?"
	for _, line := range strings.Split(playlist, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "/api/stream/remux/") && strings.Contains(line, needle) {
			return line
		}
		if idx := strings.Index(line, `URI="/api/stream/remux/`); idx >= 0 {
			rest := line[idx+len(`URI="`):]
			if end := strings.IndexByte(rest, '"'); end >= 0 {
				candidate := rest[:end]
				if strings.Contains(candidate, needle) {
					return candidate
				}
			}
		}
	}
	return ""
}

func callRemuxAsset(t *testing.T, h *Handler, signedURL string) *httptest.ResponseRecorder {
	t.Helper()
	u, err := url.Parse(signedURL)
	if err != nil {
		t.Fatalf("parse signed URL %q: %v", signedURL, err)
	}
	trimmed := strings.TrimPrefix(u.Path, "/api/stream/remux/")
	parts := strings.SplitN(trimmed, "/", 2)
	if len(parts) != 2 {
		t.Fatalf("unexpected remux URL path: %q", u.Path)
	}
	return doGet(
		h.RemuxAsset,
		signedURL,
		withPathValue("sessionID", parts[0]),
		withPathValue("filename", parts[1]),
	)
}

func TestRemuxSingleAudioWithoutSubtitles(t *testing.T) {
	dir := t.TempDir()
	ffmpeg, ffprobe := writeFakeRemuxBinaries(t, dir, "")
	if err := os.WriteFile(ffprobe, []byte(`#!/bin/sh
echo '{"streams":[{"codec_type":"video","codec_name":"h264"},{"codec_type":"audio","codec_name":"aac"}]}'
`), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ffmpeg, []byte(`#!/bin/sh
for last do :; done
printf '#EXTM3U\n#EXTINF:4,\nseg_00000.ts\n' > "$last"
echo segment > "$(dirname "$last")/seg_00000.ts"
`), 0755); err != nil {
		t.Fatal(err)
	}
	h, _ := playbackHandler(t, nil)
	attachTestRemuxManager(t, h, remux.Config{TempDir: filepath.Join(dir, "out"), FFmpegPath: ffmpeg, FFprobePath: ffprobe})
	rec := httptest.NewRecorder()
	h.ServeRemuxHLS(rec, httptest.NewRequest(http.MethodGet, "/api/stream/play?hls=1", nil), provider.Candidate{Provider: "stub", URL: "https://cdn.example/movie.mp4", Format: provider.FormatMP4})
	statusIs(t, rec, 200)
	media := callRemuxAsset(t, h, findSignedRemuxURL(rec.Body.String(), "media.m3u8"))
	statusIs(t, media, 200)
	statusIs(t, callRemuxAsset(t, h, findSignedRemuxURL(media.Body.String(), "seg_00000.ts")), 200)
}
