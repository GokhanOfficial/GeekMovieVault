package proxy

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

func bridgeStreamer(t *testing.T, handler http.HandlerFunc) (*Streamer, string) {
	t.Helper()
	up := httptest.NewServer(handler)
	t.Cleanup(up.Close)
	return NewStreamer(testConfig(), nil, WithHTTPClient(up.Client()), WithManifestClient(up.Client()),
		WithURLPolicy(func(raw string) error {
			if !strings.HasPrefix(raw, up.URL+"/") {
				return errors.New("outside fixture")
			}
			return nil
		}), WithHostPolicy(func(string) error { return nil })), up.URL
}

func bridgeRead(t *testing.T, raw, byteRange string, want int) string {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, raw, nil)
	if err != nil {
		t.Fatal(err)
	}
	if byteRange != "" {
		req.Header.Set("Range", byteRange)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	buf, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != want {
		t.Fatalf("status %d, want %d, read error %v", resp.StatusCode, want, err)
	}
	return string(buf)
}

func TestDownloadBridgeRewritesNestedHLS(t *testing.T) {
	s, origin := bridgeStreamer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Referer") != "https://provider-a.example/" {
			t.Error("lost provider header")
		}
		switch r.URL.RequestURI() {
		case "/master":
			http.Redirect(w, r, "/nested/playlist", http.StatusFound)
		case "/nested/playlist":
			fmt.Fprintln(w, "#EXTM3U\n#EXT-X-MEDIA:TYPE=SUBTITLES,GROUP-ID=\"subs\",NAME=\"one,two\",URI=\"subs\"\n#EXT-X-STREAM-INF:BANDWIDTH=2000\nvariant?q=secret")
		case "/nested/subs":
			fmt.Fprintln(w, "#EXTM3U\n#EXTINF:2,\ntext\n#EXT-X-ENDLIST")
		case "/nested/text":
			fmt.Fprint(w, "WEBVTT\n")
		case "/nested/variant?q=secret":
			fmt.Fprintln(w, "#EXTM3U\n#EXT-X-KEY:METHOD=AES-128,URI=\"key?k=secret\"\n#EXTINF:2,\npiece?sig=secret%2B1\n#EXT-X-ENDLIST")
		case "/nested/key?k=secret":
			fmt.Fprint(w, "0123456789abcdef")
		case "/nested/piece?sig=secret%2B1":
			http.ServeContent(w, r, "", time.Time{}, strings.NewReader("G123456"))
		default:
			t.Errorf("wrong resource %q", r.URL.RequestURI())
			http.NotFound(w, r)
		}
	})
	b, err := s.NewDownloadBridge(t.Context(), origin+"/master", map[string]string{"Referer": "https://provider-a.example/"}, true, []byte("WEBVTT\nchosen"))
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	urls := func(raw string, suffixes ...string) []string {
		t.Helper()
		body := bridgeRead(t, raw, "", 200)
		if strings.Contains(body, "secret") || strings.Contains(body, origin) {
			t.Fatal("upstream leaked")
		}
		links := regexp.MustCompile(`http://[^"\s]+`).FindAllString(body, -1)
		if len(links) != len(suffixes) {
			t.Fatalf("got %d links, want %d", len(links), len(suffixes))
		}
		for i, link := range links {
			if b.ValidateURL(link) != nil || !strings.HasSuffix(link, suffixes[i]) {
				t.Errorf("reference %d not local or wrong extension, want %q", i, suffixes[i])
			}
		}
		return links
	}
	variants := urls(b.InputURL, ".m3u8", ".m3u8")
	sub := urls(variants[0], ".vtt")
	if got := bridgeRead(t, sub[0], "", 200); got != "WEBVTT\n" {
		t.Error("wrong VTT")
	}
	pieces := urls(variants[1], ".key", ".ts")
	if got := bridgeRead(t, pieces[0], "", 200); got != "0123456789abcdef" {
		t.Error("wrong key")
	}
	if got := bridgeRead(t, pieces[1], "bytes=1-3", 206); got != "123" {
		t.Error("lost Range")
	}
	if got := bridgeRead(t, b.SubtitleURL, "", 200); got != "WEBVTT\nchosen" {
		t.Error("wrong selected subtitle")
	}
}

func TestDownloadBridgeRejectsUnissuedURLs(t *testing.T) {
	s, origin := bridgeStreamer(t, func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "", time.Time{}, strings.NewReader("media"))
	})
	if _, err := s.NewDownloadBridge(t.Context(), "file:///bad", nil, false, nil); err == nil {
		t.Fatal("accepted unsafe root")
	}
	b, err := s.NewDownloadBridge(t.Context(), origin+"/movie.mkv?q=secret", nil, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if b.ValidateURL(b.InputURL) != nil || strings.Contains(b.InputURL, "secret") || !strings.HasSuffix(b.InputURL, ".mkv") {
		t.Fatal("direct input not local MKV")
	}
	if got := bridgeRead(t, b.InputURL, "bytes=2-3", 206); got != "di" {
		t.Error("direct Range lost")
	}
	for _, extra := range []string{"?u=other", "/other"} {
		if b.ValidateURL(b.InputURL+extra) == nil {
			t.Fatal("accepted altered URL")
		}
		bridgeRead(t, b.InputURL+extra, "", 404)
	}
	if b.ValidateURL(origin+"/movie.mkv") == nil {
		t.Error("accepted upstream URL")
	}
	b.Close()
	if b.ValidateURL(b.InputURL) == nil {
		t.Error("accepted expired route")
	}
}

func TestDownloadBridgeRejectsUnsafePlaylists(t *testing.T) {
	for _, line := range []string{
		"#EXTINF:1,\nfile:///bad",
		"#EXT-X-KEY:METHOD=AES-128,URI=\"https://unknown.example/key\"",
		"#EXT-X-MAP:URI=bad",
		"#EXT-X-KEY:METHOD=AES-128,uri=\"https://unknown.example/key\"",
		"#EXT-X-MAP:URI=\"first\",URI=\"second\"",
		"#EXT-X-KEY:METHOD=AES-128,URI =\"other\"",
		"#EXT-X-MEDIA:TYPE=AUDIO,URI=\"unterminated",
		"#EXTINF:1,\n%ZZ",
		"#EXTINF:1,\nfirst\rhttps://unknown.example/bad",
	} {
		t.Run(line, func(t *testing.T) {
			s, origin := bridgeStreamer(t, func(w http.ResponseWriter, r *http.Request) {
				fmt.Fprintf(w, "#EXTM3U\n%s\n", line)
			})
			b, err := s.NewDownloadBridge(t.Context(), origin+"/playlist", nil, true, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer b.Close()
			if body := bridgeRead(t, b.InputURL, "", 502); strings.Contains(body, "unknown.example") {
				t.Fatal("error revealed upstream")
			}
		})
	}
}

// Smoke test the demuxer's extension checks against both common HLS layouts.
// The query and the extensionless paths must reach the origin verbatim.
func TestDownloadBridgeFFmpeg(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	for _, format := range []string{"mpegts", "fmp4"} {
		t.Run(format, func(t *testing.T) {
			dir := t.TempDir()
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			run := func(args ...string) []byte {
				cmd := exec.CommandContext(ctx, "ffmpeg", append([]string{"-v", "error"}, args...)...)
				cmd.Dir = dir
				out, err := cmd.CombinedOutput()
				if err != nil {
					t.Fatalf("ffmpeg: %v: %s", err, out)
				}
				return out
			}
			run("-f", "lavfi", "-i", "testsrc2=size=128x72:rate=5", "-t", "2", "-c:v", "libx264", "-threads", "1", "-g", "5", "-f", "hls", "-hls_time", "1", "-hls_segment_type", format, "-hls_segment_filename", "item%d", "media.m3u8")
			list, err := os.ReadFile(filepath.Join(dir, "media.m3u8"))
			if err != nil {
				t.Fatal(err)
			}
			body := strings.NewReplacer("item0", "item0?v=1", "item1", "item1?v=1", "init.mp4", "init?v=1").Replace(string(list))
			s, origin := bridgeStreamer(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/media" {
					fmt.Fprint(w, body)
					return
				}
				if r.URL.RawQuery != "v=1" {
					t.Error("missing query")
					http.NotFound(w, r)
					return
				}
				file := strings.TrimPrefix(r.URL.Path, "/")
				if file == "init" {
					file = "init.mp4"
				}
				http.ServeFile(w, r, filepath.Join(dir, file))
			})
			b, err := s.NewDownloadBridge(ctx, origin+"/media", nil, true, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer b.Close()
			out := run("-protocol_whitelist", "http,tcp,crypto", "-f", "hls", "-i", b.InputURL, "-map", "0:v:0", "-c", "copy", "-f", "framecrc", "pipe:1")
			if n := strings.Count(string(out), "\n0,"); n != 10 {
				t.Fatalf("got %d of 10 packets: %s", n, out)
			}
		})
	}
}
