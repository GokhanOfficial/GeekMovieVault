package handler

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"

	"geekmovievault/internal/manifests"
	"geekmovievault/internal/provider"
	"geekmovievault/internal/remux"
)

func TestDownloadSelectedSubtitle(t *testing.T) {
	const media = "tmdb:serie:123"
	const source = "stub:1080p:abcdef0123456789"
	const episode = "&season=1&episode=2"
	var audioVideo atomic.Value
	var subtitleFetches atomic.Int32
	var upstream *httptest.Server
	upstream = hlsServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/episode":
			_, _ = w.Write([]byte("#EXTM3U\n#EXT-X-TARGETDURATION:3\n#EXTINF:3,\npart?index=1\n#EXT-X-ENDLIST\n"))
		case "/part":
			if r.URL.Query().Get("index") != "1" {
				t.Error("missing segment query")
			}
			w.Header().Set("Content-Type", "video/mp2t")
			if payload, ok := audioVideo.Load().([]byte); ok {
				_, _ = w.Write(payload)
			}
		case "/subtitle.srt":
			subtitleFetches.Add(1)
			_, _ = w.Write([]byte("1\n00:00:00,500 --> 00:00:01,350\nMerhaba\n"))
		case "/missing.srt":
			http.NotFound(w, r)
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"subtitles": []map[string]string{
				{"id": "a", "lang": "tur", "url": upstream.URL + "/subtitle.srt"},
				{"id": "b", "lang": "eng", "url": upstream.URL + "/missing.srt"},
			}})
		}
	})
	h, fake := playbackHandler(t, nil)
	fake.candidate = provider.Candidate{Provider: "stub", URL: upstream.URL + "/episode", Format: provider.FormatHLS}
	h.Config.ManifestHosts = "127.0.0.1"
	h.Manifests = manifests.NewStore(h.DB)
	entry, err := h.Manifests.Upsert(t.Context(), manifests.Entry{URL: upstream.URL + "/manifest.json", Label: "addon-1", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := h.Manifests.RecordParse(t.Context(), entry.ID, manifests.Manifest{HasSubtitles: true}); err != nil {
		t.Fatal(err)
	}
	h.SubtitleClient = manifests.NewSubtitleClient(h.Config, manifests.WithHTTPClient(upstream.Client()))
	h.Catalog = &fakeIMDbCatalog{fakeCatalog: newFakeCatalog(), imdbID: "tt1234567"}
	owner := newUser(t, h.DB, "viewer-a", false)
	other := newUser(t, h.DB, "viewer-b", false)
	rec := doGet(h.Subtitles, "/subtitles?type=serie"+episode, withUser(&owner), withPathValue("mediaID", media))
	statusIs(t, rec, http.StatusOK)
	var listing SubtitlesOut
	decode(t, rec, &listing)
	if len(listing.Subtitles) != 2 {
		t.Fatalf("missing tracks: %+v", listing)
	}
	var selected, missing SubtitleTrackOut
	for _, track := range listing.Subtitles {
		if track.SrcLang == "tr" {
			selected = track
		} else {
			missing = track
		}
	}
	param := "&subtitle=" + selected.ID
	address := downloadURL(source, media, "serie", episode+param)
	t.Run("reject unavailable or unrelated tracks", func(t *testing.T) {
		for _, r := range []*httptest.ResponseRecorder{
			doGet(h.Download, address, withUser(&other)),
			doGet(h.Download, strings.Replace(address, "episode=2", "episode=3", 1), withUser(&owner)),
			doGet(h.Download, strings.Replace(address, "season=1", "season=2", 1), withUser(&owner)),
			doGet(h.Download, downloadURL(source, "tmdb:serie:124", "serie", episode+param), withUser(&owner)),
			doGet(h.Download, address+"&subtitleOffset=NaN", withUser(&owner)),
			doGet(h.Download, strings.Replace(address, selected.ID, missing.ID, 1), withUser(&owner)),
		} {
			statusIs(t, r, http.StatusUnprocessableEntity)
			if decodeMap(t, r)["code"] != "download_subtitle_failed" || r.Header().Get("Content-Disposition") != "" {
				t.Errorf("wrong error response: %s", r.Body)
			}
		}
	})
	t.Run("extensionless HLS uses the selected cached track", func(t *testing.T) {
		audioVideo.Store(testEpisodeTS(t))
		attachTestRemuxManager(t, h, remux.Config{TempDir: t.TempDir()})
		statusIs(t, doGet(h.SubtitleProxy, selected.URL), http.StatusOK)
		for _, format := range []string{"mkv", "mp4"} {
			download := doGet(h.Download, address+"&format="+format+"&subtitleOffset=0.5", withUser(&owner))
			statusIs(t, download, http.StatusOK)
			cmd := exec.CommandContext(t.Context(), "ffmpeg", "-v", "error", "-i", "pipe:0", "-map", "0:s:m:language:tur", "-f", "srt", "pipe:1")
			cmd.Stdin = download.Body
			cues, err := cmd.CombinedOutput()
			if err != nil || !bytes.Contains(cues, []byte("Merhaba")) || !bytes.Contains(cues, []byte("00:00:01,")) {
				t.Errorf("%s subtitle timing: %s, %v", format, cues, err)
			}
		}
		if subtitleFetches.Load() != 1 {
			t.Errorf("subtitle fetched %d times", subtitleFetches.Load())
		}
	})
}
