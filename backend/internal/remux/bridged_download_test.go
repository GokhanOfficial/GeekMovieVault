package remux

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDownloadAvoidsDuplicateHLSRendition(t *testing.T) {
	probe, err := ParseProbeJSON([]byte(`{"format":{"format_name":"hls"},"streams":[
		{"codec_type":"subtitle","codec_name":"webvtt","tags":{"language":"en","comment":"English"}},
		{"codec_type":"subtitle","codec_name":"webvtt","tags":{"language":"en","comment":"English SDH"}},
		{"codec_type":"video","codec_name":"h264"}
	]}`))
	if err != nil {
		t.Fatal(err)
	}
	probe.ExternalHLSSubtitles = []HLSSubtitleInput{{URL: "https://media.example/english.vtt", Language: "en", Title: "English"}}
	for _, format := range []string{"mp4", "mkv"} {
		args := BuildDownloadArgs("https://media.example/main.m3u8", nil, format, probe)
		assertNotContains(t, args, "0:s?")
		assertNotContains(t, args, "0:s:0")
		assertContainsSeq(t, args, "-map", "0:s:1")
		assertContainsSeq(t, args, "-map", "1:0")
		assertContainsSeq(t, args, "-metadata:s:s:1", "language=eng")
	}
}

// Exercise the actual demuxer and both output muxers. The existing HLS
// rendition must survive, but the selected external track must win by default.
func TestBridgedDownloadSelectedSubtitle(t *testing.T) {
	for _, binary := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(binary); err != nil {
			t.Skipf("%s not installed", binary)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	dir := t.TempDir()
	run := func(t *testing.T, name string, args ...string) []byte {
		t.Helper()
		cmd := exec.CommandContext(ctx, name, args...)
		cmd.Dir = dir
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("%s failed: %v, %s", name, err, stderr.String())
		}
		return out
	}
	run(t, "ffmpeg", "-v", "error", "-f", "lavfi", "-i", "testsrc2=size=128x72:rate=10", "-f", "lavfi", "-i", "sine=frequency=250:sample_rate=44100", "-t", "3", "-c:v", "libx264", "-threads", "1", "-g", "10", "-c:a", "aac", "-f", "hls", "-hls_time", "1", "-hls_playlist_type", "vod", "video.m3u8")
	for name, body := range map[string]string{
		"index.m3u8":   "#EXTM3U\n#EXT-X-MEDIA:TYPE=SUBTITLES,GROUP-ID=\"sub\",NAME=\"English\",LANGUAGE=\"en\",DEFAULT=YES,URI=\"track.m3u8\"\n#EXT-X-STREAM-INF:BANDWIDTH=400000,SUBTITLES=\"sub\"\nvideo.m3u8\n",
		"track.m3u8":   "#EXTM3U\n#EXT-X-TARGETDURATION:3\n#EXTINF:3,\nembedded.vtt\n#EXT-X-ENDLIST\n",
		"embedded.vtt": "WEBVTT\n\n00:00:00.500 --> 00:00:01.500\nHello\n",
		"selected.vtt": "WEBVTT\n\n00:00:00.500 --> 00:00:01.500\nİyi seyirler\n",
		"empty.vtt":    "WEBVTT\n\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	server := httptest.NewServer(http.FileServer(http.Dir(dir)))
	defer server.Close()
	valid := func(u string) error {
		if !strings.HasPrefix(u, server.URL+"/") {
			return errors.New("outside bridge")
		}
		return nil
	}
	mgr := NewManager(Config{TempDir: t.TempDir()})
	defer mgr.Shutdown()
	selected := HLSSubtitleInput{URL: server.URL + "/selected.vtt", Title: "Türkçe", Language: "tr"}
	for _, format := range []string{"mp4", "mkv"} {
		t.Run(format, func(t *testing.T) {
			var dst bytes.Buffer
			written, err := mgr.StreamBridgedDownload(ctx, &dst, server.URL+"/index.m3u8", format, valid, &selected)
			if err != nil || written == 0 || written != int64(dst.Len()) {
				t.Fatalf("download: %d bytes, %v", written, err)
			}
			file := "result." + format
			if err := os.WriteFile(filepath.Join(dir, file), dst.Bytes(), 0600); err != nil {
				t.Fatal(err)
			}
			out := run(t, "ffprobe", "-v", "error", "-show_streams", "-of", "json", file)
			var parsed ffprobeJSON
			if err := json.Unmarshal(out, &parsed); err != nil {
				t.Fatal(err)
			}
			if len(parsed.Streams) != 4 || parsed.Streams[0].CodecName != "h264" || parsed.Streams[1].CodecName != "aac" {
				t.Fatalf("expected video, audio and two subtitles: %s", out)
			}
			for _, stream := range parsed.Streams[2:] {
				if stream.CodecType != "subtitle" {
					t.Fatalf("unexpected stream: %+v", stream)
				}
				lang := tagFold(stream.Tags, "language")
				if lang == "tur" {
					if stream.Disposition["default"] != 1 || (tagFold(stream.Tags, "title") != "Türkçe" && tagFold(stream.Tags, "handler_name") != "Türkçe") {
						t.Errorf("wrong selected track metadata: %+v", stream)
					}
				} else if lang != "eng" || stream.Disposition["default"] != 0 {
					t.Errorf("incorrect existing subtitle: %+v", stream)
				}
			}
			for lang, content := range map[string]string{"tur": "İyi seyirler", "eng": "Hello"} {
				cue := run(t, "ffmpeg", "-v", "error", "-i", file, "-map", "0:s:m:language:"+lang, "-f", "srt", "pipe:1")
				if !bytes.Contains(cue, []byte(content)) {
					t.Errorf("missing %s cue in %q", lang, cue)
				}
			}
		})
	}
	// The same selected track can also be added to a direct file.
	for _, source := range []string{"result.mp4", "result.mkv"} {
		var dst bytes.Buffer
		if _, err := mgr.StreamBridgedDownload(ctx, &dst, server.URL+"/"+source, "mkv", valid, &selected); err != nil {
			t.Fatalf("remux direct %s: %v", source, err)
		}
		if !bytes.Contains(dst.Bytes(), []byte("İyi seyirler")) {
			t.Fatalf("missing selected cue in direct %s", source)
		}
	}
	selected.URL = server.URL + "/empty.vtt"
	if n, err := mgr.StreamBridgedDownload(ctx, io.Discard, server.URL+"/index.m3u8", "mp4", valid, &selected); n != 0 || !errors.Is(err, ErrSelectedSubtitle) {
		t.Errorf("empty selection silently accepted: %d bytes, %v", n, err)
	}
}

func TestBridgedDownloadChecksAddressesBeforeStarting(t *testing.T) {
	mgr := NewManager(Config{TempDir: t.TempDir()})
	defer mgr.Shutdown()
	for _, selected := range []*HLSSubtitleInput{nil, {URL: "https://subtitle.test/not-local.vtt"}} {
		url := "http://127.0.0.1:1234/not-local.test.m3u8"
		if selected != nil {
			url = "http://127.0.0.1:1234/index.m3u8"
		}
		rejected := false
		validate := func(target string) error {
			if strings.Contains(target, ".test") {
				rejected = true
				return errors.New("rejected " + target)
			}
			return nil
		}
		ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
		n, err := mgr.StreamBridgedDownload(ctx, io.Discard, url, "mp4", validate, selected)
		cancel()
		if !rejected || n != 0 || err == nil || strings.Contains(err.Error(), ".test") {
			t.Errorf("validation: rejected=%t bytes=%d error=%v", rejected, n, err)
		}
	}
}
