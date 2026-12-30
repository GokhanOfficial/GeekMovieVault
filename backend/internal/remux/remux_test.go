package remux

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestRemuxParseProbeJSON(t *testing.T) {
	raw := []byte(`{
		"format": {"duration": "3625.40"},
		"streams": [
			{
				"index": 0, "codec_type": "video", "codec_name": "mjpeg",
				"width": 1200, "height": 1800,
				"disposition": {"attached_pic": 1}
			},
			{
				"index": 1, "codec_type": "video", "codec_name": "h264",
				"width": 1280, "height": 720, "bit_rate": "2500000"
			},
			{
				"index": 2, "codec_type": "video", "codec_name": "h264",
				"width": 1920, "height": 1080, "bit_rate": "5000000"
			},
			{
				"index": 3, "codec_type": "video", "codec_name": "h264",
				"width": 1920, "height": 1080,
				"tags": {"variant_bitrate": "8000000"}
			},
			{
				"index": 4, "codec_type": "audio", "codec_name": "aac", "channels": 2,
				"disposition": {"default": 1},
				"tags": {"language": "tur", "title": "Türkçe Dublaj"}
			},
			{
				"index": 5, "codec_type": "audio", "codec_name": "eac3", "channels": 6,
				"disposition": {"default": 0},
				"tags": {"language": "eng", "title": "English 5.1"}
			},
			{
				"index": 6, "codec_type": "subtitle", "codec_name": "subrip",
				"disposition": {"default": 1},
				"tags": {"language": "tur", "title": "Türkçe"}
			},
			{
				"index": 7, "codec_type": "subtitle", "codec_name": "hdmv_pgs_subtitle",
				"tags": {"language": "eng", "title": "English PGS"}
			},
			{
				"index": 8, "codec_type": "subtitle", "codec_name": "ass",
				"tags": {"language": "eng", "title": "English ASS"}
			},
			{
				"index": 9, "codec_type": "subtitle", "codec_name": "dvd_subtitle",
				"tags": {"language": "fra"}
			}
		]
	}`)

	res, err := ParseProbeJSON(raw)
	if err != nil {
		t.Fatalf("ParseProbeJSON failed: %v", err)
	}
	if !res.HasVideo {
		t.Fatal("expected HasVideo = true")
	}
	// Stream 0 is attached_pic (ignored), 1 is 720p (ord 1), 2 is 1080p 5Mbps (ord 2),
	// 3 is 1080p 8Mbps (ord 3) -> best video ordinal must be 3.
	if res.BestVideoIndex != 3 {
		t.Errorf("BestVideoIndex = %d, want 3", res.BestVideoIndex)
	}
	if res.VideoWidth != 1920 || res.VideoHeight != 1080 {
		t.Errorf("video dims = %dx%d, want 1920x1080", res.VideoWidth, res.VideoHeight)
	}
	if res.Duration < 3625 || res.Duration > 3626 {
		t.Errorf("Duration = %f, want ~3625.4", res.Duration)
	}
	if len(res.AudioTracks) != 2 {
		t.Fatalf("AudioTracks len = %d, want 2", len(res.AudioTracks))
	}
	if res.AudioTracks[0].Language != "tur" || !res.AudioTracks[0].Default || res.AudioTracks[0].AudioIndex != 0 {
		t.Errorf("unexpected audio[0]: %+v", res.AudioTracks[0])
	}
	if res.AudioTracks[1].Language != "eng" || res.AudioTracks[1].Default || res.AudioTracks[1].AudioIndex != 1 {
		t.Errorf("unexpected audio[1]: %+v", res.AudioTracks[1])
	}

	if len(res.SubtitleTracks) != 4 {
		t.Fatalf("SubtitleTracks len = %d, want 4", len(res.SubtitleTracks))
	}
	wantText := []bool{true, false, true, false}
	for i, want := range wantText {
		if res.SubtitleTracks[i].IsText != want {
			t.Errorf("subtitle[%d] (%s) IsText = %v, want %v",
				i, res.SubtitleTracks[i].Codec, res.SubtitleTracks[i].IsText, want)
		}
		if res.SubtitleTracks[i].SubtitleIndex != i {
			t.Errorf("subtitle[%d] SubtitleIndex = %d, want %d", i, res.SubtitleTracks[i].SubtitleIndex, i)
		}
	}
}

func TestRemuxBuildDownloadArgsMKV(t *testing.T) {
	headers := map[string]string{
		"Referer":    "https://cdn.example/\r\nX-Injected: bad",
		"User-Agent": "TestAgent/1.0",
		"Accept":     "*/*",
	}

	t.Run("empty probe fallback", func(t *testing.T) {
		args := BuildDownloadArgs("https://cdn.example/master.m3u8", headers, "", ProbeResult{})
		joined := strings.Join(args, " ")

		assertContainsSeq(t, args, "-user_agent", "TestAgent/1.0")
		assertContainsSeq(t, args, "-map", "0:v:0")
		assertContainsSeq(t, args, "-map", "0:a?")
		assertContainsSeq(t, args, "-map", "0:s?")
		assertContainsSeq(t, args, "-c", "copy")
		assertContainsSeq(t, args, "-f", "matroska")
		if args[len(args)-1] != "pipe:1" {
			t.Errorf("last arg = %q, want pipe:1", args[len(args)-1])
		}
		// HTTP options must precede -i.
		if indexOf(args, "-headers") > indexOf(args, "-i") {
			t.Errorf("-headers must appear before -i: %s", joined)
		}
		// CRLF injection stripped from Referer value.
		hdrVal := args[indexOf(args, "-headers")+1]
		if !strings.Contains(hdrVal, "Accept: */*\r\n") {
			t.Errorf("expected Accept header in %q", hdrVal)
		}
		if strings.Contains(hdrVal, "\r\nX-Injected:") {
			t.Errorf("CRLF header injection was not stripped: %q", hdrVal)
		}
		if strings.Contains(hdrVal, "User-Agent:") {
			t.Errorf("User-Agent should be passed via -user_agent, not duplicated in -headers: %q", hdrVal)
		}
	})

	t.Run("probed best video", func(t *testing.T) {
		probe := ProbeResult{HasVideo: true, BestVideoIndex: 2}
		args := BuildDownloadArgs("https://cdn.example/master.m3u8", nil, "mkv", probe)
		assertContainsSeq(t, args, "-map", "0:v:2")
		assertContainsSeq(t, args, "-map", "0:a?")
		assertContainsSeq(t, args, "-map", "0:s?")
		assertContainsSeq(t, args, "-c", "copy")
		assertContainsSeq(t, args, "-f", "matroska")
	})
}

func TestRemuxBuildDownloadArgsMP4(t *testing.T) {
	probe := ProbeResult{
		HasVideo:       true,
		BestVideoIndex: 1,
		AudioTracks: []AudioTrack{
			{AudioIndex: 0, Language: "tur"},
			{AudioIndex: 1, Language: "eng"},
		},
		SubtitleTracks: []SubtitleTrack{
			{SubtitleIndex: 0, Codec: "subrip", IsText: true, Language: "tur"},
			{SubtitleIndex: 1, Codec: "hdmv_pgs_subtitle", IsText: false, Language: "eng"},
			{SubtitleIndex: 2, Codec: "webvtt", IsText: true, Language: "eng"},
			{SubtitleIndex: 3, Codec: "dvd_subtitle", IsText: false, Language: "fra"},
		},
	}

	args := BuildDownloadArgs("https://cdn.example/master.m3u8", nil, "mp4", probe)
	assertContainsSeq(t, args, "-f", "hls")
	assertContainsSeq(t, args, "-allowed_extensions", "ALL")
	assertContainsSeq(t, args, "-map", "0:v:1")
	assertContainsSeq(t, args, "-map", "0:a:0")
	assertContainsSeq(t, args, "-map", "0:a:1")
	assertContainsSeq(t, args, "-map", "0:s:0")
	assertContainsSeq(t, args, "-map", "0:s:2")
	assertNotContains(t, args, "0:s:1")
	assertNotContains(t, args, "0:s:3")
	assertNotContains(t, args, "0:s?")
	assertContainsSeq(t, args, "-c:v", "copy")
	assertContainsSeq(t, args, "-c:a", "copy")
	assertContainsSeq(t, args, "-bsf:a:0", "aac_adtstoasc")
	assertContainsSeq(t, args, "-bsf:a:1", "aac_adtstoasc")
	assertContainsSeq(t, args, "-c:s", "mov_text")
	assertContainsSeq(t, args, "-movflags", "frag_keyframe+delay_moov+default_base_moof")
	assertContainsSeq(t, args, "-f", "mp4")
	if args[len(args)-1] != "pipe:1" {
		t.Errorf("last arg = %q, want pipe:1", args[len(args)-1])
	}

	// Bitmap-only subtitles on non-HLS MKV must omit -c:s mov_text and -allowed_extensions.
	bitmapOnly := ProbeResult{
		FormatName: "matroska,webm",
		HasVideo:   true,
		SubtitleTracks: []SubtitleTrack{
			{SubtitleIndex: 0, Codec: "hdmv_pgs_subtitle", IsText: false},
		},
	}
	argsBitmap := BuildDownloadArgs("https://cdn.example/video.mkv", nil, "mp4", bitmapOnly)
	assertNotContains(t, argsBitmap, "-c:s")
	assertNotContains(t, argsBitmap, "mov_text")
	assertNotContains(t, argsBitmap, "-allowed_extensions")
	assertNotContains(t, argsBitmap, "aac_adtstoasc")
}

func TestRemuxParseProbeJSONMultiProgramHLS(t *testing.T) {
	raw := []byte(`{
		"format": {"format_name": "hls"},
		"programs": [
			{"streams": [{"index": 0}, {"index": 1}, {"index": 2}, {"index": 3}]},
			{"streams": [{"index": 0}, {"index": 1}, {"index": 4}, {"index": 5}]}
		],
		"streams": [
			{"index": 0, "codec_type": "audio", "codec_name": "aac", "channels": 2, "tags": {"language": "tr"}},
			{"index": 1, "codec_type": "audio", "codec_name": "aac", "channels": 2, "tags": {"language": "en"}},
			{"index": 2, "codec_type": "video", "codec_name": "h264", "width": 1920, "height": 800, "tags": {"variant_bitrate": "2317833"}},
			{"index": 3, "codec_type": "audio", "codec_name": "aac", "channels": 2, "tags": {"variant_bitrate": "2317833"}},
			{"index": 4, "codec_type": "video", "codec_name": "h264", "width": 1152, "height": 480, "tags": {"variant_bitrate": "689730"}},
			{"index": 5, "codec_type": "audio", "codec_name": "aac", "channels": 2, "tags": {"variant_bitrate": "689730"}}
		]
	}`)

	res, err := ParseProbeJSON(raw)
	if err != nil {
		t.Fatalf("ParseProbeJSON failed: %v", err)
	}
	if !res.IsHLS {
		t.Fatal("expected IsHLS = true")
	}
	if res.BestVideoIndex != 0 || res.BestVideoStreamIndex != 2 {
		t.Fatalf("best video = (ord %d, idx %d), want (0, 2)", res.BestVideoIndex, res.BestVideoStreamIndex)
	}
	if len(res.AudioTracks) != 2 {
		t.Fatalf("AudioTracks len = %d, want 2 (dedicated tr/en renditions only): %+v", len(res.AudioTracks), res.AudioTracks)
	}
	if res.AudioTracks[0].Language != "tr" || res.AudioTracks[1].Language != "en" {
		t.Errorf("unexpected audio languages: %+v", res.AudioTracks)
	}

	res.ExternalHLSSubtitles = []HLSSubtitleInput{
		{URL: "https://cdn.example/sub_en.jpg", Language: "en", Title: "English", Default: true},
		{URL: "https://cdn.example/sub_tr.jpg", Language: "tr", Title: "Türkçe"},
	}

	mkvArgs := BuildDownloadArgs("https://cdn.example/vs/tt123", nil, "mkv", res)
	assertContainsSeq(t, mkvArgs, "-f", "hls")
	assertContainsSeq(t, mkvArgs, "-allowed_extensions", "ALL")
	assertContainsSeq(t, mkvArgs, "-f", "webvtt")
	assertContainsSeq(t, mkvArgs, "-i", "https://cdn.example/sub_en.jpg")
	assertContainsSeq(t, mkvArgs, "-i", "https://cdn.example/sub_tr.jpg")
	assertContainsSeq(t, mkvArgs, "-map", "0:a:0")
	assertContainsSeq(t, mkvArgs, "-map", "0:a:1")
	assertContainsSeq(t, mkvArgs, "-map", "1:0")
	assertContainsSeq(t, mkvArgs, "-map", "2:0")
	assertContainsSeq(t, mkvArgs, "-bsf:a:0", "aac_adtstoasc")
	assertContainsSeq(t, mkvArgs, "-bsf:a:1", "aac_adtstoasc")
	assertContainsSeq(t, mkvArgs, "-metadata:s:s:0", "language=eng")
	assertContainsSeq(t, mkvArgs, "-metadata:s:s:1", "language=tur")
	assertContainsSeq(t, mkvArgs, "-f", "matroska")

	mp4Args := BuildDownloadArgs("https://cdn.example/vs/tt123", nil, "mp4", res)
	assertContainsSeq(t, mp4Args, "-c:s", "mov_text")
	assertContainsSeq(t, mp4Args, "-map", "1:0")
	assertContainsSeq(t, mp4Args, "-map", "2:0")
	assertContainsSeq(t, mp4Args, "-metadata:s:a:0", "language=tur")
	assertContainsSeq(t, mp4Args, "-metadata:s:a:1", "language=eng")
	assertContainsSeq(t, mp4Args, "-f", "mp4")
}

func TestDiscoverHLSSubtitles(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/master", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`#EXTM3U
#EXT-X-MEDIA:TYPE=SUBTITLES,GROUP-ID="subs",NAME="Türkçe",LANGUAGE="tr",DEFAULT=YES,URI="sub_tr.gif"
#EXT-X-MEDIA:TYPE=SUBTITLES,GROUP-ID="subs",NAME="English",LANGUAGE="en",DEFAULT=NO,URI="direct_en.vtt"
#EXT-X-STREAM-INF:BANDWIDTH=2000000,SUBTITLES="subs"
video.m3u8
`))
	})
	mux.HandleFunc("/sub_tr.gif", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("#EXTM3U\n#EXTINF:100.0,\nsub_tr.jpg\n#EXT-X-ENDLIST\n"))
	})
	mux.HandleFunc("/direct_en.vtt", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("WEBVTT\n\n00:00:01.000 --> 00:00:02.000\nHello\n"))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	subs := DiscoverHLSSubtitles(context.Background(), srv.URL+"/master", nil, nil)
	if len(subs) != 2 {
		t.Fatalf("DiscoverHLSSubtitles len = %d, want 2: %+v", len(subs), subs)
	}
	if subs[0].URL != srv.URL+"/sub_tr.jpg" || subs[0].Language != "tr" || subs[0].Title != "Türkçe" || !subs[0].Default {
		t.Errorf("unexpected subs[0]: %+v", subs[0])
	}
	if subs[1].URL != srv.URL+"/direct_en.vtt" || subs[1].Language != "en" || subs[1].Title != "English" {
		t.Errorf("unexpected subs[1]: %+v", subs[1])
	}
}

func TestRemuxBuildHLSArgsSingleAudio(t *testing.T) {
	outDir := "/tmp/remux-test-single"
	probe := ProbeResult{
		HasVideo:       true,
		BestVideoIndex: 0,
		AudioTracks:    []AudioTrack{{AudioIndex: 0, Language: "eng"}},
	}

	args, subs := BuildHLSArgs("https://cdn.example/movie.mp4", nil, outDir, probe)
	for k, v := range map[string]string{"-readrate": "1.5", "-readrate_initial_burst": "60", "-rw_timeout": "15000000", "-reconnect_on_network_error": "1"} {
		assertContainsSeq(t, args, k, v)
	}
	if len(subs) != 0 {
		t.Fatalf("expected 0 subs, got %d", len(subs))
	}
	assertContainsSeq(t, args, "-c:v", "copy")
	assertContainsSeq(t, args, "-c:a", "copy")
	assertContainsSeq(t, args, "-f", "hls")
	assertContainsSeq(t, args, "-hls_time", "4")
	assertContainsSeq(t, args, "-hls_list_size", "0")
	assertContainsSeq(t, args, "-hls_playlist_type", "event")
	assertContainsSeq(t, args, "-hls_flags", "independent_segments+temp_file")
	assertNotContains(t, args, "-var_stream_map")
	assertNotContains(t, args, "-master_pl_name")
	if args[len(args)-1] != filepath.Join(outDir, "master.m3u8") {
		t.Errorf("output path = %q, want master.m3u8 in %s", args[len(args)-1], outDir)
	}
}

func TestRemuxBuildHLSArgsMultiAudioAndSubtitles(t *testing.T) {
	outDir := "/tmp/remux-test-dual"
	probe := ProbeResult{
		HasVideo:       true,
		BestVideoIndex: 1,
		AudioTracks: []AudioTrack{
			{AudioIndex: 0, Language: "tur", Title: "Turkish 5.1, Dub", Default: true},
			{AudioIndex: 1, Language: "eng", Title: "English Original", Default: false},
		},
		SubtitleTracks: []SubtitleTrack{
			{SubtitleIndex: 0, Language: "tur", Title: "Türkçe", Codec: "subrip", IsText: true, Default: true},
			{SubtitleIndex: 1, Language: "eng", Title: "PGS", Codec: "hdmv_pgs_subtitle", IsText: false},
			{SubtitleIndex: 2, Language: "eng", Title: "English", Codec: "ass", IsText: true},
		},
	}

	args, subs := BuildHLSArgs("https://cdn.example/dual.mkv", map[string]string{"Referer": "https://ref.test"}, outDir, probe)

	assertContainsSeq(t, args, "-map", "0:a:0")
	assertContainsSeq(t, args, "-map", "0:a:1")
	assertContainsSeq(t, args, "-map", "0:v:1")
	assertContainsSeq(t, args, "-c:v", "copy")
	assertContainsSeq(t, args, "-c:a", "copy")
	assertContainsSeq(t, args, "-master_pl_name", "master.m3u8")
	assertContainsSeq(t, args, "-hls_segment_filename", filepath.Join(outDir, "seg_%v_%05d.ts"))

	vsmIdx := indexOf(args, "-var_stream_map")
	if vsmIdx < 0 || vsmIdx+1 >= len(args) {
		t.Fatalf("missing -var_stream_map in %v", args)
	}
	vsm := args[vsmIdx+1]
	// Must have exactly 3 whitespace-separated variant groups: a:0, a:1, v:0.
	groups := strings.Fields(vsm)
	if len(groups) != 3 {
		t.Fatalf("var_stream_map groups = %q (len %d), want 3", vsm, len(groups))
	}
	if !strings.HasPrefix(groups[0], "a:0,agroup:aud,language:tur,name:") || !strings.HasSuffix(groups[0], ",default:yes") {
		t.Errorf("group[0] = %q", groups[0])
	}
	if !strings.HasPrefix(groups[1], "a:1,agroup:aud,language:eng,name:") || strings.Contains(groups[1], "default:yes") {
		t.Errorf("group[1] = %q", groups[1])
	}
	if groups[2] != "v:0,agroup:aud" {
		t.Errorf("group[2] = %q, want v:0,agroup:aud", groups[2])
	}

	// Only the 2 text subtitles are extracted; bitmap PGS is skipped.
	if len(subs) != 2 {
		t.Fatalf("subs len = %d, want 2", len(subs))
	}
	if subs[0].VTTFilename != "sub_0.vtt" || subs[0].PlaylistFilename != "sub_0.m3u8" || subs[0].SubtitleIndex != 0 {
		t.Errorf("unexpected subs[0]: %+v", subs[0])
	}
	if subs[1].VTTFilename != "sub_1.vtt" || subs[1].PlaylistFilename != "sub_1.m3u8" || subs[1].SubtitleIndex != 2 {
		t.Errorf("unexpected subs[1]: %+v", subs[1])
	}
	assertContainsSeq(t, args, "-map", "0:s:0")
	assertContainsSeq(t, args, "-map", "0:s:2")
	assertNotContains(t, args, "0:s:1")
	assertContainsSeq(t, args, "-c:s", "webvtt")
	assertContainsSeq(t, args, "-f", "webvtt")
}

func TestRemuxInjectSubtitlesAndPlaylist(t *testing.T) {
	subs := []SubtitleOutput{
		{Index: 0, Language: "tur", Name: "Türkçe", VTTFilename: "sub_0.vtt", PlaylistFilename: "sub_0.m3u8", Default: true},
		{Index: 1, Language: "eng", Name: "English", VTTFilename: "sub_1.vtt", PlaylistFilename: "sub_1.m3u8", Default: false},
	}

	t.Run("multivariant master", func(t *testing.T) {
		master := []byte("#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID=\"group_aud\",NAME=\"Turkish\",URI=\"stream_0.m3u8\"\n#EXT-X-STREAM-INF:BANDWIDTH=4000000,AUDIO=\"group_aud\"\nstream_2.m3u8\n")
		got := string(InjectSubtitlesIntoMaster(master, subs))
		if !strings.Contains(got, `#EXT-X-MEDIA:TYPE=SUBTITLES,GROUP-ID="subs",NAME="Türkçe",LANGUAGE="tur",DEFAULT=YES,AUTOSELECT=YES,URI="sub_0.m3u8"`) {
			t.Errorf("missing Turkish subtitle entry:\n%s", got)
		}
		if !strings.Contains(got, `#EXT-X-MEDIA:TYPE=SUBTITLES,GROUP-ID="subs",NAME="English",LANGUAGE="eng",DEFAULT=NO,AUTOSELECT=YES,URI="sub_1.m3u8"`) {
			t.Errorf("missing English subtitle entry:\n%s", got)
		}
		if !strings.Contains(got, `,SUBTITLES="subs"`) {
			t.Errorf("missing SUBTITLES group reference on EXT-X-STREAM-INF:\n%s", got)
		}
	})

	t.Run("single-variant media playlist wrapped", func(t *testing.T) {
		media := []byte("#EXTM3U\n#EXT-X-TARGETDURATION:4\n#EXTINF:4.0,\nseg_00000.ts\n")
		got := string(InjectSubtitlesIntoMaster(media, subs))
		if !strings.Contains(got, `#EXT-X-STREAM-INF:BANDWIDTH=4000000,SUBTITLES="subs"`) || !strings.Contains(got, "\nmedia.m3u8\n") {
			t.Errorf("expected multivariant wrapper referencing media.m3u8:\n%s", got)
		}
	})

	t.Run("subtitle VTT playlist", func(t *testing.T) {
		pl := string(BuildSubtitlePlaylist(subs[0], 123.2))
		if !strings.HasPrefix(pl, "#EXTM3U\n") || !strings.Contains(pl, "#EXT-X-TARGETDURATION:124\n") || !strings.Contains(pl, "\nsub_0.vtt\n") {
			t.Errorf("unexpected subtitle playlist:\n%s", pl)
		}
	})
}

func TestRemuxPathValidation(t *testing.T) {
	validIDs := []string{"abcdef0123456789abcdef01", "Session12345"}
	for _, id := range validIDs {
		if !IsValidSessionID(id) {
			t.Errorf("IsValidSessionID(%q) = false, want true", id)
		}
	}
	invalidIDs := []string{"", "short", "../etc", "abc/def12345", "abc def 12345", "abc-def-12345", "abc_def_12345"}
	for _, id := range invalidIDs {
		if IsValidSessionID(id) {
			t.Errorf("IsValidSessionID(%q) = true, want false", id)
		}
	}

	validFiles := []string{"master.m3u8", "stream_0.m3u8", "seg_00001.ts", "seg_1_00002.m4s", "sub_0.vtt", "media.m3u8"}
	for _, f := range validFiles {
		if !IsValidAssetFilename(f) {
			t.Errorf("IsValidAssetFilename(%q) = false, want true", f)
		}
	}
	invalidFiles := []string{
		"", ".", "..", "../master.m3u8", "a/b.ts", `a\b.ts`,
		"master.m3u8.txt", "secret.env", "sub_0.vtt\x00.ts", "bad space.ts",
		"foo..bar.ts",
	}
	for _, f := range invalidFiles {
		if IsValidAssetFilename(f) {
			t.Errorf("IsValidAssetFilename(%q) = true, want false", f)
		}
	}
}

func TestRemuxManagerLifecycleReuseIdleCleanupAndShutdown(t *testing.T) {
	tmpRoot := t.TempDir()
	remuxDir := filepath.Join(tmpRoot, "remux-work")
	if err := os.MkdirAll(remuxDir, 0o750); err != nil {
		t.Fatal(err)
	}

	// Plant a stale session directory (valid hex session ID) and an unrelated dir.
	staleDir := filepath.Join(remuxDir, "deadbeef0123456789abcdef")
	unrelatedDir := filepath.Join(remuxDir, "keep-me")
	if err := os.MkdirAll(staleDir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(unrelatedDir, 0o750); err != nil {
		t.Fatal(err)
	}

	fakeProbe := writeMockScript(t, tmpRoot, "ffprobe", `#!/bin/sh
cat <<'EOF'
{"format":{"duration":"90.5"},"streams":[
  {"index":0,"codec_type":"video","codec_name":"h264","width":1920,"height":1080},
  {"index":1,"codec_type":"audio","codec_name":"aac","tags":{"language":"tur","title":"Turkish"},"disposition":{"default":1}},
  {"index":2,"codec_type":"audio","codec_name":"aac","tags":{"language":"eng","title":"English"}},
  {"index":3,"codec_type":"subtitle","codec_name":"subrip","tags":{"language":"tur","title":"Türkçe"},"disposition":{"default":1}}
]}
EOF
`)

	fakeFFmpeg := writeMockScript(t, tmpRoot, "ffmpeg", `#!/bin/sh
out=""
for arg in "$@"; do
  case "$arg" in
    *.m3u8) out="$arg" ;;
  esac
done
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
printf '\107FAKE_TS_SEGMENT' > "$dir/seg_2_00000.ts"
printf 'WEBVTT\n\n00:00:01.000 --> 00:00:03.000\nMerhaba\n' > "$dir/sub_0.vtt"
sleep 30
`)

	mgr := NewManager(Config{
		TempDir:        remuxDir,
		FFmpegPath:     fakeFFmpeg,
		FFprobePath:    fakeProbe,
		MaxSessions:    1,
		IdleTimeout:    time.Second,
		MaxLifetime:    time.Minute,
		StartupTimeout: 5 * time.Second,
		ReapInterval:   50 * time.Millisecond,
	})
	t.Cleanup(mgr.Shutdown)

	// Startup sweep removes stale hex session dir, preserves unrelated dir.
	if _, err := os.Stat(staleDir); !os.IsNotExist(err) {
		t.Fatalf("expected stale session dir to be swept on startup, err=%v", err)
	}
	if _, err := os.Stat(unrelatedDir); err != nil {
		t.Fatalf("expected unrelated dir to remain untouched, err=%v", err)
	}

	ctx := context.Background()
	sess1, err := mgr.StartOrGet(ctx, "cache-key-1", "prov-a", "https://cdn.example/dual.mkv", nil)
	if err != nil {
		t.Fatalf("StartOrGet failed: %v", err)
	}
	if !IsValidSessionID(sess1.ID) {
		t.Fatalf("invalid generated session ID: %q", sess1.ID)
	}
	if len(sess1.Subtitles()) != 1 {
		t.Fatalf("expected 1 extracted subtitle, got %d", len(sess1.Subtitles()))
	}

	// Same cache key reuses the exact same session.
	sess2, err := mgr.StartOrGet(ctx, "cache-key-1", "prov-a", "https://cdn.example/dual.mkv", nil)
	if err != nil {
		t.Fatalf("StartOrGet reuse failed: %v", err)
	}
	if sess2.ID != sess1.ID {
		t.Fatalf("expected reused session %q, got %q", sess1.ID, sess2.ID)
	}

	// Different cache key hits MaxSessions=1 capacity limit.
	if _, err := mgr.StartOrGet(ctx, "cache-key-2", "prov-a", "https://cdn.example/other.mkv", nil); err != ErrAtCapacity {
		t.Fatalf("expected ErrAtCapacity, got %v", err)
	}

	// ReadFile validates names and returns real paths.
	absPath, ct, prov, ok := mgr.ReadFile(sess1.ID, "seg_2_00000.ts")
	if !ok || ct != "video/mp2t" || prov != "prov-a" || !strings.HasSuffix(absPath, "seg_2_00000.ts") {
		t.Fatalf("ReadFile valid segment failed: path=%q ct=%q prov=%q ok=%v", absPath, ct, prov, ok)
	}
	if _, _, _, ok := mgr.ReadFile(sess1.ID, "../keep-me"); ok {
		t.Fatal("ReadFile allowed path traversal")
	}
	if _, _, _, ok := mgr.ReadFile("../etc", "master.m3u8"); ok {
		t.Fatal("ReadFile allowed bad session ID")
	}

	// Idle reaper kills ffmpeg and removes the temp session directory.
	sessDir := sess1.Dir
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if mgr.ActiveCount() == 0 {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	if mgr.ActiveCount() != 0 {
		t.Fatalf("expected idle session to be reaped, ActiveCount=%d", mgr.ActiveCount())
	}
	if _, err := os.Stat(sessDir); !os.IsNotExist(err) {
		t.Fatalf("expected session dir %s to be deleted after idle reap, err=%v", sessDir, err)
	}

	// Start another session and verify Shutdown removes it immediately.
	sess3, err := mgr.StartOrGet(ctx, "cache-key-3", "prov-b", "https://cdn.example/movie.mp4", nil)
	if err != nil {
		t.Fatalf("StartOrGet after reap failed: %v", err)
	}
	sess3Dir := sess3.Dir
	mgr.Shutdown()
	if _, err := os.Stat(sess3Dir); !os.IsNotExist(err) {
		t.Fatalf("expected session dir %s to be removed on Shutdown, err=%v", sess3Dir, err)
	}
	if _, err := mgr.StartOrGet(ctx, "after-close", "prov-b", "https://cdn.example/movie.mp4", nil); err != ErrManagerClosed {
		t.Fatalf("expected ErrManagerClosed after Shutdown, got %v", err)
	}
}

// TestRemuxStreamDownloadWithMockFFmpeg drives an HLS -> MKV download, which is
// the two-stage pipe (HLS -> fMP4 -> Matroska) and therefore two ffmpeg processes
// at once.
//
// Each stage logs to its own file. They used to share one, so the assertion read
// whichever process happened to write last and failed under load on stage 1's
// "-f mp4" — the arguments were right, the log was not. The master playlist is
// served locally for the same reason: subtitle discovery really fetches it, and an
// unresolvable host cost the full 5 s discovery budget on a machine with slow DNS.
func TestRemuxStreamDownloadWithMockFFmpeg(t *testing.T) {
	tmpRoot := t.TempDir()
	stage1Log := filepath.Join(tmpRoot, "stage1-args.txt")
	stage2Log := filepath.Join(tmpRoot, "stage2-args.txt")

	playlist := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("#EXTM3U\n"))
	}))
	defer playlist.Close()

	fakeProbe := writeMockScript(t, tmpRoot, "ffprobe", `#!/bin/sh
echo '{"streams":[{"index":0,"codec_type":"video","codec_name":"h264","width":1920,"height":1080},{"index":1,"codec_type":"audio","codec_name":"aac"}]}'
`)
	// Stage 1 sleeps before logging: that is the losing interleaving of the old
	// shared log, so a regression fails every run instead of one in a thousand.
	fakeFFmpeg := writeMockScript(t, tmpRoot, "ffmpeg", `#!/bin/sh
case "$*" in
*pipe:0*)
	printf '%s\n' "$@" > "`+stage2Log+`"
	printf 'MATROSKA('
	cat
	printf ')'
	;;
*)
	sleep 0.2
	printf '%s\n' "$@" > "`+stage1Log+`"
	printf 'FMP4'
	;;
esac
`)

	mgr := NewManager(Config{
		TempDir:     filepath.Join(tmpRoot, "work"),
		FFmpegPath:  fakeFFmpeg,
		FFprobePath: fakeProbe,
	})
	defer mgr.Shutdown()

	var out bytes.Buffer
	n, err := mgr.StreamDownload(context.Background(), &out, playlist.URL+"/master.m3u8", map[string]string{"Referer": "https://site.test"}, "mkv")
	if err != nil {
		t.Fatalf("StreamDownload failed: %v", err)
	}
	// Stage 2's output wrapping stage 1's: the download is the Matroska mux of the
	// fMP4 pipe, never the intermediate itself.
	const want = "MATROSKA(FMP4)"
	if out.String() != want {
		t.Errorf("body = %q, want %q", out.String(), want)
	}
	if n != int64(len(want)) {
		t.Errorf("written = %d, want %d", n, len(want))
	}

	stage1 := readLoggedArgs(t, stage1Log)
	assertContainsSeq(t, stage1, "-f", "hls")
	assertContainsSeq(t, stage1, "-f", "mp4")
	stage2 := readLoggedArgs(t, stage2Log)
	assertContainsSeq(t, stage2, "-i", "pipe:0")
	assertContainsSeq(t, stage2, "-f", "matroska")
	assertContainsSeq(t, stage2, "matroska", "pipe:1")
}

func readLoggedArgs(t *testing.T, path string) []string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read logged args: %v", err)
	}
	return strings.Split(strings.TrimSpace(string(raw)), "\n")
}

func writeMockScript(t *testing.T, dir, name, body string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
		t.Fatalf("write mock script %s: %v", name, err)
	}
	return p
}

func indexOf(slice []string, target string) int {
	for i, s := range slice {
		if s == target {
			return i
		}
	}
	return -1
}

func assertContainsSeq(t *testing.T, args []string, a, b string) {
	t.Helper()
	for i := 0; i < len(args)-1; i++ {
		if args[i] == a && args[i+1] == b {
			return
		}
	}
	t.Errorf("expected sequence %q %q in args: %v", a, b, args)
}

func assertNotContains(t *testing.T, args []string, target string) {
	t.Helper()
	for _, s := range args {
		if s == target {
			t.Errorf("did not expect %q in args: %v", target, args)
			return
		}
	}
}

func TestShutdownCancelsStartupProbe(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "probing")
	launched := filepath.Join(dir, "launched")
	mgr := NewManager(Config{TempDir: filepath.Join(dir, "work"), FFprobePath: writeMockScript(t, dir, "probe", "#!/bin/sh\ntouch "+marker+"\nexec sleep 3\n"), FFmpegPath: writeMockScript(t, dir, "ffmpeg", "#!/bin/sh\ntouch "+launched+"\n")})
	defer mgr.Shutdown()
	result := make(chan error, 1)
	go func() {
		_, err := mgr.StartOrGet(t.Context(), "k", "p", "https://example.test/a.mp4", nil)
		result <- err
	}()
	for deadline := time.Now().Add(time.Second); ; {
		if _, err := os.Stat(marker); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("probe never started")
		}
		time.Sleep(time.Millisecond)
	}
	start := time.Now()
	mgr.Shutdown()
	if err := <-result; err == nil || time.Since(start) > time.Second {
		t.Fatalf("startup not cancelled promptly: %v", err)
	}
	if _, err := os.Stat(launched); !os.IsNotExist(err) {
		t.Fatal("launched after shutdown")
	}
}

func TestReapKeepsCapacityUntilCleanup(t *testing.T) {
	m := NewManager(Config{TempDir: t.TempDir(), MaxSessions: 1})
	defer m.Shutdown()
	stopping := make(chan struct{})
	s := &Session{ID: "deadbeef", Dir: t.TempDir(), done: make(chan struct{}), cancel: func() { close(stopping) }}
	m.mu.Lock()
	m.sessions[s.ID] = s
	m.mu.Unlock()
	reaped := make(chan int, 1)
	go func() { reaped <- m.ReapIdle() }()
	<-stopping
	count := m.ActiveCount()
	_, visible := m.GetSession(s.ID)
	close(s.done)
	if <-reaped != 1 || count != 1 || visible || m.ActiveCount() != 0 {
		t.Fatalf("stopping session count=%d visible=%v", count, visible)
	}
	if _, err := os.Stat(s.Dir); !os.IsNotExist(err) {
		t.Fatal("session directory still exists")
	}
}

type disconnectedWriter struct{}

func (disconnectedWriter) Write([]byte) (int, error) { return 0, os.ErrClosed }
func TestDownloadCancelsPipeOnDisconnect(t *testing.T) {
	dir := t.TempDir()
	cfg := Config{FFprobePath: writeMockScript(t, dir, "probe", `#!/bin/sh
echo '{"streams":[{"index":0,"codec_type":"video","codec_name":"h264"}]}'
`), FFmpegPath: writeMockScript(t, dir, "ffmpeg", "#!/bin/sh\nprintf bytes\nexec sleep 3\n")}
	start := time.Now()
	_, err := streamDownloadWithConfig(t.Context(), cfg.withDefaults(), disconnectedWriter{}, "https://example.test/a.mp4", nil, "mp4")
	if err != os.ErrClosed || time.Since(start) > time.Second {
		t.Fatalf("copy error did not stop ffmpeg promptly: %v", err)
	}
}

func TestRestartFailedSession(t *testing.T) {
	dir := t.TempDir()
	m := NewManager(Config{TempDir: filepath.Join(dir, "out"), MaxSessions: 1, FFprobePath: writeMockScript(t, dir, "probe", `#!/bin/sh
echo '{"streams":[{"codec_type":"video"}]}'
`), FFmpegPath: writeMockScript(t, dir, "mux", `#!/bin/sh
for last do :; done
echo '#EXTM3U' > "$last"
echo segment > "$(dirname "$last")/seg_00000.ts"
exit 1
`)})
	defer m.Shutdown()
	start := func() *Session {
		s, err := m.StartOrGet(context.Background(), "same", "stub", "https://cdn.example/movie.mp4", nil)
		if err != nil {
			t.Fatal(err)
		}
		<-s.done
		return s
	}
	old := start()
	if start() == old {
		t.Fatal("failed session reused")
	}
	if _, err := os.Stat(old.Dir); !os.IsNotExist(err) {
		t.Fatal("failed session dir retained")
	}
}

func TestSessionDiskCap(t *testing.T) {
	t.Setenv("REMUX_MAX_SESSION_DISK_BYTES", "8")
	m := NewManager(Config{TempDir: t.TempDir()})
	defer m.Shutdown()
	s := &Session{ID: "deadbeef", Dir: t.TempDir()}
	s.CreatedAt = time.Now()
	s.Touch()
	m.mu.Lock()
	m.sessions[s.ID] = s
	m.mu.Unlock()
	for i, name := range []string{"seg.ts", "out.tmp"} {
		if err := os.WriteFile(filepath.Join(s.Dir, name), []byte("12345678"), 0600); err != nil {
			t.Fatal(err)
		}
		if m.ReapIdle() != i {
			t.Fatalf("incorrect disk cap on %s", name)
		}
	}
	if _, err := os.Stat(s.Dir); !os.IsNotExist(err) {
		t.Fatal("oversized session retained")
	}
}

func TestDirectPlayableRequiresNativeFile(t *testing.T) {
	p, err := ParseProbeJSON([]byte(`{"format":{"format_name":"mov,mp4,m4a","size":"1050000","duration":"2"},"streams":[{"codec_type":"video","codec_name":"h264"}]}`))
	if err != nil || p.BitRate != 4200000 || !p.DirectPlayable("https://cdn.example/film.mp4") {
		t.Fatalf("%+v %v", p, err)
	}
	for _, video := range []string{"h264", "vp9", "av1", "hevc", "h265", ""} {
		for _, audio := range []string{"aac", "mp3", "opus", "ac3", "eac3", "dts", "truehd", ""} {
			p.VideoCodec = video
			p.AudioTracks = []AudioTrack{{Codec: audio}}
			want := (video == "h264" || video == "vp9" || video == "av1") && (audio == "aac" || audio == "mp3" || audio == "opus")
			if p.DirectPlayable("https://cdn.example/file") != want {
				t.Errorf("%s/%s", video, audio)
			}
		}
	}
	p.VideoCodec = "h264"
	p.AudioTracks = []AudioTrack{{Codec: "aac"}}
	for _, ext := range []string{".mkv", ".avi", ".mov"} {
		if p.DirectPlayable("https://cdn.example/file" + ext + "?x=.mp4") {
			t.Error(ext)
		}
	}
	p.FormatName = "matroska,webm"
	if p.DirectPlayable("film.mp4") {
		t.Fatal("matroska allowed")
	}
	p.FormatName = "mp4"
	p.SubtitleTracks = []SubtitleTrack{{Codec: "dvd_subtitle"}}
	if p.DirectPlayable("film.mp4") {
		t.Fatal("subtitles allowed")
	}
	p.SubtitleTracks = nil
	p.AudioTracks = append(p.AudioTracks, AudioTrack{Codec: "aac"})
	if p.DirectPlayable("film.mp4") {
		t.Fatal("dual audio allowed")
	}
}

// TestStagedMKVFailureModesAndOrphanCleanup verifies the two-stage HLS->fMP4->MKV
// pipe detects mid-pipe Stage 1 crashes, kills Stage 1's process group when
// Stage 2 fails early, and unwinds promptly on client disconnect.
func TestStagedMKVFailureModesAndOrphanCleanup(t *testing.T) {
	hlsProbe := ProbeResult{
		IsHLS:       true,
		HasVideo:    true,
		AudioTracks: []AudioTrack{{AudioIndex: 0, Codec: "aac"}},
	}

	t.Run("stage 1 crash reports error even when stage 2 exits 0 on EOF", func(t *testing.T) {
		dir := t.TempDir()
		ffmpeg := writeMockScript(t, dir, "ffmpeg", `#!/bin/sh
case "$*" in
  *"-f mp4"*)
    printf "partial-fmp4"
    echo "stage1 upstream reset" >&2
    exit 1
    ;;
  *"-f matroska"*)
    cat
    echo "stage2 eof note" >&2
    exit 0
    ;;
esac
`)
		var out bytes.Buffer
		cfg := Config{FFmpegPath: ffmpeg}.withDefaults()
		_, err := downloadOptions{}.stagedMKV(context.Background(), cfg, &out, "https://cdn.example/master.m3u8", nil, hlsProbe)
		if err == nil {
			t.Fatal("expected error when stage 1 crashed, got nil (silent truncated MKV)")
		}
		if !strings.Contains(err.Error(), "stage1 upstream reset") {
			t.Errorf("error = %q, want stage 1 stderr included", err)
		}
	})

	t.Run("stage 2 early crash cancels blocked stage 1 promptly", func(t *testing.T) {
		dir := t.TempDir()
		ffmpeg := writeMockScript(t, dir, "ffmpeg", `#!/bin/sh
case "$*" in
  *"-f mp4"*)
    printf "header"
    exec sleep 10
    ;;
  *"-f matroska"*)
    echo "stage2 mux failed" >&2
    exit 1
    ;;
esac
`)
		var out bytes.Buffer
		cfg := Config{FFmpegPath: ffmpeg}.withDefaults()
		start := time.Now()
		_, err := downloadOptions{}.stagedMKV(context.Background(), cfg, &out, "https://cdn.example/master.m3u8", nil, hlsProbe)
		if err == nil || !strings.Contains(err.Error(), "stage2 mux failed") {
			t.Fatalf("err = %v, want stage2 stderr", err)
		}
		if time.Since(start) > 2*time.Second {
			t.Errorf("took %v; blocked stage 1 was not killed when stage 2 exited", time.Since(start))
		}
	})

	t.Run("client disconnect unwinds both staged ffmpeg processes promptly", func(t *testing.T) {
		dir := t.TempDir()
		ffmpeg := writeMockScript(t, dir, "ffmpeg", `#!/bin/sh
case "$*" in
  *"-f mp4"*)
    printf "chunk"
    exec sleep 10
    ;;
  *"-f matroska"*)
    printf "mkv-chunk"
    exec sleep 10
    ;;
esac
`)
		cfg := Config{FFmpegPath: ffmpeg}.withDefaults()
		start := time.Now()
		_, err := downloadOptions{}.stagedMKV(context.Background(), cfg, disconnectedWriter{}, "https://cdn.example/master.m3u8", nil, hlsProbe)
		if !errors.Is(err, os.ErrClosed) || time.Since(start) > 2*time.Second {
			t.Fatalf("disconnect: err=%v elapsed=%v", err, time.Since(start))
		}
	})
}

// TestStartOrGetFailuresConcurrentFanInAndReadFileGuards covers startup timeout,
// early process exit cleanup, concurrent waiter deduplication on cacheKey,
// ProbeWithBinary HLS retry, and ReadFile symlink/single-variant paths.
func TestStartOrGetFailuresConcurrentFanInAndReadFileGuards(t *testing.T) {
	t.Run("early exit cleans temp dir and releases capacity slot", func(t *testing.T) {
		dir := t.TempDir()
		probe := writeMockScript(t, dir, "probe", "#!/bin/sh\necho '{\"streams\":[{\"codec_type\":\"video\"}]}'\n")
		ffmpeg := writeMockScript(t, dir, "ffmpeg", "#!/bin/sh\necho 'bad input' >&2\nexit 1\n")
		outDir := filepath.Join(dir, "sessions")
		m := NewManager(Config{TempDir: outDir, MaxSessions: 1, StartupTimeout: 2 * time.Second, FFprobePath: probe, FFmpegPath: ffmpeg})
		defer m.Shutdown()

		_, err := m.StartOrGet(context.Background(), "k-exit", "stub", "https://cdn.example/a.mp4", nil)
		if !errors.Is(err, ErrProcessExited) {
			t.Fatalf("err = %v, want ErrProcessExited", err)
		}
		if m.ActiveCount() != 0 {
			t.Errorf("ActiveCount = %d, want 0 after failed start", m.ActiveCount())
		}
		entries, _ := os.ReadDir(outDir)
		if len(entries) != 0 {
			t.Errorf("leaked session dirs after failed start: %v", entries)
		}
	})

	t.Run("startup timeout cleans temp dir and releases capacity slot", func(t *testing.T) {
		dir := t.TempDir()
		probe := writeMockScript(t, dir, "probe", "#!/bin/sh\necho '{\"streams\":[{\"codec_type\":\"video\"}]}'\n")
		ffmpeg := writeMockScript(t, dir, "ffmpeg", "#!/bin/sh\nexec sleep 5\n")
		outDir := filepath.Join(dir, "sessions")
		m := NewManager(Config{TempDir: outDir, MaxSessions: 1, StartupTimeout: 120 * time.Millisecond, FFprobePath: probe, FFmpegPath: ffmpeg})
		defer m.Shutdown()

		_, err := m.StartOrGet(context.Background(), "k-timeout", "stub", "https://cdn.example/a.mp4", nil)
		if !errors.Is(err, ErrStartupTimeout) {
			t.Fatalf("err = %v, want ErrStartupTimeout", err)
		}
		if m.ActiveCount() != 0 {
			t.Errorf("ActiveCount = %d, want 0 after timeout", m.ActiveCount())
		}
	})

	t.Run("concurrent StartOrGet deduplicates on cacheKey and fans in result", func(t *testing.T) {
		dir := t.TempDir()
		countFile := filepath.Join(dir, "launches")
		probe := writeMockScript(t, dir, "probe", "#!/bin/sh\necho '{\"streams\":[{\"codec_type\":\"video\"}]}'\n")
		ffmpeg := writeMockScript(t, dir, "ffmpeg", fmt.Sprintf(`#!/bin/sh
echo x >> %q
sleep 0.12
for last do :; done
echo '#EXTM3U' > "$last"
echo seg > "$(dirname "$last")/seg_00000.ts"
`, countFile))
		m := NewManager(Config{TempDir: filepath.Join(dir, "out"), MaxSessions: 2, StartupTimeout: 2 * time.Second, FFprobePath: probe, FFmpegPath: ffmpeg})
		defer m.Shutdown()

		const waiters = 4
		sessions := make([]*Session, waiters)
		errs := make([]error, waiters)
		var wg sync.WaitGroup
		for i := range waiters {
			wg.Add(1)
			go func() {
				defer wg.Done()
				sessions[i], errs[i] = m.StartOrGet(context.Background(), "shared-key", "stub", "https://cdn.example/m.mp4", nil)
			}()
		}
		wg.Wait()
		for i := range waiters {
			if errs[i] != nil {
				t.Fatalf("waiter %d: %v", i, errs[i])
			}
			if sessions[i].ID != sessions[0].ID {
				t.Errorf("waiter %d got session %s, want shared %s", i, sessions[i].ID, sessions[0].ID)
			}
		}
		raw, _ := os.ReadFile(countFile)
		if lines := len(strings.Fields(string(raw))); lines != 1 {
			t.Errorf("ffmpeg launched %d times for 4 concurrent waiters, want 1", lines)
		}
	})

	t.Run("ProbeWithBinary retries with HLS demuxer when default probe fails", func(t *testing.T) {
		dir := t.TempDir()
		probe := writeMockScript(t, dir, "probe", `#!/bin/sh
case "$*" in
  *"-allowed_extensions ALL"*)
    echo '{"format":{"format_name":"hls"},"streams":[{"index":0,"codec_type":"video","codec_name":"h264","width":1920,"height":1080}]}'
    exit 0
    ;;
  *)
    exit 1
    ;;
esac
`)
		res, err := ProbeWithBinary(context.Background(), probe, "https://cdn.example/playlist.txt", nil)
		if err != nil || !res.HasVideo || !res.IsHLS || res.VideoHeight != 1080 {
			t.Fatalf("ProbeWithBinary HLS retry = %+v, %v", res, err)
		}
	})

	t.Run("ReadFile rejects symlinks and resolves singleVariant media.m3u8", func(t *testing.T) {
		m := NewManager(Config{TempDir: t.TempDir()})
		defer m.Shutdown()
		sessDir := t.TempDir()
		secret := filepath.Join(t.TempDir(), "secret.txt")
		_ = os.WriteFile(secret, []byte("top-secret"), 0o600)
		_ = os.WriteFile(filepath.Join(sessDir, "master.m3u8"), []byte("#EXTM3U\n#EXTINF:4,\nseg_00000.ts\n"), 0o600)
		if err := os.Symlink(secret, filepath.Join(sessDir, "seg_00000.ts")); err != nil {
			t.Skipf("symlink unavailable: %v", err)
		}
		done := make(chan struct{})
		close(done)
		sess := &Session{ID: "0123456789abcdef", ProviderKey: "stub", Dir: sessDir, singleVariant: true, done: done, cancel: func() {}}
		m.mu.Lock()
		m.sessions[sess.ID] = sess
		m.mu.Unlock()

		// Symlink must be refused.
		if _, _, _, ok := m.ReadFile(sess.ID, "seg_00000.ts"); ok {
			t.Fatal("ReadFile served a symlink pointing outside the session dir")
		}
		// singleVariant maps media.m3u8 -> master.m3u8.
		absPath, ct, prov, ok := m.ReadFile(sess.ID, "media.m3u8")
		if !ok || filepath.Base(absPath) != "master.m3u8" || prov != "stub" || !strings.Contains(ct, "mpegurl") {
			t.Fatalf("ReadFile(media.m3u8) = %q, %q, %q, %v", absPath, ct, prov, ok)
		}
	})
}

// TestDiscoverHLSSubtitlesSSRFAndSampleProbing enforces SSRF validator checks
// across master/redirect/sub-playlist/segment hops and unit-tests sample.go.
func TestDiscoverHLSSubtitlesSSRFAndSampleProbing(t *testing.T) {
	t.Run("DiscoverHLSSubtitles enforces validator on redirects, sub-playlists, and skips multi-segment subs", func(t *testing.T) {
		var srv *httptest.Server
		srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/master.m3u8":
				_, _ = w.Write([]byte(
					"#EXTM3U\n" +
						"#EXT-X-MEDIA:TYPE=SUBTITLES,GROUP-ID=\"s\",NAME=\"Blocked\",LANGUAGE=\"en\",URI=\"/blocked-sub.m3u8\"\n" +
						"#EXT-X-MEDIA:TYPE=SUBTITLES,GROUP-ID=\"s\",NAME=\"MultiSeg\",LANGUAGE=\"de\",URI=\"/multi-sub.m3u8\"\n" +
						"#EXT-X-MEDIA:TYPE=SUBTITLES,GROUP-ID=\"s\",NAME=\"BadSeg\",LANGUAGE=\"fr\",URI=\"/badseg-sub.m3u8\"\n" +
						"#EXT-X-MEDIA:TYPE=SUBTITLES,GROUP-ID=\"s\",NAME=\"Good\",LANGUAGE=\"tr\",DEFAULT=YES,URI=\"/good-sub.m3u8\"\n",
				))
			case "/redirect.m3u8":
				http.Redirect(w, r, srv.URL+"/blocked-target.m3u8", http.StatusFound)
			case "/multi-sub.m3u8":
				_, _ = w.Write([]byte("#EXTM3U\n#EXTINF:5,\na.vtt\n#EXTINF:5,\nb.vtt\n"))
			case "/badseg-sub.m3u8":
				_, _ = w.Write([]byte("#EXTM3U\n#EXTINF:5,\n/blocked-seg.vtt\n"))
			case "/good-sub.m3u8":
				_, _ = w.Write([]byte("#EXTM3U\n#EXTINF:5,\n/good.vtt\n"))
			default:
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()

		validator := func(raw string) error {
			if strings.Contains(raw, "blocked") {
				return errors.New("SSRF blocked")
			}
			return nil
		}

		if subs := DiscoverHLSSubtitles(context.Background(), srv.URL+"/redirect.m3u8", nil, validator); len(subs) != 0 {
			t.Errorf("redirect to blocked target returned %+v, want nil", subs)
		}
		subs := DiscoverHLSSubtitles(context.Background(), srv.URL+"/master.m3u8", nil, validator)
		if len(subs) != 1 || subs[0].URL != srv.URL+"/good.vtt" || subs[0].Language != "tr" || !subs[0].Default {
			t.Fatalf("discovered subs = %+v, want only /good.vtt (tr, default)", subs)
		}
	})

	t.Run("ProbeSampleWithBinary enforces pipe whitelist, rejects non-video/HLS, and computes bitrate from size", func(t *testing.T) {
		dir := t.TempDir()
		argsLog := filepath.Join(dir, "args.txt")
		goodProbe := writeMockScript(t, dir, "probe-ok", fmt.Sprintf(`#!/bin/sh
printf '%%s' "$*" > %q
cat >/dev/null
echo '{"format":{"format_name":"mov,mp4","duration":"10"},"streams":[{"index":0,"codec_type":"video","codec_name":"h264","width":1280,"height":720}]}'
`, argsLog))
		res, err := ProbeSampleWithBinary(context.Background(), goodProbe, []byte("ftyp-sample"), 500000)
		if err != nil || !res.HasVideo || res.BitRate != 400000 {
			t.Fatalf("ProbeSampleWithBinary ok = %+v, %v", res, err)
		}
		args, _ := os.ReadFile(argsLog)
		if !strings.Contains(string(args), "-protocol_whitelist pipe") {
			t.Errorf("missing -protocol_whitelist pipe in args: %s", args)
		}

		hlsProbe := writeMockScript(t, dir, "probe-hls", "#!/bin/sh\ncat >/dev/null\necho '{\"format\":{\"format_name\":\"hls\"},\"streams\":[{\"codec_type\":\"video\"}]}'\n")
		if _, err := ProbeSampleWithBinary(context.Background(), hlsProbe, []byte("x"), 0); err == nil {
			t.Error("ProbeSampleWithBinary accepted HLS sample")
		}
	})

	t.Run("ProbePlaylist parses tracks and max bandwidth and rejects non-M3U", func(t *testing.T) {
		if _, err := ProbePlaylist([]byte("<html>not a playlist</html>")); err == nil {
			t.Fatal("ProbePlaylist accepted non-EXTM3U")
		}
		p, err := ProbePlaylist([]byte(
			"#EXTM3U\n" +
				"#EXT-X-MEDIA:TYPE=AUDIO,LANGUAGE=\"tr\",NAME=\"Türkçe\"\n" +
				"#EXT-X-MEDIA:TYPE=SUBTITLES,LANGUAGE=\"en\",NAME=\"English\"\n" +
				"#EXT-X-STREAM-INF:BANDWIDTH=1500000\nlow.m3u8\n" +
				"#EXT-X-STREAM-INF:BANDWIDTH=6200000\nhigh.m3u8\n",
		))
		if err != nil || !p.IsHLS || p.BitRate != 6200000 || len(p.AudioTracks) != 1 || len(p.SubtitleTracks) != 1 {
			t.Fatalf("ProbePlaylist = %+v, %v", p, err)
		}
	})
}

// A slow start is not an idle session: the reaper used to kill ffmpeg while the first
// request was still waiting for its output.
func TestReaperLeavesAStartingSessionAlone(t *testing.T) {
	dir := t.TempDir()
	mgr := NewManager(Config{
		TempDir:     filepath.Join(dir, "work"),
		FFprobePath: writeMockScript(t, dir, "ffprobe", "#!/bin/sh\necho '{}'\n"),
		FFmpegPath: writeMockScript(t, dir, "ffmpeg", `#!/bin/sh
for arg in "$@"; do case "$arg" in *.m3u8) out="$arg" ;; esac; done
sleep 0.4
dir="$(dirname "$out")"
printf '#EXTM3U\n#EXTINF:4.0,\nseg_0_00000.ts\n' > "$dir/stream_0.m3u8"
printf '#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=1\nstream_0.m3u8\n' > "$dir/master.m3u8"
printf 'x' > "$dir/seg_0_00000.ts"
sleep 30
`),
		IdleTimeout:    50 * time.Millisecond,
		ReapInterval:   10 * time.Millisecond,
		StartupTimeout: 10 * time.Second,
	})
	t.Cleanup(mgr.Shutdown)
	if _, err := mgr.StartOrGet(t.Context(), "slow", "prov-a", "https://cdn.example/slow.mkv", nil); err != nil {
		t.Fatalf("a slow start was cut off: %v", err)
	}
}
