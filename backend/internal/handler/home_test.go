package handler

import (
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"geekmovievault/internal/catalog"
	"geekmovievault/internal/config"
)

// homeShelfItems returns the items of one shelves[] row, nil when the row is missing.
func homeShelfItems(t *testing.T, body map[string]any, key string) []map[string]any {
	t.Helper()
	for _, shelf := range mediaItemsOf(t, body["shelves"]) {
		if shelf["key"] == key {
			return mediaItemsOf(t, shelf["items"])
		}
	}
	return nil
}

// TestHomePayloadShape pins what the client reads: every list is an array and never
// null, and each shelf is sent once. The nine sections used to be repeated as top-level
// keys, which was nearly half of the response.
func TestHomePayloadShape(t *testing.T) {
	h, _ := newTestHandler(t)

	rec := doGet(h.Home, "/api/media/home")
	statusIs(t, rec, http.StatusOK)
	body := decodeMap(t, rec)

	want := []string{"addon_catalogs", "addon_shelves", "genres", "hero", "meta", "shelves"}
	if got := slices.Sorted(maps.Keys(body)); !slices.Equal(got, want) {
		t.Errorf("payload keys = %v, want %v", got, want)
	}
	for _, key := range []string{"genres", "shelves", "addon_shelves", "addon_catalogs"} {
		if _, ok := body[key].([]any); !ok {
			t.Errorf("%s = %T, want a non-null JSON array", key, body[key])
		}
	}
	meta, _ := body["meta"].(map[string]any)
	if meta["version"] != homeVersion {
		t.Errorf("meta.version = %v, want %q", meta["version"], homeVersion)
	}
	if _, err := time.Parse(time.RFC3339, fmt.Sprint(meta["generated_at"])); err != nil {
		t.Errorf("meta.generated_at = %v, want RFC3339: %v", meta["generated_at"], err)
	}
}

// TestHomeSecondRequestCostsNoUpstreamCall is the response-cache fix.
//
// The catalogue client has its own LRU, but the assembled home page still had to be
// rebuilt — and its nine rows re-mapped — on every load. Caching the assembled
// sections means a second visitor pays zero catalogue calls, which is what turns
// "9 calls per page view" into "9 calls per TTL".
func TestHomeSecondRequestCostsNoUpstreamCall(t *testing.T) {
	h, fake := newTestHandler(t)

	first := doGet(h.Home, "/api/media/home")
	statusIs(t, first, http.StatusOK)
	firstMeta := decodeMap(t, first)["meta"].(map[string]any)
	if firstMeta["cache_hit"] != false {
		t.Errorf("first request cache_hit = %v, want false", firstMeta["cache_hit"])
	}
	if calls, _ := firstMeta["upstream_calls"].(float64); calls == 0 {
		t.Error("first request made no catalogue calls")
	}
	afterFirst := fake.totalCalls()

	second := doGet(h.Home, "/api/media/home")
	statusIs(t, second, http.StatusOK)
	secondMeta := decodeMap(t, second)["meta"].(map[string]any)

	if secondMeta["cache_hit"] != true {
		t.Errorf("second request cache_hit = %v, want true", secondMeta["cache_hit"])
	}
	if calls, _ := secondMeta["upstream_calls"].(float64); calls != 0 {
		t.Errorf("second request upstream_calls = %v, want 0", secondMeta["upstream_calls"])
	}
	if got := fake.totalCalls(); got != afterFirst {
		t.Errorf("the catalogue fake saw %d new calls on the cached request", got-afterFirst)
	}

	// The payload must be identical, not merely cheap.
	if a, b := decodeMap(t, first)["shelves"], decodeMap(t, second)["shelves"]; !reflect.DeepEqual(a, b) {
		t.Error("the cached request answered different shelves")
	}
}

// TestHomeFetchesItsNineSectionsInParallel is the latency fix.
//
// The serial implementation issued the nine catalogue calls one after another. With
// a 200ms catalogue and six-way concurrency the whole page must come back in well
// under a second; serially it would be 1.8s.
//
// The threshold is deliberately loose (1.2s for a 400ms critical path) so this
// cannot flake on a loaded CI box while still failing loudly if the code goes
// back to sequential.
func TestHomeFetchesItsNineSectionsInParallel(t *testing.T) {
	h, fake := newTestHandler(t)
	fake.delay = 200 * time.Millisecond

	start := time.Now()
	rec := doGet(h.Home, "/api/media/home")
	elapsed := time.Since(start)

	statusIs(t, rec, http.StatusOK)
	if elapsed > 1200*time.Millisecond {
		t.Fatalf("home took %v; nine sequential 200ms calls would be 1.8s, so the sections are no longer fetched in parallel", elapsed)
	}
	t.Logf("home assembled in %v with 9 sections at 200ms each", elapsed)

	meta := decodeMap(t, rec)["meta"].(map[string]any)
	if meta["degraded"] != false {
		t.Errorf("degraded = %v, want false", meta["degraded"])
	}
	if failed, _ := meta["failed_sections"].([]any); len(failed) != 0 {
		t.Errorf("failed_sections = %v, want empty", failed)
	}
}

// TestHomeRespectsItsWallClockBudget is the "no 14 minute home page" guard.
//
// The old handler had no budget at all: a hung upstream consumed the full client
// timeout three times per section, serially. Whatever is missing at the deadline
// is reported in meta.failed_sections instead of extending the request.
func TestHomeRespectsItsWallClockBudget(t *testing.T) {
	h, fake := newTestHandler(t)
	fake.block = true

	start := time.Now()
	rec := doGet(h.Home, "/api/media/home")
	elapsed := time.Since(start)

	statusIs(t, rec, http.StatusOK)
	if elapsed > 9*time.Second {
		t.Fatalf("home took %v; the budget is %v and the request must return on time", elapsed, homeBudget)
	}
	t.Logf("home returned after %v with a fully hung catalogue", elapsed)

	meta := decodeMap(t, rec)["meta"].(map[string]any)
	if meta["degraded"] != true {
		t.Error("degraded = false even though every section failed")
	}
	failed, _ := meta["failed_sections"].([]any)
	if len(failed) == 0 {
		t.Fatal("failed_sections is empty; the client cannot tell the page is incomplete")
	}
	// Still an array, not null.
	if _, ok := decodeMap(t, rec)["shelves"].([]any); !ok {
		t.Error("shelves is not an array in a degraded response")
	}
}

// TestHomeReportsPartialFailuresInsteadOfFakingAnEmptyPage is the honesty fix.
//
// The old handler swallowed every upstream error with `_` and always answered
// 200, so a dead section looked exactly like "no new content" and the frontend
// rendered empty shelves with no hint that anything was wrong. Now the failing
// sections are named and the surviving ones are still delivered.
func TestHomeReportsPartialFailuresInsteadOfFakingAnEmptyPage(t *testing.T) {
	h, fake := newTestHandler(t)

	// The anime "latest" row and the crime shelf die; the other seven sections must
	// still be delivered. The shelf is selected by its genre id, not by call order:
	// the sections are fetched in parallel, so "the first Discover call" is a race.
	fake.latestFn = func(t catalog.MediaType, page int) (catalog.Page, error) {
		if t == catalog.TypeAnime {
			return catalog.Page{}, errors.New("catalogue is down")
		}
		return defaultPage(t, page), nil
	}
	fake.discoverFn = func(q catalog.DiscoverQuery) (catalog.Page, error) {
		if len(q.GenreIDs) == 1 && q.GenreIDs[0] == 80 { // crime
			return catalog.Page{}, errors.New("catalogue is down")
		}
		return defaultPage(q.MediaType, q.Page), nil
	}

	rec := doGet(h.Home, "/api/media/home")
	statusIs(t, rec, http.StatusOK)
	body := decodeMap(t, rec)

	meta := body["meta"].(map[string]any)
	if meta["degraded"] != true {
		t.Error("degraded = false although two sections failed")
	}
	failed, _ := meta["failed_sections"].([]any)
	if len(failed) != 2 {
		t.Fatalf("failed_sections = %v, want exactly 2", failed)
	}
	failedKeys := map[string]bool{}
	for _, f := range failed {
		failedKeys[f.(string)] = true
	}
	if !failedKeys[secLatestAnime] {
		t.Errorf("failed_sections = %v, want it to name %q", failed, secLatestAnime)
	}
	if !failedKeys[secCrimeMovies] {
		t.Errorf("failed_sections = %v, want it to name %q", failed, secCrimeMovies)
	}

	// The seven healthy sections must be populated, not empty.
	sections := h.home(t.Context()).current()
	populated := 0
	for _, items := range sections {
		if len(items) > 0 {
			populated++
		}
	}
	if populated != 7 {
		t.Errorf("%d of the 9 sections have items, want 7 (%v)", populated, failed)
	}
	for key := range failedKeys {
		if n := len(sections[key]); n != 0 {
			t.Errorf("failed section %q still has %d items", key, n)
		}
	}
}

// TestHomeCachesSectionsIndependently keeps a stale "new episodes" row from
// throwing away the 30-minute genre shelves: TTLs are per section, so refreshing
// one row costs one catalogue call, not nine.
func TestHomeCachesSectionsIndependently(t *testing.T) {
	h, fake := newTestHandler(t)

	statusIs(t, doGet(h.Home, "/api/media/home"), http.StatusOK)
	if fake.countFor("LatestEpisodes") != 1 {
		t.Fatalf("episodes fetched %d times", fake.countFor("LatestEpisodes"))
	}

	// Expire only the episode section: h.home(t.Context()) takes homeMu, the section map is
	// guarded by homeCache.mu — taking homeMu again here would deadlock.
	hc := h.home(t.Context())
	hc.mu.Lock()
	hc.sections[secLatestEpisodes].fetchedAt = time.Now().Add(-1 * time.Hour)
	hc.sections[secLatestEpisodes].ttl = 3 * time.Minute
	hc.mu.Unlock()

	before := fake.totalCalls()
	release := make(chan struct{})
	fake.latestEpsFn = func(int) ([]catalog.MediaItem, error) { <-release; return nil, errors.New("temporary") }
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- doGet(h.Home, "/api/media/home") }()
	select {
	case rec := <-done:
		statusIs(t, rec, http.StatusOK)
		if len(homeShelfItems(t, decodeMap(t, rec), "new_episodes")) == 0 {
			t.Error("stale section missing")
		}
	case <-time.After(time.Second):
		close(release)
		t.Fatal("stale read blocked on refresh")
	}
	waitFor(t, func() bool { return fake.countFor("LatestEpisodes") == 2 })
	statusIs(t, doGet(h.Home, "/api/media/home"), 200)
	close(release)
	waitFor(t, func() bool {
		hc.mu.Lock()
		defer hc.mu.Unlock()
		return len(hc.failed) == 1 && hc.failed[0] == secLatestEpisodes
	})
	if fake.countFor("LatestEpisodes") != 2 {
		t.Errorf("episodes refetched %d times, want 2 (only the stale section)", fake.countFor("LatestEpisodes"))
	}
	// The three "latest" rows were fetched three times in total and must not grow.
	latestSections := 0
	for _, key := range []string{secLatestMovies, secLatestSeries, secLatestAnime} {
		if _, ok := hc.current()[key]; ok {
			latestSections++
		}
	}
	if latestSections != 3 {
		t.Errorf("%d of the three latest rows survived the refresh", latestSections)
	}
	if added := fake.totalCalls() - before; added != 1 {
		t.Errorf("%d catalogue calls were made to refresh one row, want 1", added)
	}
}

// TestHomeCacheIsInvalidatedWhenTheCategorySetChanges keeps the payload coherent.
// The cache key embeds a fingerprint of the genre dictionary, so a category whose
// catalogue id changed (which changes what its shelf contains) cannot be served
// from a cache built with the old mapping.
//
// The repointing happens in the CATALOGUE, not in the genres table: the table
// supplies labels, icons and the enabled flag, while the ids always come from
// TMDB (see loadGenres — a hand-edited id is how a browse silently filters to an
// empty page). So the fixture swaps what Catalog.Genres returns.
func TestHomeCacheIsInvalidatedWhenTheCategorySetChanges(t *testing.T) {
	h, fake := newTestHandler(t)

	statusIs(t, doGet(h.Home, "/api/media/home"), http.StatusOK)
	before := fake.totalCalls()
	if before == 0 {
		t.Fatal("the first request made no catalogue calls")
	}

	// TMDB renumbers crime from 80 to 9999.
	fake.mu.Lock()
	fake.genresFn = func() ([]catalog.Genre, error) {
		defs := defaultCatalogGenres()
		for i := range defs {
			if defs[i].Key == "crime" {
				defs[i].MovieID = 9999
			}
		}
		return defs, nil
	}
	fake.mu.Unlock()
	h.genreMu.Lock()
	h.genreSnap = nil // drop the 60s snapshot so the new mapping is read
	h.genreMu.Unlock()

	statusIs(t, doGet(h.Home, "/api/media/home"), http.StatusOK)
	if fake.totalCalls() == before {
		t.Error("changing a category's catalogue id did not invalidate the home cache; the response would mix shelves from two different mappings")
	}

	sawNewID := false
	for _, q := range fake.discoverQueries {
		if len(q.GenreIDs) == 1 && q.GenreIDs[0] == 9999 {
			sawNewID = true
		}
	}
	if !sawNewID {
		t.Errorf("the crime shelf was not re-fetched with the new id (discover genre ids seen: %v)",
			discoverGenreIDs(fake))
	}

	// And the *next* request is free again: the rebuild repopulated the cache for
	// the new version rather than invalidating it on every call.
	afterRebuild := fake.totalCalls()
	statusIs(t, doGet(h.Home, "/api/media/home"), http.StatusOK)
	if got := fake.totalCalls() - afterRebuild; got != 0 {
		t.Errorf("%d catalogue calls on a request after the rebuild, want 0", got)
	}
}

// discoverGenreIDs flattens the recorded genre ids, for failure messages.
func discoverGenreIDs(fake *fakeCatalog) [][]int {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	out := make([][]int, 0, len(fake.discoverQueries))
	for _, q := range fake.discoverQueries {
		out = append(out, q.GenreIDs)
	}
	return out
}

// TestHomeShipsEveryGenreShelfThatHasItems is the regression test for a silent
// home page.
//
// The genre rows are keyed twice: the dictionary key ("action") the UI filters and
// pages by, and the cache key its items are stored under ("action_movies"). Reading
// the items with the dictionary key yields nil, and because an empty row is dropped
// from shelves[] the page simply had no genre rows — with a 200 and no failed
// section to point at. Nothing else in the suite noticed, because the legacy
// action_movies key was still populated and every other test looked at that.
func TestHomeShipsEveryGenreShelfThatHasItems(t *testing.T) {
	h, fake := newTestHandler(t)
	// Every discover answers with one row, so every genre shelf has items and none
	// may be dropped.
	fake.discoverFn = func(q catalog.DiscoverQuery) (catalog.Page, error) {
		return catalog.Page{
			Items: []catalog.MediaItem{{
				ID:    catalog.ID{Type: q.MediaType, TMDBID: 900}.String(),
				Title: "Dizi", Type: q.MediaType, Poster: "/p.jpg",
			}},
			Pagination: catalog.PaginationInfo{Page: 1, PerPage: 20, Total: 1, Exact: true},
		}, nil
	}

	rec := doGet(h.Home, "/api/media/home")
	statusIs(t, rec, http.StatusOK)

	byKey := map[string]map[string]any{}
	for _, s := range mediaItemsOf(t, decodeMap(t, rec)["shelves"]) {
		key, _ := s["key"].(string)
		byKey[key] = s
	}

	for _, genre := range []string{"action", "crime", "mystery", "animation", "korean"} {
		shelf, ok := byKey[genre]
		if !ok {
			t.Errorf("the %q shelf is missing from shelves[] although its section has items", genre)
			continue
		}
		if items, _ := shelf["items"].([]any); len(items) == 0 {
			t.Errorf("the %q shelf shipped no items", genre)
		}
		if shelf["genre_key"] != genre {
			t.Errorf("%q shelf genre_key = %v, want %q: the UI pages it through /genre/{key}",
				genre, shelf["genre_key"], genre)
		}
	}
}

// TestHomeMenuReflectsDisabledCategories separates the two concerns: `enabled`
// governs the *menu* only. The korean shelf is a documented legacy key and is
// always fetched, so a hidden category still costs one catalogue call.
func TestHomeMenuReflectsDisabledCategories(t *testing.T) {
	h, _ := newTestHandler(t)

	if _, err := h.DB.Exec("UPDATE genres SET enabled = 0 WHERE key = 'action'"); err != nil {
		t.Fatalf("disable action: %v", err)
	}
	h.genreMu.Lock()
	h.genreSnap = nil
	h.genreMu.Unlock()

	rec := doGet(h.Home, "/api/media/home")
	statusIs(t, rec, http.StatusOK)
	body := decodeMap(t, rec)

	for _, g := range mediaItemsOf(t, body["genres"]) {
		if g["key"] == "action" {
			t.Error("a disabled category is still offered in the home menu")
		}
	}
	if len(homeShelfItems(t, body, "action")) == 0 {
		t.Error("the action shelf is gone; the menu flag must only affect the menu")
	}
}

// TestHomeDropsEmptyShelvesFromTheDynamicRowList keeps the UI clean: a row with no
// items is dead weight.
func TestHomeDropsEmptyShelvesFromTheDynamicRowList(t *testing.T) {
	h, fake := newTestHandler(t)
	fake.latestEpsFn = func(limit int) ([]catalog.MediaItem, error) {
		return []catalog.MediaItem{}, nil
	}

	rec := doGet(h.Home, "/api/media/home")
	statusIs(t, rec, http.StatusOK)
	body := decodeMap(t, rec)

	shelves := mediaItemsOf(t, body["shelves"])
	for _, s := range shelves {
		items, _ := s["items"].([]any)
		if len(items) == 0 {
			t.Errorf("shelf %v has no items; it should have been dropped from shelves[]", s["key"])
		}
		if s["title"] == "" {
			t.Errorf("shelf %v has no Turkish title", s["key"])
		}
	}
}

// TestHomeDerivesHeroAndTopRatedWithoutExtraUpstreamCalls keeps the derived rows
// free: hero and top_rated are computed from the sections already fetched, so
// adding two visible rows must not add two catalogue calls.
func TestHomeDerivesHeroAndTopRatedWithoutExtraUpstreamCalls(t *testing.T) {
	h, fake := newTestHandler(t)
	fake.latestFn = func(t catalog.MediaType, page int) (catalog.Page, error) {
		var items []catalog.MediaItem
		switch t {
		case catalog.TypeMovie:
			items = []catalog.MediaItem{
				heroItem(1, "movie", "Yüksek Puanlı", 9.1),
				heroItem(2, "movie", "Düşük Puanlı", 3.2),
			}
		case catalog.TypeSerie:
			items = []catalog.MediaItem{heroItem(3, "serie", "Orta Puanlı", 7.0)}
		default:
			items = []catalog.MediaItem{}
		}
		return catalog.Page{
			Items:      items,
			Pagination: catalog.PaginationInfo{Total: len(items), Page: 1, PerPage: 20, TotalPage: 1, Exact: true},
		}, nil
	}
	fake.discoverFn = func(q catalog.DiscoverQuery) (catalog.Page, error) {
		return catalog.Page{
			Items:      []catalog.MediaItem{},
			Pagination: catalog.PaginationInfo{Page: 1, PerPage: 20, Exact: true},
		}, nil
	}
	fake.latestEpsFn = func(limit int) ([]catalog.MediaItem, error) { return []catalog.MediaItem{}, nil }

	rec := doGet(h.Home, "/api/media/home")
	statusIs(t, rec, http.StatusOK)
	body := decodeMap(t, rec)

	// Exactly the nine sections, no extra calls for the derived rows. The genre
	// dictionary read is not a section: it is the shared, day-cached lookup the
	// genre shelves resolve their ids from.
	sections := fake.totalCalls() - fake.countFor("Genres")
	if sections != 9 {
		t.Errorf("section calls = %d, want exactly 9 (one per section)", sections)
	}

	top := homeShelfItems(t, body, "top_rated")
	if len(top) < 2 {
		t.Fatalf("top_rated has %d items, want the union of the sections", len(top))
	}
	for i := 1; i < len(top); i++ {
		prev, _ := top[i-1]["vote_average"].(float64)
		cur, _ := top[i]["vote_average"].(float64)
		if cur > prev {
			t.Errorf("top_rated is not sorted by rating: %v then %v", prev, cur)
		}
	}

	hero, ok := body["hero"].(map[string]any)
	if !ok {
		t.Fatalf("hero = %#v, want an object; the banner row would be missing", body["hero"])
	}
	if hero["badge"] == "" {
		t.Error("hero has no badge")
	}
	item, ok := hero["item"].(map[string]any)
	if !ok {
		t.Fatalf("hero.item = %#v", hero["item"])
	}
	if item["title"] != "Yüksek Puanlı" {
		t.Errorf("hero picked %v, want the highest rated title with a backdrop", item["title"])
	}
	if hero["backdrop"] == "" {
		t.Error("hero has no backdrop to render")
	}
}

// An anime is TMDB TV data, so a series section can list it as "serie" while the
// anime section lists it as "anime". It is one title: the shelf shows it once, as
// the anime the rest of the app links to, and stays full.
func TestHomeTopRatedListsAnAnimeOnce(t *testing.T) {
	h, _ := newTestHandler(t)
	series := []catalog.MediaItem{
		heroItem(1, "serie", "Sample Saga", 9.5),
		heroItem(2, "serie", "Sample Saga", 9.0), // same name, different title
	}
	movies := []catalog.MediaItem{heroItem(1, "movie", "Sample Saga", 8.9)} // same number, a film
	for i := 0; i < homeTopRatedLimit; i++ {
		movies = append(movies, heroItem(100+i, "movie", "Filler", 5))
	}

	top := h.deriveTopRated(map[string][]catalog.MediaItem{
		secLatestMovies: movies,
		secLatestSeries: series,
		secLatestAnime:  {heroItem(1, "anime", "Sample Saga", 9.5)},
	})

	if len(top) != homeTopRatedLimit {
		t.Fatalf("top_rated has %d items, want %d", len(top), homeTopRatedLimit)
	}
	var ids []string
	for _, it := range top[:3] {
		ids = append(ids, it.ID)
	}
	want := []string{"tmdb:anime:1", "tmdb:serie:2", "tmdb:movie:1"}
	if !slices.Equal(ids, want) {
		t.Errorf("top ids = %v, want %v", ids, want)
	}
}

// heroItem builds one catalogue item with a backdrop, for the hero/top-rated
// fixtures.
func heroItem(tmdbID int, mediaType, title string, vote float64) catalog.MediaItem {
	return catalog.MediaItem{
		ID:          catalog.ID{Type: catalog.MediaType(mediaType), TMDBID: tmdbID}.String(),
		Title:       title,
		Type:        catalog.MediaType(mediaType),
		Year:        "2024",
		Backdrop:    "https://image.tmdb.org/t/p/w1280/b.jpg",
		Poster:      "https://image.tmdb.org/t/p/w500/p.jpg",
		VoteAverage: vote,
	}
}

// TestHomeHeroIsNullWhenNothingHasABackdrop documents the honest degradation: no
// backdrop means no banner, rather than a broken image.
func TestHomeHeroIsNullWhenNothingHasABackdrop(t *testing.T) {
	h, fake := newTestHandler(t)
	noBackdrop := func(t catalog.MediaType, page int) (catalog.Page, error) {
		items := []catalog.MediaItem{{
			ID:          catalog.ID{Type: t, TMDBID: 1}.String(),
			Title:       "Backdropsiz",
			Type:        t,
			VoteAverage: 9.0,
		}}
		return catalog.Page{
			Items:      items,
			Pagination: catalog.PaginationInfo{Total: 1, Page: 1, PerPage: 20, TotalPage: 1, Exact: true},
		}, nil
	}
	fake.latestFn = noBackdrop
	fake.discoverFn = func(q catalog.DiscoverQuery) (catalog.Page, error) {
		p, err := noBackdrop(q.MediaType, q.Page)
		return p, err
	}
	fake.latestEpsFn = func(limit int) ([]catalog.MediaItem, error) {
		return []catalog.MediaItem{{
			ID:   catalog.ID{Type: catalog.TypeSerie, TMDBID: 9}.String(),
			Type: catalog.TypeSerie,
		}}, nil
	}

	rec := doGet(h.Home, "/api/media/home")
	statusIs(t, rec, http.StatusOK)
	body := decodeMap(t, rec)
	if body["hero"] != nil {
		t.Errorf("hero = %#v, want null when no item has a backdrop", body["hero"])
	}
}

// TestHomeUpstreamCallsCountsRealRequests: an English fallback or the episode
// fan-out is a request TMDB receives, and upstream_calls has to say so. The real
// client, because the fake makes no requests to count.
func TestHomeUpstreamCallsCountsRealRequests(t *testing.T) {
	var requests, english atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/genre/") {
			_, _ = w.Write([]byte(`{"genres":[]}`)) // the dictionary is not a section
			return
		}
		requests.Add(1)
		if r.URL.Query().Get("language") == "en-US" {
			english.Add(1)
		}
		_, _ = w.Write([]byte(`{"results":[{"id":1,"title":"今天","name":"今天"}]}`))
	}))
	t.Cleanup(srv.Close)
	client, err := catalog.NewClient(&config.Config{TMDBReadToken: "t"}, catalog.WithBaseURL(srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	h, _ := newTestHandler(t)
	h.Catalog = client

	meta := decodeMap(t, doGet(h.Home, "/api/media/home"))["meta"].(map[string]any)
	if english.Load() == 0 {
		t.Fatal("the fixture triggered no English fallback")
	}
	if got, want := meta["upstream_calls"], float64(requests.Load()); got != want {
		t.Errorf("upstream_calls = %v, TMDB received %v", got, want)
	}
}

// TestDeriveHeroPrefersACredibleReadableTitle is the report's case: a handful of
// votes at 8.6 and an untranslated title beat everything else for the banner. The
// criteria are preferences: whatever is left when nothing meets them still wins.
func TestDeriveHeroPrefersACredibleReadableTitle(t *testing.T) {
	full := func(id int, title string, vote float64, votes int) catalog.MediaItem {
		it := heroItem(id, "serie", title, vote)
		it.Overview, it.VoteCount = "Özet.", votes
		return it
	}
	noOverview := full(6, "Özetsiz", 9.9, 9000)
	noOverview.Overview = ""
	noBackdrop := full(7, "Görselsiz", 9.9, 9000)
	noBackdrop.Backdrop = ""

	cases := []struct {
		name     string
		sections map[string][]catalog.MediaItem
		want     string
	}{
		{"few votes lose to many", map[string][]catalog.MediaItem{
			secLatestSeries: {full(1, "Az Oylu", 8.6, 12), full(2, "Çok Oylu", 7.9, 900)}}, "Çok Oylu"},
		{"the rating is weighted above the minimum too", map[string][]catalog.MediaItem{
			secLatestMovies: {full(1, "Yeni", 8.4, 60), full(2, "Bilinen", 8.2, 5000)}}, "Bilinen"},
		{"another script loses", map[string][]catalog.MediaItem{
			secLatestSeries: {full(1, "今天是太阳雨", 9.0, 900), full(2, "Yedi", 7.0, 80)}}, "Yedi"},
		{"no overview or backdrop loses", map[string][]catalog.MediaItem{
			secLatestMovies: {noOverview, noBackdrop, full(2, "Tam", 6.0, 20)}}, "Tam"},
		{"fresh beats a classic from another shelf", map[string][]catalog.MediaItem{
			secLatestMovies: {full(1, "Yeni", 7.0, 15)}, secCrimeMovies: {full(2, "Klasik", 8.7, 28000)}}, "Yeni"},
		{"another shelf steps in", map[string][]catalog.MediaItem{
			secLatestMovies: {noBackdrop, noOverview}, secCrimeMovies: {full(2, "Klasik", 8.7, 28000)}}, "Klasik"},
		{"unknown vote counts compare by rating", map[string][]catalog.MediaItem{
			secLatestMovies: {full(1, "Düşük", 5.0, 0), full(2, "Yüksek", 8.0, 0)}}, "Yüksek"},
		{"nothing qualifies", map[string][]catalog.MediaItem{
			secLatestSeries: {heroItem(1, "serie", "今天是太阳雨", 8.6)}}, "今天是太阳雨"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			hero, ok := (&Handler{}).deriveHero(t.Context(), tc.sections).(HeroOut)
			if !ok {
				t.Fatal("no hero although a candidate has a backdrop")
			}
			if hero.Item.Title != tc.want {
				t.Errorf("hero = %q, want %q", hero.Item.Title, tc.want)
			}
		})
	}
}

func TestHomeBootWarmSharesColdLoad(t *testing.T) {
	h, fake := newTestHandler(t)
	h.Config = &config.Config{TMDBAPIKey: "test"}
	h.WarmHome()
	waitFor(t, func() bool { return len(h.home(t.Context()).current()) == len(homeSectionDefs(h)) })
	before := fake.totalCalls()
	statusIs(t, doGet(h.Home, "/api/media/home"), http.StatusOK)
	if before == 0 || fake.totalCalls() != before {
		t.Fatal("boot cache was not reused")
	}
}

// A request served from memory must not write: every home view used to upsert the same 24
// rows, and SQLite has one writer.
func TestHomeSeedsTheMediaCacheOnlyWhenSectionsRefresh(t *testing.T) {
	h, spy := newSpyHandler(t, nil)
	statusIs(t, doGet(h.Home, "/api/media/home"), http.StatusOK)
	drainCacheWrites(t, h)
	if spy.count("INSERT INTO media_cache") == 0 {
		t.Fatal("the cold load did not seed the media cache")
	}
	spy.reset()
	for range 3 {
		statusIs(t, doGet(h.Home, "/api/media/home"), http.StatusOK)
	}
	drainCacheWrites(t, h)
	if n := spy.count("INSERT INTO media_cache"); n != 0 {
		t.Errorf("three cached requests wrote %d rows, want 0", n)
	}
}
