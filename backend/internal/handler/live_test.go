package handler

// live_test.go covers live-TV channel cards: how the shelf marks one in its signed
// token, how /api/addons/{token} answers it without touching TMDB, and how
// /api/addons/{token}/sources and the source-id resolution behave.

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"geekmovievault/internal/auth"
	"geekmovievault/internal/manifests"
	"geekmovievault/internal/provider"
	"geekmovievault/internal/proxy"
)

// fakeLiveSources is the provider fake plus the one extra capability the live
// routes assert for.
type fakeLiveSources struct {
	*fakeSources
	mu      sync.Mutex
	answers []provider.StreamsResult // one per call; the last repeats
	err     error
	calls   []string
}

func (f *fakeLiveSources) LiveStreams(_ context.Context, providerKey, id string) (provider.StreamsResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, providerKey+"|"+id)
	if f.err != nil {
		return provider.StreamsResult{}, f.err
	}
	i := len(f.calls) - 1
	if i >= len(f.answers) {
		i = len(f.answers) - 1
	}
	return f.answers[i], nil
}

func liveCandidate(url, quality string) provider.Candidate {
	return provider.Candidate{
		Provider: "5-live-tv", URL: url, Quality: quality, Format: provider.FormatHLS,
		Headers: map[string]string{"Referer": "https://secret.example/"},
	}
}

func liveHandler(t *testing.T, answers ...provider.StreamsResult) (*Handler, *fakeLiveSources) {
	t.Helper()
	h, _, _, _ := addonHandler(t)
	fake := &fakeLiveSources{fakeSources: newFakeSources(), answers: answers}
	h.Providers = fake
	return h, fake
}

func liveToken(t *testing.T, h *Handler) string {
	t.Helper()
	return signCard(t, h, auth.AddonCardPayload{
		CatalogID: "live_tv_list", Type: "serie", ID: "tv:channel-1", Title: "Channel 1 HD",
		Provider: "5-live-tv", Live: true,
	})
}

func getLiveSources(h *Handler, token string) *httptest.ResponseRecorder {
	return doGet(h.LiveSources, "/api/addons/"+token+"/sources", withPathValue("token", token))
}

func TestShelfMarksOnlyBundleLiveCardsAsLive(t *testing.T) {
	h, _, _, _ := addonHandler(t)
	bundle := addonCatalog{
		ManifestID: "5",
		Row:        bundleRow("5", "live_tv_list", "serie", "live-tv"),
	}
	shelf := h.addonShelfFrom(bundle, []manifests.CatalogCard{
		{ID: "tv:channel-1", Title: "Channel 1 HD", Type: "serie"},
		{ID: "provider-a:movie:sample-title", Title: "Psycho Killer", Type: "serie"},
	}, 10)
	if len(shelf.Items) != 2 {
		t.Fatalf("items = %d, want 2", len(shelf.Items))
	}

	live, err := auth.VerifyAddonToken(h.Config.JWTSecret, shelf.Items[0].Token)
	if err != nil {
		t.Fatalf("VerifyAddonToken: %v", err)
	}
	if !live.Live || live.Provider != "5-live-tv" {
		t.Errorf("channel card payload = %+v, want Live with provider 5-live-tv", live)
	}
	plain, err := auth.VerifyAddonToken(h.Config.JWTSecret, shelf.Items[1].Token)
	if err != nil {
		t.Fatalf("VerifyAddonToken: %v", err)
	}
	if plain.Live || plain.Provider != "" {
		t.Errorf("ordinary bundle card payload = %+v, want it left to the TMDB route", plain)
	}

	// An HTTP catalogue has no bundle to play from, whatever its ids look like.
	httpShelf := h.addonShelfFrom(addonCatalog{
		ManifestID: "1",
		Row:        manifests.CatalogRow{ManifestID: "1", CatalogID: "top", Type: "serie", Via: "http"},
	}, []manifests.CatalogCard{{ID: "tv:fake", Title: "x", Type: "serie"}}, 10)
	got, err := auth.VerifyAddonToken(h.Config.JWTSecret, httpShelf.Items[0].Token)
	if err != nil {
		t.Fatalf("VerifyAddonToken: %v", err)
	}
	if got.Live {
		t.Errorf("an http catalogue card was marked live: %+v", got)
	}
}

func TestAddonRouteAnswersALiveCardWithoutTMDB(t *testing.T) {
	h, catalogFake, _, _ := addonHandler(t)
	rec := getAddon(h, liveToken(t, h))

	statusIs(t, rec, http.StatusOK)
	out := decodeAddonTarget(t, rec)
	if !out.Live || out.MediaID != "" || out.Title != "Channel 1 HD" {
		t.Errorf("AddonTarget = %+v, want live, no media id, title Channel 1 HD", out)
	}
	if n := catalogFake.totalCalls(); n != 0 {
		t.Errorf("TMDB was called %d times for a live channel, want 0", n)
	}
}

func TestLiveSourcesCarryNoURLAndNoHeaders(t *testing.T) {
	h, fake := liveHandler(t, provider.StreamsResult{Candidates: []provider.Candidate{
		liveCandidate("https://cdn.example/channel1.m3u8?token=abc", "1080p"),
	}})
	rec := getLiveSources(h, liveToken(t, h))

	statusIs(t, rec, http.StatusOK)
	body := rec.Body.String()
	for _, leak := range []string{"cdn.example", "token=abc", "secret.example", "Referer"} {
		if strings.Contains(body, leak) {
			t.Errorf("sources body leaks %q: %s", leak, body)
		}
	}
	var out provider.SourcesResult
	decode(t, rec, &out)
	if len(out.Sources) != 1 || out.Sources[0].Quality != "1080p" {
		t.Fatalf("sources = %+v, want the one 1080p stream", out.Sources)
	}
	if len(fake.calls) != 1 || fake.calls[0] != "5-live-tv|tv:channel-1" {
		t.Errorf("bundle calls = %v, want the card's own provider and id", fake.calls)
	}
}

func TestLiveSourcesRefusesWhatIsNotALiveCard(t *testing.T) {
	h, fake := liveHandler(t, provider.StreamsResult{})

	forged := liveToken(t, h) + "x"
	statusIs(t, getLiveSources(h, forged), http.StatusBadRequest)

	ordinary := signCard(t, h, auth.AddonCardPayload{CatalogID: "top", Type: "movie", ID: "tmdb:603"})
	statusIs(t, getLiveSources(h, ordinary), http.StatusNotFound)

	// A card that says Live but names no bundle cannot be played from anywhere.
	noProvider := signCard(t, h, auth.AddonCardPayload{CatalogID: "c", Type: "serie", ID: "tv:x", Live: true})
	statusIs(t, getLiveSources(h, noProvider), http.StatusNotFound)

	if len(fake.calls) != 0 {
		t.Errorf("the bundle was asked %d times for refused tokens, want 0", len(fake.calls))
	}
}

func TestLiveSourcesReportsABundleFailure(t *testing.T) {
	h, fake := liveHandler(t)
	fake.err = provider.ErrTimeout
	statusIs(t, getLiveSources(h, liveToken(t, h)), http.StatusGatewayTimeout)

	fake.err = errors.New("boom")
	statusIs(t, getLiveSources(h, liveToken(t, h)), http.StatusBadGateway)
}

func TestLiveCandidateResolution(t *testing.T) {
	card := auth.AddonCardPayload{ID: "tv:channel-1", Provider: "5-live-tv", Live: true}
	first := liveCandidate("https://cdn.example/a.m3u8?sig=1", "1080p")
	resigned := liveCandidate("https://cdn.example/a.m3u8?sig=2", "1080p")
	other := liveCandidate("https://cdn.example/b.m3u8", "720p")

	t.Run("exact id from the cached listing", func(t *testing.T) {
		h, fake := liveHandler(t, provider.StreamsResult{Candidates: []provider.Candidate{first, other}})
		if _, err := h.liveStreams(context.Background(), card, true); err != nil {
			t.Fatal(err)
		}
		got, err := h.liveCandidate(context.Background(), card, provider.SourceID(first))
		if err != nil || got.URL != first.URL {
			t.Fatalf("got %+v, %v; want the first candidate", got, err)
		}
		if len(fake.calls) != 1 {
			t.Errorf("bundle calls = %d, want the listing's one (the click reads the cache)", len(fake.calls))
		}
	})

	t.Run("a re-signed URL resolves by provider and quality", func(t *testing.T) {
		h, _ := liveHandler(t,
			provider.StreamsResult{Candidates: []provider.Candidate{first, other}},
			provider.StreamsResult{Candidates: []provider.Candidate{resigned, other}},
		)
		if _, err := h.liveStreams(context.Background(), card, true); err != nil {
			t.Fatal(err)
		}
		// The cached list still holds `first`, so asking for a digest the bundle
		// has since replaced goes to a fresh listing and matches on identity.
		got, err := h.liveCandidate(context.Background(), card, provider.SourceID(liveCandidate("https://cdn.example/a.m3u8?sig=0", "1080p")))
		if err != nil || got.URL != resigned.URL {
			t.Fatalf("got %+v, %v; want the re-signed candidate", got, err)
		}
	})

	t.Run("several streams at one quality is stale, not gone", func(t *testing.T) {
		h, _ := liveHandler(t, provider.StreamsResult{Candidates: []provider.Candidate{first, resigned}})
		_, err := h.liveCandidate(context.Background(), card, provider.SourceID(liveCandidate("https://cdn.example/a.m3u8?sig=0", "1080p")))
		if !errors.Is(err, provider.ErrSourceAmbiguous) {
			t.Fatalf("err = %v, want ErrSourceAmbiguous", err)
		}
	})

	t.Run("a stream that is gone", func(t *testing.T) {
		h, _ := liveHandler(t, provider.StreamsResult{Candidates: []provider.Candidate{other}})
		_, err := h.liveCandidate(context.Background(), card, provider.SourceID(first))
		if !errors.Is(err, provider.ErrSourceGone) {
			t.Fatalf("err = %v, want ErrSourceGone", err)
		}
	})
}

// TestLivePlay covers GET /api/stream/live/{token}/play: auth, token/src
// validation, error mapping (404/409/502), SSRF media-policy gate, HLS
// playlist rewriting with provider headers, and direct byte streaming.
func TestLivePlay(t *testing.T) {
	playLive := func(h *Handler, token, src string, opts ...reqOpt) *httptest.ResponseRecorder {
		target := "/api/stream/live/" + token + "/play"
		if src != "" {
			target += "?src=" + src
		}
		all := append([]reqOpt{withPathValue("token", token)}, opts...)
		return doGet(h.LivePlay, target, all...)
	}

	withStreamer := func(h *Handler, allowLoopback bool) {
		h.Config.ProxyChunkSize = 1024
		h.Config.ProxyMaxConns = 10
		h.Config.ProxyMaxConcurrentStreams = 2
		h.Config.ProxyIdleTimeout = time.Second
		var opts []proxy.StreamerOption
		if allowLoopback {
			opts = append(opts,
				proxy.WithManifestClient(trustingClient()),
				proxy.WithHTTPClient(trustingClient()),
				proxy.WithURLPolicy(func(string) error { return nil }),
				proxy.WithHostPolicy(func(string) error { return nil }),
			)
		}
		h.Streamer = proxy.NewStreamer(h.Config, h.DB, opts...)
	}

	t.Run("guards auth, streamer availability, token, and source id", func(t *testing.T) {
		h, _ := liveHandler(t, provider.StreamsResult{})
		user := newUser(t, h.DB, "alice", false)
		tok := liveToken(t, h)

		statusIs(t, playLive(h, tok, "5-live-tv:1080p:abcdef0123456789"), http.StatusUnauthorized)
		statusIs(t, playLive(h, tok, "5-live-tv:1080p:abcdef0123456789", withUser(&user)), http.StatusServiceUnavailable)

		withStreamer(h, false)
		statusIs(t, playLive(h, tok+"x", "5-live-tv:1080p:abcdef0123456789", withUser(&user)), http.StatusBadRequest)
		ordinary := signCard(t, h, auth.AddonCardPayload{CatalogID: "top", Type: "movie", ID: "tmdb:603"})
		statusIs(t, playLive(h, ordinary, "5-live-tv:1080p:abcdef0123456789", withUser(&user)), http.StatusNotFound)
		statusIs(t, playLive(h, tok, "bad-id", withUser(&user)), http.StatusBadRequest)
	})

	t.Run("maps gone, ambiguous, and SSRF policy rejections", func(t *testing.T) {
		first := liveCandidate("http://127.0.0.1/live.m3u8", "1080p")
		second := liveCandidate("http://127.0.0.1/live2.m3u8", "1080p")
		h, _ := liveHandler(t, provider.StreamsResult{Candidates: []provider.Candidate{first}})
		withStreamer(h, false) // strict production media policy blocks http://127.0.0.1
		user := newUser(t, h.DB, "alice", false)
		tok := liveToken(t, h)

		// SSRF / non-HTTPS blocked with 502.
		statusIs(t, playLive(h, tok, provider.SourceID(first), withUser(&user)), http.StatusBadGateway)
		// Gone -> 404.
		statusIs(t, playLive(h, tok, provider.SourceID(liveCandidate("https://cdn.example/missing.m3u8", "720p")), withUser(&user)), http.StatusNotFound)

		// Ambiguous -> 409 source_stale.
		hAmb, _ := liveHandler(t, provider.StreamsResult{Candidates: []provider.Candidate{first, second}})
		withStreamer(hAmb, false)
		ambUser := newUser(t, hAmb.DB, "bob", false)
		stale := playLive(hAmb, liveToken(t, hAmb), provider.SourceID(liveCandidate("https://cdn.example/old.m3u8", "1080p")), withUser(&ambUser))
		statusIs(t, stale, http.StatusConflict)
		bodyContains(t, stale, "source_stale")
	})

	t.Run("rewrites HLS playlist without leaking upstream host", func(t *testing.T) {
		var sawReferer string
		cdn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			sawReferer = r.Header.Get("Referer")
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			_, _ = w.Write([]byte("#EXTM3U\n#EXTINF:4.0,\nchunk-1.ts\n"))
		}))
		defer cdn.Close()

		cand := liveCandidate(cdn.URL+"/channel1.m3u8", "1080p")
		h, _ := liveHandler(t, provider.StreamsResult{Candidates: []provider.Candidate{cand}})
		withStreamer(h, true)
		user := newUser(t, h.DB, "alice", false)

		rec := playLive(h, liveToken(t, h), provider.SourceID(cand), withUser(&user))
		statusIs(t, rec, http.StatusOK)
		body := rec.Body.String()
		if !strings.Contains(body, "/api/stream/hls?") {
			t.Errorf("rewritten playlist missing /api/stream/hls: %s", body)
		}
		if strings.Contains(body, cdn.URL) {
			t.Errorf("rewritten playlist leaked upstream host: %s", body)
		}
		if sawReferer != "https://secret.example/" {
			t.Errorf("upstream Referer = %q, want provider header", sawReferer)
		}
	})

	t.Run("proxies non-HLS live bytes directly with provider headers", func(t *testing.T) {
		cdn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Referer") != "https://secret.example/" {
				http.Error(w, "missing referer", http.StatusForbidden)
				return
			}
			w.Header().Set("Content-Type", "video/mp2t")
			_, _ = w.Write([]byte("raw-ts-stream-bytes"))
		}))
		defer cdn.Close()

		cand := provider.Candidate{
			Provider: "5-live-tv", URL: cdn.URL + "/channel.ts", Quality: "1080p",
			Format: provider.FormatMP4, Headers: map[string]string{"Referer": "https://secret.example/"},
		}
		h, _ := liveHandler(t, provider.StreamsResult{Candidates: []provider.Candidate{cand}})
		withStreamer(h, true)
		user := newUser(t, h.DB, "alice", false)

		rec := playLive(h, liveToken(t, h), provider.SourceID(cand), withUser(&user))
		statusIs(t, rec, http.StatusOK)
		if rec.Body.String() != "raw-ts-stream-bytes" {
			t.Errorf("body = %q, want raw-ts-stream-bytes", rec.Body.String())
		}
	})
}

type blockingLiveSources struct {
	*fakeSources
	entered chan struct{}
	release chan struct{}
	result  provider.StreamsResult
}

func (b *blockingLiveSources) LiveStreams(_ context.Context, _, _ string) (provider.StreamsResult, error) {
	close(b.entered)
	<-b.release
	return b.result, nil
}

func TestForgetReadySourcesPreventsInFlightLiveFetchFromRepopulatingCache(t *testing.T) {
	h, _, _, _ := addonHandler(t)
	blocker := &blockingLiveSources{
		fakeSources: newFakeSources(),
		entered:     make(chan struct{}),
		release:     make(chan struct{}),
		result: provider.StreamsResult{
			Candidates: []provider.Candidate{liveCandidate("https://cdn.example/stale.m3u8", "1080p")},
		},
	}
	h.Providers = blocker
	card := auth.AddonCardPayload{ID: "tv:channel-1", Provider: "5-live-tv", Live: true}

	done := make(chan error, 1)
	go func() {
		_, err := h.liveStreams(context.Background(), card, true)
		done <- err
	}()

	<-blocker.entered
	h.ForgetReadySources()
	close(blocker.release)

	if err := <-done; err != nil {
		t.Fatalf("liveStreams: %v", err)
	}
	if cached, ok := h.live.Get(liveKey(card.Provider, card.ID)); ok {
		t.Fatalf("in-flight liveStreams repopulated cache after ForgetReadySources: %+v", cached)
	}
}
