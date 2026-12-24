package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"geekmovievault/internal/manifests"
	"geekmovievault/internal/models"
	"geekmovievault/internal/provider"
	"geekmovievault/internal/proxy"
)

const testSourceID = "stub:1080p:abcdef0123456789"

// mp4Handler serves one MP4 source.
func mp4Handler(t *testing.T) (h *Handler, fake *fakeSources, spy *dbSpy) {
	t.Helper()
	upstream := hlsServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "video/mp4")
		w.WriteHeader(http.StatusPartialContent)
		_, _ = io.WriteString(w, strings.Repeat("v", 1024))
	})
	h, fake = playbackHandler(t, nil)
	fake.candidate = provider.Candidate{Provider: "stub", URL: upstream.URL + "/movie.mp4", Format: provider.FormatMP4}
	h.DB, spy = newSpyDB(t, nil)
	h.Manifests = manifests.NewStore(h.DB)
	return h, fake, spy
}

func TestSeekingInAnMP4IsOnePlay(t *testing.T) {
	h, fake, spy := mp4Handler(t)
	alice, bob := newUser(t, h.DB, "alice", false), newUser(t, h.DB, "bob", false)
	target := playURL(testSourceID, "tmdb:movie:603", "movie", "")
	spy.reset()

	for range 10 {
		statusIs(t, doGet(h.Play, target, withUser(&alice), func(r *http.Request) { r.Header.Set("Range", "bytes=1000-") }), http.StatusPartialContent)
	}
	if got := h.GetProviderUsageMap(t.Context())["stub"].PlayCount; got != 1 {
		t.Errorf("ten range requests of one viewer counted as %d plays, want 1", got)
	}
	if got := len(fake.resolvedIDs()); got != 1 {
		t.Errorf("the source was resolved %d times, want 1", got)
	}
	if got := spy.count("WITH bundles"); got != 1 {
		t.Errorf("%d provider plans were computed, want 1", got)
	}

	doGet(h.Play, target, withUser(&bob))
	doGet(h.Play, target+"&download=1", withUser(&alice))
	usage := h.GetProviderUsageMap(t.Context())["stub"]
	if usage.PlayCount != 2 || usage.DownloadCount != 1 {
		t.Errorf("plays=%d downloads=%d, want 2 and 1: another viewer and a download count", usage.PlayCount, usage.DownloadCount)
	}
}

// fakeSidecar answers scans and lookups with one source of provider "p" of manifest 3,
// under a link whose signature the test can replace.
type fakeSidecar struct {
	signature atomic.Int32
	removed   atomic.Bool   // the registry without the provider has arrived
	release   chan struct{} // when set, holds the scan's source back
}

func (s *fakeSidecar) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	link := fmt.Sprintf("https://cdn.example.test/v.mp4?sig=%d", s.signature.Load())
	if r.URL.Path == "/streams/stream" {
		fmt.Fprintln(w, `{"t":"ready","providers":[{"key":"3-p","display":"P"}],"total":1}`)
		w.(http.Flusher).Flush()
		if s.release != nil {
			<-s.release
		}
		fmt.Fprintf(w, `{"t":"source","provider":"3-p","url":%q,"quality":"1080p","format":"mp4"}`+"\n", link)
		fmt.Fprintln(w, `{"t":"done","count":1,"providers_with_sources":1}`)
		return
	}
	if s.removed.Load() {
		fmt.Fprint(w, `{"streams":[],"failed":[]}`)
		return
	}
	fmt.Fprintf(w, `{"streams":[{"provider":"3-p","url":%q,"quality":"1080p","format":"mp4"}],"failed":[]}`, link)
}

// sidecarHandler runs a Handler with the real provider client. media serves the CDN.
func sidecarHandler(t *testing.T, sidecar *fakeSidecar, media http.HandlerFunc) (h *Handler, user models.User) {
	t.Helper()
	srv, cdn := httptest.NewServer(sidecar), httptest.NewTLSServer(media)
	t.Cleanup(srv.Close)
	t.Cleanup(cdn.Close)
	client := trustingClient()
	client.Transport.(*http.Transport).DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, cdn.Listener.Addr().String())
	}
	h, _ = playbackHandler(t, nil)
	h.Config.MediaHosts = "" // any public host, as by default
	h.Streamer = proxy.NewStreamer(h.Config, h.DB, proxy.WithHTTPClient(client))
	h.Providers = provider.NewClient(h.Config, provider.WithBaseURL(srv.URL))
	h.Manifests = manifests.NewStore(h.DB)
	seedFourTestManifests(t, h)
	if err := h.Manifests.ReplaceProviders(t.Context(), "3", []manifests.ProviderRow{
		{ManifestID: "3", ProviderID: "p", Name: "P", Filename: "p.js", Categories: []string{"movie"}},
		{ManifestID: "3", ProviderID: "q", Name: "Q", Filename: "q.js", Categories: []string{"movie"}},
	}); err != nil {
		t.Fatal(err)
	}
	return h, newUser(t, h.DB, "alice", false)
}

// scanFirstSource lists the film's sources and returns the id of the first.
func scanFirstSource(h *Handler, user *models.User) string {
	rec := doGet(h.SourcesStream, "/?type=movie", withUser(user), withPathValue("mediaID", "tmdb:movie:603"))
	for line := range strings.Lines(rec.Body.String()) {
		var event streamEventOut
		if json.Unmarshal([]byte(line), &event) == nil && event.Source != nil {
			return event.Source.ID
		}
	}
	return "none in " + rec.Body.String()
}

func playMovie(h *Handler, user *models.User, sourceID string) int {
	return doGet(h.Play, playURL(sourceID, "tmdb:movie:603", "movie", ""), withUser(user)).Code
}

func disableProvider(t *testing.T, h *Handler, user *models.User) {
	t.Helper()
	statusIs(t, doRequest(h.UpdateManifestProvider, http.MethodPut, "/", `{"enabled":false}`, withUser(user),
		withPathValue("manifestID", "3"), withPathValue("providerID", "p")), http.StatusOK)
}

func serveVideo(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "video/mp4")
	_, _ = io.WriteString(w, "video")
}

func TestARefusedLinkIsReplacedByAFreshOne(t *testing.T) {
	sidecar := &fakeSidecar{}
	var expired atomic.Value
	expired.Store("none")
	h, user := sidecarHandler(t, sidecar, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("sig") == expired.Load() {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		serveVideo(w, r)
	})
	id := scanFirstSource(h, &user)
	if got := playMovie(h, &user, id); got != http.StatusOK {
		t.Fatalf("first play of %s = %d", id, got)
	}
	expired.Store("0")
	sidecar.signature.Store(1)
	if got := playMovie(h, &user, id); got != http.StatusBadGateway {
		t.Fatalf("play of an expired link = %d, want 502", got)
	}
	// The listing cache still holds the expired link, so this proves it was skipped.
	for range 2 {
		if got := playMovie(h, &user, id); got != http.StatusOK {
			t.Fatalf("play after the refusal = %d, want a fresh link", got)
		}
	}
}

func TestADisabledProviderStopsPlaying(t *testing.T) {
	t.Run("found by a scan that was running", func(t *testing.T) {
		sidecar := &fakeSidecar{release: make(chan struct{})}
		h, user := sidecarHandler(t, sidecar, serveVideo)
		listed := make(chan string, 1)
		go func() { listed <- scanFirstSource(h, &user) }()
		waitFor(t, func() bool {
			h.streamRunsMu.Lock()
			defer h.streamRunsMu.Unlock()
			return len(h.streamRuns) == 1
		})
		time.Sleep(50 * time.Millisecond) // the run has asked the sidecar
		disableProvider(t, h, &user)
		sidecar.removed.Store(true)
		close(sidecar.release)
		if got := playMovie(h, &user, <-listed); got != http.StatusNotFound {
			t.Errorf("play = %d, want 404", got)
		}
	})
	t.Run("played before the sidecar had the change", func(t *testing.T) {
		sidecar := &fakeSidecar{}
		h, user := sidecarHandler(t, sidecar, serveVideo)
		id := scanFirstSource(h, &user)
		disableProvider(t, h, &user)
		playMovie(h, &user, id) // the old registry still answers this one
		sidecar.removed.Store(true)
		h.ForgetReadySources() // Scheduler.AfterPush
		if got := playMovie(h, &user, id); got != http.StatusNotFound {
			t.Errorf("play = %d, want 404", got)
		}
	})
}

func TestReadySourcesExpireAndStayBounded(t *testing.T) {
	var ready readySources
	now := time.Now()
	title := titleKey{tmdbID: 603, mediaType: "movie"}
	headers := map[string]string{"Referer": "https://a.example/"}
	ready.put(ready.begin(), title, "a", provider.Candidate{URL: "https://cdn.example/a", Headers: headers}, now.Add(time.Minute))
	headers["Referer"] = "changed"

	got, ok, _ := ready.get(title, "a", now)
	if !ok || got.Headers["Referer"] != "https://a.example/" {
		t.Fatalf("got %+v ok=%v, want a private copy", got, ok)
	}
	if _, ok, _ := ready.get(titleKey{tmdbID: 603, mediaType: "series", season: 1, episode: 1}, "a", now); ok {
		t.Error("a source of one title was returned for another")
	}
	if _, ok, _ := ready.get(title, "a", now.Add(time.Minute)); ok {
		t.Error("an expired source was returned")
	}
	for i := range maxReadySources + 10 {
		ready.put(ready.begin(), titleKey{tmdbID: i}, "a", provider.Candidate{}, now.Add(time.Hour))
	}
	if n := len(ready.sources); n > maxReadySources {
		t.Errorf("%d sources are kept, want at most %d", n, maxReadySources)
	}

	play := playStart{userID: 1, source: readyKey{title, "a"}}
	if !ready.started(play, now) || ready.started(play, now.Add(5*time.Hour)) || ready.started(play, now.Add(10*time.Hour)) {
		t.Error("requests of one long viewing were counted more than once")
	}
	if !ready.started(play, now.Add(17*time.Hour)) {
		t.Error("watching again the next day was not counted")
	}
	for i := range maxPlayStarts + 10 {
		ready.started(playStart{userID: i}, now)
	}
	if n := len(ready.starts); n > maxPlayStarts {
		t.Errorf("%d starts are kept, want at most %d", n, maxPlayStarts)
	}
}
