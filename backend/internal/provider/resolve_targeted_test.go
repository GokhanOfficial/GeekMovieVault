package provider

// resolve_targeted_test.go pins the targeted half of Resolve: the provider an
// id names is asked FIRST, as a filtered one-provider question, and the general
// fan-out is a fallback rather than the path of first resort.
//
// What these tests assert is order and cost — which request the sidecar saw,
// and how many — because the candidate itself is already covered elsewhere
// (client_test.go's happy paths, task6_test.go's freshness tiers). A hit count
// here is an assertion on the decision, not on the transport.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// happyKultCandidate is happyBody's first row as a Candidate, so a test can
// mint the exact id a general fan-out would hand a viewer — without running a
// fan-out first, which would fill the cache and change which path Resolve
// takes.
var happyKultCandidate = Candidate{
	Provider: "provider-a",
	URL:      "https://cdn.example.test/cdn/hls/abc/master.m3u8?md5=sig",
	Quality:  "1080p",
	Format:   FormatHLS,
}

// journal records the wire body of every /streams request in arrival order.
//
// The handler appends from the server's own goroutines, so it is locked rather
// than assuming the test's goroutine is the only writer — the concurrent
// singleflight probe below has several writers by design.
type journal struct {
	mu     sync.Mutex
	bodies []streamsRequestBody
}

func (j *journal) add(body streamsRequestBody) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.bodies = append(j.bodies, body)
}

func (j *journal) count() int {
	j.mu.Lock()
	defer j.mu.Unlock()
	return len(j.bodies)
}

func (j *journal) at(i int) streamsRequestBody {
	j.mu.Lock()
	defer j.mu.Unlock()
	if i < 0 || i >= len(j.bodies) {
		return streamsRequestBody{}
	}
	return j.bodies[i]
}

// recordingServer answers /streams while journalling each decoded request
// body, so a probe can assert WHICH question was asked without re-implementing
// the decode in every handler.
func recordingServer(t *testing.T, answer func(w http.ResponseWriter, body streamsRequestBody)) (*httptest.Server, *journal) {
	t.Helper()
	j := &journal{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body streamsRequestBody
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode body: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		j.add(body)
		answer(w, body)
	}))
	t.Cleanup(srv.Close)
	return srv, j
}

// TestResolveAnswersFromCacheWithoutAskingTheTarget is the cheap half of
// targeted-first: an entry inside Resolve's own freshness window answers with
// zero HTTP requests, so the targeted provider is never asked either. A
// targeted call on every play click would be the same per-provider cost the
// cache exists to avoid.
func TestResolveAnswersFromCacheWithoutAskingTheTarget(t *testing.T) {
	srv, hits := streamsServer(t, http.StatusOK, happyBody)
	clock := newFakeClock()
	client := newTestClient(t, srv, WithClock(clock.Now))
	req := StreamRequest{TMDBID: 603, MediaType: "movie"}

	if _, err := client.Sources(context.Background(), req); err != nil {
		t.Fatalf("Sources: %v", err)
	}

	clock.Advance(5 * time.Minute)
	resolved, err := client.Resolve(context.Background(), req, SourceID(happyKultCandidate))
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if got := hits.Load(); got != 1 {
		t.Errorf("%d HTTP requests, want 1 (the original Sources): a live entry must answer without a targeted refresh", got)
	}
	if resolved.URL != happyKultCandidate.URL {
		t.Errorf("resolved URL = %q, want the cached candidate's", resolved.URL)
	}
}

// TestResolveTargetsTheNamedProviderBeforeTheGeneralFanOut is the order half.
//
// Deliberately NO Order on the request: the target has to come from the id's own
// provider segment, which is the half of resolveTargetProvider that cannot lean
// on the caller's pool. One sidecar call, and it is the filtered one — the
// general fan-out, which a cut-off may stop before ever reaching this provider,
// must not fire at all.
func TestResolveTargetsTheNamedProviderBeforeTheGeneralFanOut(t *testing.T) {
	srv, j := recordingServer(t, func(w http.ResponseWriter, _ streamsRequestBody) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(happyBody))
	})
	client := newTestClient(t, srv)

	resolved, err := client.Resolve(context.Background(),
		StreamRequest{TMDBID: 603, MediaType: "movie"}, SourceID(happyKultCandidate))
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if resolved.Provider != "provider-a" || resolved.URL != happyKultCandidate.URL {
		t.Errorf("resolved = %+v, want the provider-a candidate", resolved)
	}
	if got := j.count(); got != 1 {
		t.Errorf("%d sidecar calls, want 1: the targeted answer satisfied the id, so no general fan-out may follow", got)
	}
	if first := j.at(0); len(first.Providers) != 1 || first.Providers[0] != "provider-a" {
		t.Errorf("first call providers = %v, want [provider-a]", first.Providers)
	}
}

// TestResolveFallsBackToTheGeneralFanOutWhenTheTargetFails covers both shapes a
// failed targeted question can take. An EMPTY answer and an HTTP 500 need the
// same recovery — the general fan-out — for opposite reasons: the empty answer
// is a successful exchange that did not carry the id, and the 500 is no exchange
// at all. Collapsing only one of them into "give up" would turn a provider that
// answers nothing for this title into "source no longer available".
func TestResolveFallsBackToTheGeneralFanOutWhenTheTargetFails(t *testing.T) {
	for name, targeted := range map[string]func(w http.ResponseWriter){
		"an empty answer": func(w http.ResponseWriter) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"streams":[],"failed":[]}`))
		},
		"an HTTP 500": func(w http.ResponseWriter) {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error":"internal_error","detail":"bundle blew up"}`))
		},
	} {
		t.Run(name, func(t *testing.T) {
			srv, j := recordingServer(t, func(w http.ResponseWriter, body streamsRequestBody) {
				if len(body.Providers) == 1 {
					targeted(w)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(happyBody))
			})
			client := newTestClient(t, srv)

			resolved, err := client.Resolve(context.Background(),
				StreamRequest{TMDBID: 603, MediaType: "movie"}, SourceID(happyKultCandidate))
			if err != nil {
				t.Fatalf("Resolve: %v", err)
			}
			if resolved.URL != happyKultCandidate.URL {
				t.Errorf("resolved = %+v, want the general fan-out's candidate", resolved)
			}
			if got := j.count(); got != 2 {
				t.Fatalf("%d sidecar calls, want 2 (the failed target, then the general fan-out)", got)
			}
			if first := j.at(0); len(first.Providers) != 1 || first.Providers[0] != "provider-a" {
				t.Errorf("first call providers = %v, want the targeted [provider-a]", first.Providers)
			}
			if second := j.at(1); len(second.Providers) != 0 {
				t.Errorf("fallback call providers = %v, want none (a general fan-out)", second.Providers)
			}
		})
	}
}

// twoAt1080Body is a title whose one provider offers TWO streams at one quality.
// It is the fixture both halves of the gone/ambiguous split need: a stale id
// against it is ambiguous (the title resolves, the row does not), while an id
// from a provider that is not in it at all is gone.
const twoAt1080Body = `{"streams":[
	{"provider":"provider-a","url":"https://cdn1.example/a/master.m3u8?md5=A&expires=1","quality":"1080p","format":"hls"},
	{"provider":"provider-a","url":"https://cdn1.example/b/master.m3u8?md5=B&expires=2","quality":"1080p","format":"hls"}
],"failed":[]}`

// staleIDForTwoAt1080 names the provider and quality the fixture carries, with a
// digest over a URL that is in neither answer — the shape a viewer holds after a
// provider re-signed its URLs.
func staleIDForTwoAt1080() string {
	return SourceID(Candidate{
		Provider: "provider-a",
		Quality:  "1080p",
		URL:      "https://cdn1.example/c/master.m3u8?md5=OLD&expires=3",
	})
}

// TestResolveKeepsGoneDistinctFromAmbiguous restates the 404/409 taxonomy for
// the targeted-first order, because the handler branches on exactly these two
// sentinels and each new path through Resolve is a new chance to blur them.
//
// The cache-hit case matters on its own: a stale id against a LIVE entry must be
// answered 409 without paying another fan-out — the entry already proves the
// title resolves, and re-asking would make "refresh the list" cost what the
// cache exists to avoid.
func TestResolveKeepsGoneDistinctFromAmbiguous(t *testing.T) {
	t.Run("a live cache entry answers ambiguous without another fan-out", func(t *testing.T) {
		srv, hits := streamsServer(t, http.StatusOK, twoAt1080Body)
		client := newTestClient(t, srv)
		req := StreamRequest{TMDBID: 603, MediaType: "movie"}
		if _, err := client.Sources(context.Background(), req); err != nil {
			t.Fatalf("Sources: %v", err)
		}

		_, err := client.Resolve(context.Background(), req, staleIDForTwoAt1080())
		if !errors.Is(err, ErrSourceAmbiguous) {
			t.Fatalf("Resolve = %v, want ErrSourceAmbiguous", err)
		}
		if errors.Is(err, ErrSourceGone) {
			t.Error("ErrSourceAmbiguous also matches ErrSourceGone, so /play cannot tell 404 from 409")
		}
		if got := hits.Load(); got != 1 {
			t.Errorf("%d sidecar calls, want 1 (the Sources run): a stale id against a live entry must not trigger a refresh", got)
		}
	})

	t.Run("an id nothing matches is gone after the targeted and general scans", func(t *testing.T) {
		srv, hits := streamsServer(t, http.StatusOK, twoAt1080Body)
		client := newTestClient(t, srv)

		_, err := client.Resolve(context.Background(),
			StreamRequest{TMDBID: 603, MediaType: "movie"}, "nosuchprovider:1080p:0123456789abcdef")
		if !errors.Is(err, ErrSourceGone) {
			t.Fatalf("Resolve = %v, want ErrSourceGone", err)
		}
		if errors.Is(err, ErrSourceAmbiguous) {
			t.Error("ErrSourceGone also matches ErrSourceAmbiguous, so /play cannot tell 409 from 404")
		}
		if got := hits.Load(); got != 2 {
			t.Errorf("%d sidecar calls, want 2 (the targeted scan, then the general one)", got)
		}
	})

	t.Run("an id naming two streams is ambiguous straight off the targeted scan", func(t *testing.T) {
		srv, hits := streamsServer(t, http.StatusOK, twoAt1080Body)
		client := newTestClient(t, srv)

		_, err := client.Resolve(context.Background(),
			StreamRequest{TMDBID: 603, MediaType: "movie"}, staleIDForTwoAt1080())
		if !errors.Is(err, ErrSourceAmbiguous) {
			t.Fatalf("Resolve = %v, want ErrSourceAmbiguous", err)
		}
		if errors.Is(err, ErrSourceGone) {
			t.Error("ErrSourceAmbiguous also matches ErrSourceGone, so /play cannot tell 404 from 409")
		}
		if got := hits.Load(); got != 1 {
			t.Errorf("%d sidecar calls, want 1: the targeted scan alone already proved the title resolves", got)
		}
	})
}

// TestConcurrentTargetedResolvesShareOneFlight is the singleflight half of the
// targeted path. Four viewers clicking the same row inside one flight window
// must produce ONE question to the named provider — the targeted call is
// cheaper than a fan-out but not free, and it is exactly the call a burst of
// clicks would multiply.
//
// The fixture answer is delayed by hand: an instant answer would let the first
// caller's flight finish before the others reach it, and the probe would be
// asserting on scheduling rather than on the deduplication.
func TestConcurrentTargetedResolvesShareOneFlight(t *testing.T) {
	var hits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		time.Sleep(150 * time.Millisecond)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(happyBody))
	}))
	t.Cleanup(srv.Close)
	client := newTestClient(t, srv)

	const callers = 4
	var wg sync.WaitGroup
	resolved := make([]Candidate, callers)
	errs := make([]error, callers)
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			resolved[i], errs[i] = client.Resolve(context.Background(),
				StreamRequest{TMDBID: 603, MediaType: "movie"}, SourceID(happyKultCandidate))
		}(i)
	}
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("Resolve %d: %v", i, err)
		}
		if resolved[i].URL != happyKultCandidate.URL {
			t.Errorf("Resolve %d = %+v, want the provider-a candidate", i, resolved[i])
		}
	}
	if got := hits.Load(); got != 1 {
		t.Errorf("%d targeted calls for %d concurrent Resolves, want 1", got, callers)
	}
}

// TestCacheKeyCanonicalisesDynamicOrder pins the key-level half of the dynamic
// pool: an uncapped dynamic scan's Order is a SET of providers, not a
// sequence, so permutations of the same pool share one entry — while a cap, or a
// non-dynamic request, keeps order-specific keys because there the sequence
// genuinely changes the answer.
func TestCacheKeyCanonicalisesDynamicOrder(t *testing.T) {
	movie := StreamRequest{TMDBID: 603, MediaType: "movie"}

	abDynamic := movie
	abDynamic.Order = []string{"12-provider-a", "13-provider-b"}
	abDynamic.DynamicOrder = true
	baDynamic := movie
	baDynamic.Order = []string{"13-provider-b", "12-provider-a"}
	baDynamic.DynamicOrder = true

	if cacheKey(abDynamic) != cacheKey(baDynamic) {
		t.Errorf("two permutations of one dynamic pool got different keys (%q vs %q)", cacheKey(abDynamic), cacheKey(baDynamic))
	}

	// A cap makes the sequence matter again: cap 1 keeps a different provider
	// depending on the order, so the permutations must not share.
	abCapped := abDynamic
	abCapped.Cap = 1
	baCapped := baDynamic
	baCapped.Cap = 1
	if cacheKey(abCapped) == cacheKey(baCapped) {
		t.Error("capped dynamic permutations share a key, so a cap-the-first answer would be served to a cap-the-second request")
	}
	if cacheKey(abCapped) == cacheKey(abDynamic) {
		t.Error("a capped dynamic request shares a key with an uncapped one")
	}

	// A non-dynamic request is an explicit sequence the caller ranked on
	// purpose; its permutations must stay apart (and apart from the dynamic
	// canonicalisation of the same pool).
	abStatic := movie
	abStatic.Order = []string{"12-provider-a", "13-provider-b"}
	baStatic := movie
	baStatic.Order = []string{"13-provider-b", "12-provider-a"}
	if cacheKey(abStatic) == cacheKey(baStatic) {
		t.Error("static permutations share a key, so a deliberate ranking can be served another ranking's answer")
	}
	if cacheKey(abDynamic) == cacheKey(abStatic) {
		t.Error("a dynamic request shares a key with a static ordering of the same pool")
	}
}

// TestSourcesSharesADynamicEntryAcrossPermutations is the wire-level half of
// the same rule: the cache, not just the key function, actually serves the
// second permutation. Counting sidecar hits is the only way to see a reused
// entry from outside the client.
func TestSourcesSharesADynamicEntryAcrossPermutations(t *testing.T) {
	srv, hits := streamsServer(t, http.StatusOK, happyBody)
	client := newTestClient(t, srv)
	dynamic := func(order []string, cap int) StreamRequest {
		return StreamRequest{TMDBID: 603, MediaType: "movie", Order: order, Cap: cap, DynamicOrder: true}
	}

	if _, err := client.Sources(context.Background(), dynamic([]string{"12-provider-a", "13-provider-b"}, 0)); err != nil {
		t.Fatalf("first dynamic Sources: %v", err)
	}
	if _, err := client.Sources(context.Background(), dynamic([]string{"13-provider-b", "12-provider-a"}, 0)); err != nil {
		t.Fatalf("second dynamic Sources: %v", err)
	}
	if got := hits.Load(); got != 1 {
		t.Errorf("%d HTTP requests after a permutation of the same dynamic pool, want 1", got)
	}

	// A capped dynamic scan is a different question, and so is a static ordering
	// of the same pool — each must pay for its own answer.
	if _, err := client.Sources(context.Background(), dynamic([]string{"13-provider-b", "12-provider-a"}, 1)); err != nil {
		t.Fatalf("capped dynamic Sources: %v", err)
	}
	if got := hits.Load(); got != 2 {
		t.Errorf("%d HTTP requests after a capped dynamic scan, want 2", got)
	}
	if _, err := client.Sources(context.Background(), StreamRequest{
		TMDBID: 603, MediaType: "movie", Order: []string{"12-provider-a", "13-provider-b"},
	}); err != nil {
		t.Fatalf("static Sources: %v", err)
	}
	if got := hits.Load(); got != 3 {
		t.Errorf("%d HTTP requests after a static ordering of the same pool, want 3", got)
	}
}

func TestDynamicCacheKeySharesQuarantinedExplorationPool(t *testing.T) {
	explore := StreamRequest{
		TMDBID:       603,
		MediaType:    "movie",
		Order:        []string{"good", "old_one"},
		Exclude:      []string{"dead"},
		DynamicOrder: true,
	}
	noExplore := StreamRequest{
		TMDBID:       603,
		MediaType:    "movie",
		Order:        []string{"good"},
		Exclude:      []string{"old_one", "dead"},
		DynamicOrder: true,
	}
	if got, want := cacheKey(explore), cacheKey(noExplore); got != want {
		t.Fatalf("dynamic cacheKey diverged across quarantine split: explore=%q noExplore=%q", got, want)
	}
	if got := resolveTargetProvider(noExplore.Order, noExplore.Exclude, idSegment("old_one")+":1080p:0123456789abcdef"); got != "old_one" {
		t.Fatalf("resolveTargetProvider missed excluded provider: got %q, want %q", got, "old_one")
	}
}

func TestResolveFreshnessWindowPreservesListingAndCollapsesConcurrentRefreshes(t *testing.T) {
	t.Run("refreshes past 15m window even though listing is fresh for 60m", func(t *testing.T) {
		srv, hits := streamsServer(t, http.StatusOK, happyBody)
		clock := newFakeClock()
		client := newTestClient(t, srv, WithClock(clock.Now))
		req := StreamRequest{TMDBID: 603, MediaType: "movie"}

		listing, err := client.Sources(context.Background(), req)
		if err != nil {
			t.Fatalf("Sources: %v", err)
		}
		clock.Advance(16 * time.Minute)
		resolved, err := client.Resolve(context.Background(), req, listing.Sources[0].ID)
		if err != nil || resolved.Format != FormatHLS || hits.Load() != 2 {
			t.Fatalf("Resolve at 16m: format=%q hits=%d err=%v", resolved.Format, hits.Load(), err)
		}
	})

	t.Run("failed Resolve refresh does not evict still-valid listing entry", func(t *testing.T) {
		var hits atomic.Int64
		var fail atomic.Bool
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			if fail.Load() {
				w.WriteHeader(http.StatusBadGateway)
				_, _ = w.Write([]byte(`{"error":"upstream down"}`))
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(happyBody))
		}))
		defer srv.Close()

		clock := newFakeClock()
		client := newTestClient(t, srv, WithClock(clock.Now))
		req := StreamRequest{TMDBID: 603, MediaType: "movie"}

		listing, err := client.Sources(context.Background(), req)
		if err != nil {
			t.Fatalf("Sources: %v", err)
		}
		clock.Advance(16 * time.Minute)
		fail.Store(true)
		if _, err := client.Resolve(context.Background(), req, listing.Sources[0].ID); err == nil {
			t.Fatal("Resolve over failing upstream succeeded")
		}
		afterFail := hits.Load()
		if _, err := client.Sources(context.Background(), req); err != nil {
			t.Fatalf("Sources after failed Resolve: %v", err)
		}
		if hits.Load() != afterFail {
			t.Errorf("freshness miss evicted listing entry: hits grew %d -> %d", afterFail, hits.Load())
		}
	})

	t.Run("concurrent Resolves share one refresh flight", func(t *testing.T) {
		var hits atomic.Int32
		var delay atomic.Bool
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			if delay.Load() {
				time.Sleep(40 * time.Millisecond)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(happyBody))
		}))
		t.Cleanup(srv.Close)

		clock := newFakeClock()
		client := newTestClient(t, srv, WithClock(clock.Now))
		req := StreamRequest{TMDBID: 603, MediaType: "movie"}

		listing, err := client.Sources(context.Background(), req)
		if err != nil {
			t.Fatalf("Sources: %v", err)
		}
		clock.Advance(16 * time.Minute)
		delay.Store(true)
		before := hits.Load()

		const callers = 4
		start := make(chan struct{})
		var wg sync.WaitGroup
		errs := make([]error, callers)
		for i := range callers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				_, errs[i] = client.Resolve(context.Background(), req, listing.Sources[0].ID)
			}()
		}
		close(start)
		wg.Wait()
		for i, err := range errs {
			if err != nil {
				t.Fatalf("Resolve %d: %v", i, err)
			}
		}
		if got := hits.Load() - before; got != 1 {
			t.Errorf("%d refreshes for %d concurrent resolves, want 1", got, callers)
		}
	})
}
