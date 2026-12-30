package handler

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os/exec"
	"strings"
	"testing"
	"time"

	"geekmovievault/internal/catalog"
	"geekmovievault/internal/provider"
	"geekmovievault/internal/remux"
)

func testEpisodeTS(t *testing.T) []byte {
	t.Helper()
	for _, binary := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(binary); err != nil {
			t.Skipf("%s not installed", binary)
		}
	}
	segment, err := exec.CommandContext(t.Context(), "ffmpeg", "-v", "error",
		"-f", "lavfi", "-i", "testsrc2=size=128x72:rate=10",
		"-f", "lavfi", "-i", "sine=frequency=250:sample_rate=44100",
		"-t", "3", "-c:v", "libx264", "-threads", "1", "-g", "10", "-bf", "0",
		"-c:a", "aac", "-f", "mpegts", "pipe:1").Output()
	if err != nil {
		t.Fatal(err)
	}
	return segment
}

// Use real HTTP so the prepare request's context ends before the browser
// redeems the ticket. Cancelling the FFmpeg pipeline at that point truncates
// the attachment even if the first response looked successful.
func TestPreparedEpisodeDownload(t *testing.T) {
	segment := testEpisodeTS(t)
	upstream := hlsServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.RequestURI() {
		case "/episode":
			_, _ = io.WriteString(w, "#EXTM3U\n#EXT-X-TARGETDURATION:3\n#EXTINF:3,\npart?id=123%2B1\n#EXT-X-ENDLIST\n")
		case "/part?id=123%2B1":
			w.Header().Set("Content-Type", "video/mp2t")
			_, _ = w.Write(segment)
		default:
			http.NotFound(w, r)
		}
	})
	h, fake := playbackHandler(t, nil)
	fake.candidate = provider.Candidate{Provider: "stub", URL: upstream.URL + "/episode", Format: provider.FormatHLS}
	attachTestRemuxManager(t, h, remux.Config{TempDir: t.TempDir()})
	owner := newUser(t, h.DB, "viewer-a", false)
	id := catalog.ID{Type: catalog.TypeSerie, TMDBID: 123}
	expiry := time.Now().Add(time.Minute)
	h.downloadSubtitles.Put(downloadSubtitleKey{owner.ID, id, 1, 2, "sub-a"}, downloadSubtitleInfo{"tr", "Türkçe"}, expiry, maxSubtitleURLCache)
	h.subtitleBodies.Put("sub-a", []byte("WEBVTT\n\n00:00:00.500 --> 00:00:01.350\nMerhaba\n"), expiry, maxSubtitleBodyCache)

	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.Download(w, withContextUser(r, &owner))
	}))
	defer api.Close()
	client := api.Client()
	client.Timeout = 20 * time.Second
	for _, tc := range []struct {
		format, mime, params string
	}{
		{"mkv", "video/x-matroska", "&subtitle=sub-a&subtitleOffset=0.5"},
		{"mp4", "video/mp4", ""},
	} {
		t.Run(tc.format, func(t *testing.T) {
			prepare := downloadURL("stub:1080p:abcdef0123456789", id.String(), "serie",
				"&season=1&episode=2&prepare=1&format="+tc.format+tc.params)
			resp, err := client.Get(api.URL + prepare)
			if err != nil {
				t.Fatal(err)
			}
			var ready struct{ Ticket string }
			err = json.NewDecoder(resp.Body).Decode(&ready)
			resp.Body.Close()
			if err != nil || resp.StatusCode != 200 || ready.Ticket == "" {
				t.Fatalf("expected a download ticket, got %s (%s), decode error %v", resp.Status, resp.Header.Get("Content-Type"), err)
			}
			file, err := client.Get(api.URL + "/api/stream/download?ticket=" + url.QueryEscape(ready.Ticket))
			if err != nil {
				t.Fatal(err)
			}
			defer file.Body.Close()
			if file.StatusCode != 200 || file.Header.Get("Content-Type") != tc.mime || !strings.Contains(file.Header.Get("Content-Disposition"), "."+tc.format) {
				t.Fatalf("unexpected attachment: %s %v", file.Status, file.Header)
			}
			payload, err := io.ReadAll(file.Body)
			if err != nil {
				t.Fatal(err)
			}
			probe := exec.CommandContext(t.Context(), "ffprobe", "-v", "error", "-count_packets", "-show_entries", "stream=codec_name,nb_read_packets:stream_disposition=default", "-of", "json", "pipe:0")
			probe.Stdin = bytes.NewReader(payload)
			out, err := probe.Output()
			if err != nil {
				t.Fatal(err)
			}
			var result struct {
				Streams []struct {
					Codec       string `json:"codec_name"`
					Packets     string `json:"nb_read_packets"`
					Disposition map[string]int
				}
			}
			if err := json.Unmarshal(out, &result); err != nil {
				t.Fatal(err)
			}
			streams := result.Streams
			if len(streams) < 2 || streams[0].Codec != "h264" || streams[0].Packets != "30" || streams[1].Codec != "aac" {
				t.Fatalf("incomplete download: %s", out)
			}
			if tc.params == "" {
				if len(streams) != 2 {
					t.Fatalf("unexpected extra tracks: %s", out)
				}
				return
			}
			if len(streams) != 3 || streams[2].Disposition["default"] != 1 {
				t.Fatalf("expected a default subtitle: %s", out)
			}
			cmd := exec.CommandContext(t.Context(), "ffmpeg", "-v", "error", "-i", "pipe:0", "-map", "0:s:m:language:tur", "-f", "srt", "pipe:1")
			cmd.Stdin = bytes.NewReader(payload)
			cues, err := cmd.CombinedOutput()
			if err != nil || !bytes.Contains(cues, []byte("Merhaba")) || !bytes.Contains(cues, []byte("00:00:01,0")) {
				t.Fatalf("expected the selected cue delayed by 500 ms, got %q (%v)", cues, err)
			}
		})
	}
}
