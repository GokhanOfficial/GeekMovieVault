package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"geekmovievault/internal/catalog"
	"geekmovievault/internal/config"
	"geekmovievault/internal/manifests"
	"geekmovievault/internal/proxy"
)

type fakeIMDbCatalog struct {
	*fakeCatalog
	imdbID string
}

func (f *fakeIMDbCatalog) IMDbID(_ context.Context, _ catalog.ID) (string, error) {
	return f.imdbID, nil
}

func TestSubtitlesEndpointAndSignedProxyNeverLeakUpstreamURL(t *testing.T) {
	const secretToken = "TOP_SECRET_SUBPOOL_TOKEN_987654"
	var hits atomic.Int32
	var upstream *httptest.Server
	upstream = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/auth=" + secretToken + "/subtitles/movie/tt0133093.json":
			hits.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"subtitles": []map[string]string{
					{"id": "sub1", "lang": "tur", "url": upstream.URL + "/download/" + secretToken + "/matrix.srt"},
				},
			})
		case "/download/" + secretToken + "/matrix.srt":
			w.Header().Set("Content-Type", "text/plain")
			_, _ = w.Write([]byte("1\r\n00:00:01,000 --> 00:00:03,500\r\nMatrix'e hoş geldin.\r\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()

	db := newTestDB(t)
	cfg := &config.Config{
		JWTSecret:     "test-jwt-secret-that-is-well-over-32-characters-long",
		ManifestHosts: "127.0.0.1",
	}
	store := manifests.NewStore(db)
	entry, err := store.Upsert(context.Background(), manifests.Entry{
		URL:     upstream.URL + "/auth=" + secretToken + "/manifest.json",
		Label:   "SubPool",
		Enabled: true,
	})
	if err != nil {
		t.Fatalf("upsert manifest: %v", err)
	}
	if err := store.RecordParse(context.Background(), entry.ID, manifests.Manifest{
		HasSubtitles: true,
	}); err != nil {
		t.Fatalf("record parse: %v", err)
	}

	streamer := proxy.NewStreamer(cfg, db,
		proxy.WithManifestClient(upstream.Client()),
		proxy.WithURLPolicy(func(string) error { return nil }),
	)
	h := &Handler{
		DB:             db,
		Config:         cfg,
		Catalog:        &fakeIMDbCatalog{fakeCatalog: newFakeCatalog(), imdbID: "tt0133093"},
		Manifests:      store,
		SubtitleClient: manifests.NewSubtitleClient(cfg),
		Streamer:       streamer,
	}
	user := newUser(t, db, "viewer", false)

	// Unauthenticated request is rejected.
	unauth := doGet(h.Subtitles, "/api/media/media/tmdb:movie:603/subtitles",
		withPathValue("mediaID", "tmdb:movie:603"))
	statusIs(t, unauth, http.StatusUnauthorized)

	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			rec := doGet(h.Subtitles, "/api/media/media/tmdb:movie:603/subtitles?type=movie", withUser(&user), withPathValue("mediaID", "tmdb:movie:603"))
			if rec.Code != 200 || !strings.Contains(rec.Body.String(), "/api/stream/subtitle?") {
				t.Errorf("concurrent subtitle request failed: %d", rec.Code)
			}
		})
	}
	wg.Wait()
	// Authenticated request returns signed same-origin URL and NEVER leaks secretToken.
	rec := doGet(h.Subtitles, "/api/media/media/tmdb:movie:603/subtitles?type=movie",
		withUser(&user), withPathValue("mediaID", "tmdb:movie:603"))
	statusIs(t, rec, http.StatusOK)

	if hits.Load() != 1 {
		t.Fatalf("addon calls for same title: %d", hits.Load())
	}
	rawBody := rec.Body.String()
	if strings.Contains(rawBody, secretToken) {
		t.Fatalf("subtitles response leaked upstream auth token: %s", rawBody)
	}
	var out SubtitlesOut
	decode(t, rec, &out)
	if out.Count != 1 || len(out.Subtitles) != 1 {
		t.Fatalf("got %d subtitles, want 1: %+v", out.Count, out)
	}
	track := out.Subtitles[0]
	if !strings.HasPrefix(track.URL, "/api/stream/subtitle?") {
		t.Fatalf("track URL = %q, want /api/stream/subtitle?...", track.URL)
	}
	if track.SrcLang != "tr" {
		t.Errorf("srclang = %q, want tr", track.SrcLang)
	}

	entry.Label = "Renamed"
	if _, err := store.Update(t.Context(), entry.ID, entry); err != nil {
		t.Fatal(err)
	}
	renamed := doGet(h.Subtitles, "/subtitles?type=movie", withUser(&user), withPathValue("mediaID", "tmdb:movie:603"))
	if hits.Load() != 2 || !strings.Contains(renamed.Body.String(), "Renamed") {
		t.Error("manifest change did not invalidate subtitle list")
	}
	// Fetching the signed proxy URL returns converted WebVTT.
	proxyRec := doGet(h.SubtitleProxy, track.URL)
	statusIs(t, proxyRec, http.StatusOK)
	if ct := proxyRec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/vtt") {
		t.Errorf("Content-Type = %q, want text/vtt", ct)
	}
	vtt := proxyRec.Body.String()
	if !strings.HasPrefix(vtt, "WEBVTT") || !strings.Contains(vtt, "00:00:01.000 --> 00:00:03.500") || !strings.Contains(vtt, "Matrix'e hoş geldin.") {
		t.Errorf("unexpected WebVTT body: %q", vtt)
	}

	// Tampering with signature returns 403.
	tampered := doGet(h.SubtitleProxy, track.URL+"x")
	statusIs(t, tampered, http.StatusForbidden)
}

func TestSubtitlePartialThenCompleteAndEmptyCache(t *testing.T) {
	var count atomic.Int32
	gate := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count.Add(1)
		name := strings.Split(r.URL.Path, "/")[1]
		if name == "slow" {
			select {
			case <-gate:
			case <-r.Context().Done():
				return
			}
		}
		if name == "empty" {
			_, _ = w.Write([]byte(`{"subtitles":[]}`))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"subtitles": []map[string]string{{"id": name, "lang": "eng", "url": "https://cdn.example/" + name + ".srt"}}})
	}))
	defer server.Close()
	h := &Handler{Config: &config.Config{ManifestHosts: "127.0.0.1"}, Catalog: &fakeIMDbCatalog{fakeCatalog: newFakeCatalog(), imdbID: "tt1234567"}}
	entry := func(name string) manifests.Entry {
		return manifests.Entry{Enabled: true, HasSubtitles: true, URL: server.URL + "/" + name + "/manifest.json"}
	}
	fetch := func(entries ...manifests.Entry) int {
		return len(h.subtitleTracks(context.Background(), catalog.ID{Type: catalog.TypeMovie, TMDBID: 603}, 0, 0, entries))
	}
	firstEmpty := fetch(entry("empty"))
	secondEmpty := fetch(entry("empty"))
	if firstEmpty != 0 || secondEmpty != 0 || count.Load() != 1 {
		t.Fatal("empty result was not cached")
	}
	partial := fetch(entry("slow"), entry("fast"))
	close(gate)
	if partial != 1 {
		t.Fatalf("expected one early result, got %d", partial)
	}
	waitFor(t, func() bool { return fetch(entry("slow"), entry("fast")) == 2 })
	if count.Load() != 3 {
		t.Fatal("duplicate addon calls")
	}
}
