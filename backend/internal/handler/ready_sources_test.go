package handler

import (
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"geekmovievault/internal/manifests"
	"geekmovievault/internal/provider"
)

const testSourceID = "stub:1080p:abcdef0123456789"

// mp4Handler serves one MP4 source whose upstream answers with the given status.
func mp4Handler(t *testing.T) (h *Handler, fake *fakeSources, spy *dbSpy, status *atomic.Int32) {
	t.Helper()
	status = new(atomic.Int32)
	status.Store(http.StatusPartialContent)
	upstream := hlsServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "video/mp4")
		w.WriteHeader(int(status.Load()))
		_, _ = io.WriteString(w, strings.Repeat("v", 1024))
	})
	h, fake = playbackHandler(t, nil)
	fake.candidate = provider.Candidate{Provider: "stub", URL: upstream.URL + "/movie.mp4", Format: provider.FormatMP4}
	h.DB, spy = newSpyDB(t, nil)
	h.Manifests = manifests.NewStore(h.DB)
	return h, fake, spy, status
}

func TestSeekingInAnMP4IsOnePlay(t *testing.T) {
	h, fake, spy, _ := mp4Handler(t)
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

func TestAFailedOrDisabledSourceIsResolvedAgain(t *testing.T) {
	h, fake, _, status := mp4Handler(t)
	user := newUser(t, h.DB, "alice", false)
	play := func() int {
		return doGet(h.Play, playURL(testSourceID, "tmdb:movie:603", "movie", ""), withUser(&user)).Code
	}
	resolved := func(want int) {
		t.Helper()
		if got := len(fake.resolvedIDs()); got != want {
			t.Fatalf("resolved %d times, want %d", got, want)
		}
	}
	play()
	play()
	resolved(1)

	status.Store(http.StatusForbidden) // the signed URL expired
	if got := play(); got != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502", got)
	}
	resolved(1)
	status.Store(http.StatusPartialContent)
	play()
	resolved(2)

	h.manifestsChanged() // the operator may have disabled this provider
	play()
	resolved(3)
}

func TestReadySourcesExpireAndStayBounded(t *testing.T) {
	var ready readySources
	now := time.Now()
	title := titleKey{tmdbID: 603, mediaType: "movie"}
	headers := map[string]string{"Referer": "https://a.example/"}
	ready.put(title, "a", provider.Candidate{URL: "https://cdn.example/a", Headers: headers}, now.Add(time.Minute))
	headers["Referer"] = "changed"

	got, ok := ready.get(title, "a", now)
	if !ok || got.Headers["Referer"] != "https://a.example/" {
		t.Fatalf("got %+v ok=%v, want a private copy", got, ok)
	}
	if _, ok := ready.get(titleKey{tmdbID: 603, mediaType: "series", season: 1, episode: 1}, "a", now); ok {
		t.Error("a source of one title was returned for another")
	}
	if _, ok := ready.get(title, "a", now.Add(time.Minute)); ok {
		t.Error("an expired source was returned")
	}
	for i := range maxReadySources + 10 {
		ready.put(titleKey{tmdbID: i}, "a", provider.Candidate{}, now.Add(time.Hour))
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
