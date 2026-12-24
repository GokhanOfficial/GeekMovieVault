package manifests

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"geekmovievault/internal/config"
)

func TestParseSupportsObjectResourcesAndSubtitlesOnly(t *testing.T) {
	// Object-resource stream manifest: resources[] contains objects, catalogs[] is empty.
	streamAddonBody := `{
		"id": "com.example.stream.addon",
		"name": "StreamAddon",
		"resources": [
			{"name": "stream", "types": ["movie", "series", "anime"], "idPrefixes": ["tt", "kitsu"]}
		],
		"types": ["movie", "series", "anime"],
		"catalogs": []
	}`
	got, err := Parse([]byte(streamAddonBody), "https://stream.example.test/manifest.json")
	if err != nil {
		t.Fatalf("Parse object-resource stream manifest: %v", err)
	}
	if !got.HasHTTPStreams {
		t.Errorf("HasHTTPStreams = false, want true")
	}
	if got.HasSubtitles || got.HasCatalogs || got.HasScrapers {
		t.Errorf("unexpected flags: %+v", got)
	}
	if got.Label != "StreamAddon" {
		t.Errorf("Label = %q, want StreamAddon", got.Label)
	}

	// SubPool-style manifest: subtitles resource only, catalogs[] empty.
	subpoolBody := `{
		"id": "org.subpool.addon",
		"name": "SubPool",
		"resources": ["subtitles"],
		"types": ["movie", "series"],
		"catalogs": []
	}`
	sub, err := Parse([]byte(subpoolBody), "https://subpool.example.test/languages=tr,en&auth=SECRET123/manifest.json")
	if err != nil {
		t.Fatalf("Parse subpool-style manifest: %v", err)
	}
	if !sub.HasSubtitles {
		t.Errorf("HasSubtitles = false, want true")
	}
	if sub.HasHTTPStreams || sub.HasCatalogs || sub.HasScrapers {
		t.Errorf("unexpected flags: %+v", sub)
	}
	if sub.Label != "SubPool" {
		t.Errorf("Label = %q, want SubPool", sub.Label)
	}
}

func TestRedactURLStripsPathAuthTokensAndCarriesQueryDetectsThem(t *testing.T) {
	secret := "SUPER_SECRET_SUBPOOL_AUTH_TOKEN_XYZ"
	raw := "https://subpool.example.test/languages=tr,en&ui=en&auth=" + secret + "/manifest.json?extra=1"

	redacted := RedactURL(raw)
	if strings.Contains(redacted, secret) {
		t.Fatalf("RedactURL leaked secret: %q", redacted)
	}
	if strings.Contains(redacted, "extra=1") {
		t.Fatalf("RedactURL leaked query: %q", redacted)
	}
	if !strings.Contains(redacted, "/redacted/manifest.json") {
		t.Fatalf("RedactURL = %q, want /redacted/manifest.json", redacted)
	}
	if !carriesQuery(raw) {
		t.Errorf("carriesQuery(%q) = false, want true for auth-bearing path segment", raw)
	}

	clean := "https://cdn.example/owner/repo/main/manifest.json"
	if got := RedactURL(clean); got != clean {
		t.Errorf("RedactURL modified clean URL: got %q, want %q", got, clean)
	}
	if carriesQuery(clean) {
		t.Errorf("carriesQuery(clean) = true, want false")
	}
}

func TestSRTToWebVTTHandlesUTF8BOMAndTurkishCP1254(t *testing.T) {
	// UTF-8 BOM + CRLF + SubRip commas.
	utf8SRT := append([]byte{0xEF, 0xBB, 0xBF}, []byte("1\r\n00:00:01,500 --> 00:00:04,250\r\nMerhaba dünya!\r\n\r\n")...)
	vtt := string(SRTToWebVTT(utf8SRT))
	if !strings.HasPrefix(vtt, "WEBVTT\n\n") {
		t.Fatalf("missing WEBVTT header: %q", vtt)
	}
	if !strings.Contains(vtt, "00:00:01.500 --> 00:00:04.250") {
		t.Fatalf("timestamps not converted: %q", vtt)
	}
	if !strings.Contains(vtt, "Merhaba dünya!") {
		t.Fatalf("UTF-8 text mangled: %q", vtt)
	}

	// Windows-1254 encoded Turkish bytes: ğ=0xF0, ş=0xFE, ı=0xFD, İ=0xDD, ö=0xF6, ü=0xFC, ç=0xE7.
	cp1254SRT := []byte("1\n00:01:02,000 --> 00:01:05,000\nYa")
	cp1254SRT = append(cp1254SRT, 0xF0, 'm', 'u', 'r', ' ', 0xFE, 'e', 'h', 'r', 'i', ' ', 0xDD, 's', 't', 'a', 'n', 'b', 'u', 'l', '\n')
	vttTR := string(SRTToWebVTT(cp1254SRT))
	if !strings.Contains(vttTR, "Yağmur şehri İstanbul") {
		t.Errorf("CP1254 Turkish decoding failed: got %q", vttTR)
	}

	// Already WebVTT should pass through without double header.
	existingVTT := []byte("WEBVTT\n\n00:00:01.000 --> 00:00:02.000\nHello\n")
	if got := string(SRTToWebVTT(existingVTT)); strings.Count(got, "WEBVTT") != 1 {
		t.Errorf("existing WebVTT got double header: %q", got)
	}

	// ASS override tags ({\c&H...}, {\k42}, {\an8}) and <font> tags must be stripped cleanly.
	styledSRT := []byte("1\n00:00:05,000 --> 00:00:08,500\n{\\c&H55BEEF&\\fnComic Sans MS\\fs16}Önümde daha yıllarım var.\\N{\\k42}Ko{\\k47}no <font face=\"Serif\"><i>dünya</i></font>\n")
	cleaned := string(SRTToWebVTT(styledSRT))
	if strings.Contains(cleaned, `{\`) || strings.Contains(cleaned, "<font") || strings.Contains(cleaned, "<i>") {
		t.Errorf("ASS/HTML tags were not stripped: %q", cleaned)
	}
	if !strings.Contains(cleaned, "Önümde daha yıllarım var.\nKono dünya") {
		t.Errorf("expected cleaned multi-line text, got: %q", cleaned)
	}

	// Raw ASS/SSA document must convert to clean WebVTT.
	rawASS := []byte("[Script Info]\nTitle: Test\n\n[Events]\nDialogue: 0,0:01:02.34,0:01:05.67,Default,,0,0,0,,{\\an8\\c&HFFFFFF&}Merhaba\\NDünya\n")
	assVTT := string(SRTToWebVTT(rawASS))
	if !strings.HasPrefix(assVTT, "WEBVTT\n\n") || !strings.Contains(assVTT, "00:01:02.340 --> 00:01:05.670\nMerhaba\nDünya") {
		t.Errorf("ASS to WebVTT conversion failed: %q", assVTT)
	}
}

func TestSubtitleClientSortsTurkishFirstAndSkipsDeadAddons(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/subpool/subtitles/movie/tt0133093.json":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"subtitles": []map[string]string{
					{"id": "en1", "lang": "eng", "url": "http://" + r.Host + "/subs/en.srt"},
					{"id": "tr1", "lang": "tur", "url": "http://" + r.Host + "/subs/tr.srt"},
					{"id": "tr_dup", "lang": "tr", "url": "http://" + r.Host + "/subs/tr.srt"},
				},
			})
		case "/dead/subtitles/movie/tt0133093.json":
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte("<html>404 Not Found</html>"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	cfg := &config.Config{ManifestHosts: "127.0.0.1"}
	client := NewSubtitleClient(cfg)
	entries := []Entry{
		{ID: "1", URL: srv.URL + "/subpool/manifest.json", Label: "SubPool", Enabled: true, HasSubtitles: true},
		{ID: "2", URL: srv.URL + "/dead/manifest.json", Label: "DeadAddon", Enabled: true, HasSubtitles: true},
		{ID: "3", URL: srv.URL + "/disabled/manifest.json", Label: "Disabled", Enabled: false, HasSubtitles: true},
	}

	tracks := client.FetchProgress(context.Background(), entries, SubtitleQuery{
		MediaType: "movie",
		IMDbID:    "tt0133093",
	}, 0, nil)
	if len(tracks) != 2 {
		t.Fatalf("got %d tracks, want 2 (deduplicated): %+v", len(tracks), tracks)
	}
	if tracks[0].SrcLang != "tr" || !strings.Contains(tracks[0].Label, "Türkçe") {
		t.Errorf("first track = %+v, want Turkish first", tracks[0])
	}
	if tracks[1].SrcLang != "en" || !strings.Contains(tracks[1].Label, "İngilizce") {
		t.Errorf("second track = %+v, want English second", tracks[1])
	}
}

func TestSubtitleClientFiltersQuotaLimitedTracksAndKeepsFreeOnes(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"subtitles": []map[string]string{
				{
					"id":    "[OpenSubtitles] Uses 1 download | Movie.2023.srt",
					"lang":  "tur",
					"label": "[OpenSubtitles] Uses 1 download | Movie.2023.srt",
					"url":   "http://" + r.Host + "/subs/quota1.srt",
				},
				{
					"id":   "[OpenSubtitles] Uses 1 download · HI | Movie.2023.srt",
					"lang": "eng",
					"url":  "http://" + r.Host + "/subs/quota2.srt",
				},
				{
					"id":    "[AltyazıDB] ✓ Free | Movie.2023.WEB-DL.tr",
					"lang":  "tur",
					"label": "[AltyazıDB] ✓ Free | Movie.2023.WEB-DL.tr",
					"url":   "http://" + r.Host + "/subs/free_tr.srt",
				},
				{
					"id":    "[TheSubtitleDB] ✓ Free | Movie.2023.en",
					"lang":  "eng",
					"label": "[TheSubtitleDB] ✓ Free | Movie.2023.en",
					"url":   "http://" + r.Host + "/subs/free_en.srt",
				},
			},
		})
	}))
	defer srv.Close()

	cfg := &config.Config{ManifestHosts: "127.0.0.1"}
	client := NewSubtitleClient(cfg)
	tracks := client.FetchProgress(context.Background(), []Entry{
		{ID: "1", URL: srv.URL + "/manifest.json", Label: "SubPool", Enabled: true, HasSubtitles: true},
	}, SubtitleQuery{MediaType: "movie", IMDbID: "tt9362722"}, 0, nil)

	if len(tracks) != 2 {
		t.Fatalf("got %d tracks, want 2 free tracks only: %+v", len(tracks), tracks)
	}
	for _, tr := range tracks {
		if strings.Contains(strings.ToLower(tr.URL), "quota") {
			t.Errorf("quota-limited subtitle leaked: %+v", tr)
		}
	}
	if tracks[0].SrcLang != "tr" || !strings.Contains(tracks[0].Label, "AltyazıDB") {
		t.Errorf("first track = %+v, want Turkish AltyazıDB track", tracks[0])
	}
}

func TestParseIgnoresCustomPrefixStreamResource(t *testing.T) {
	// Catalog-only addons may attach a custom-prefix stream resource solely
	// for an in-list promo card ("promo-"). That must NOT mark
	// HasHTTPStreams=true or the sidecar will poll it with IMDb IDs.
	body := `{
		"id": "com.example.catalogs.addon",
		"name": "Catalog Addon",
		"resources": [
			"catalog",
			{"name": "meta", "types": ["movie", "series"], "idPrefixes": ["promo-"]},
			{"name": "stream", "types": ["movie", "series"], "idPrefixes": ["promo-"]}
		],
		"types": ["movie", "series"],
		"catalogs": [
			{"type": "movie", "id": "cat-popular", "name": "Popular"}
		]
	}`
	got, err := Parse([]byte(body), "https://catalog.example.test/manifest.json")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if !got.HasCatalogs {
		t.Errorf("HasCatalogs = false, want true")
	}
	if got.HasHTTPStreams {
		t.Errorf("HasHTTPStreams = true for custom-prefix-only stream resource, want false")
	}
}
