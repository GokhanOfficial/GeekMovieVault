package handler

// This file is the test double for the two dependencies the handlers code
// against: catalog.Catalog and provider.Sources.
//
// Both are interfaces (declared in their own packages, next to the
// implementation) precisely so the handler tests never touch the network. The
// fakes record every call and can inject an error per method, which is what lets
// the budget, degradation and partial-result tests stay fast and deterministic
// while still asserting that a specific upstream call was or was not made.
//
// The defaults build realistic catalogue data: a Page of plausible titles, a
// Detail with seasons and cast, a SourcesResult with one HLS and one MP4
// candidate. A test overrides only the piece it is about.

import (
	"context"
	"fmt"
	"sync"
	"time"

	"geekmovievault/internal/catalog"
	"geekmovievault/internal/provider"
)

// ---------------------------------------------------------------------------
// catalog.Catalog fake
// ---------------------------------------------------------------------------

// fakeCatalog implements catalog.Catalog.
type fakeCatalog struct {
	mu    sync.Mutex
	calls map[string]int

	// delay is applied to every call.
	delay time.Duration
	// block makes every call wait for the context to be done, which is how the
	// budget tests drive a hung catalogue.
	block bool

	// err injects a failure per method name.
	err func(method string) error

	// Per-method hooks. A nil hook means "use the default builder".
	latestFn      func(t catalog.MediaType, page int) (catalog.Page, error)
	searchFn      func(query string, t catalog.MediaType, page int) (catalog.Page, error)
	searchMultiFn func(query string, page int) (catalog.Page, error)
	discoverFn    func(q catalog.DiscoverQuery) (catalog.Page, error)
	detailFn      func(ctx context.Context, id catalog.ID) (catalog.Detail, error)
	similarFn     func(id catalog.ID, page int) (catalog.Page, error)
	genresFn      func() ([]catalog.Genre, error)
	// findFn answers /find. The default is "TMDB knows no such id", which is what a
	// test asserting the resolve did NOT call upstream asserts on instead.
	findFn      func(source, externalID string) ([]catalog.ID, error)
	latestEpsFn func(limit int) ([]catalog.MediaItem, error)
	// discoverQueries records every DiscoverQuery, in order.
	discoverQueries []catalog.DiscoverQuery
	// details records every Detail id requested, in order.
	details []catalog.ID
	// searches records "query|type|page".
	searches []string
}

func newFakeCatalog() *fakeCatalog {
	return &fakeCatalog{calls: make(map[string]int)}
}

// record counts a call and applies the delay/block behaviour.
func (f *fakeCatalog) record(ctx context.Context, method string) error {
	f.mu.Lock()
	if f.calls == nil {
		f.calls = make(map[string]int)
	}
	f.calls[method]++
	delay, block, errFn := f.delay, f.block, f.err
	f.mu.Unlock()

	if delay > 0 {
		select {
		case <-time.After(delay):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if block {
		<-ctx.Done()
		return ctx.Err()
	}
	if errFn != nil {
		return errFn(method)
	}
	return nil
}

// countFor reads a call counter under the lock.
func (f *fakeCatalog) countFor(method string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[method]
}

// totalCalls sums every counter.
func (f *fakeCatalog) totalCalls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		n += c
	}
	return n
}

func (f *fakeCatalog) Latest(ctx context.Context, t catalog.MediaType, page int) (catalog.Page, error) {
	if err := f.record(ctx, "Latest"); err != nil {
		return catalog.Page{}, err
	}
	if f.latestFn != nil {
		return f.latestFn(t, page)
	}
	return defaultPage(t, page), nil
}

func (f *fakeCatalog) Search(ctx context.Context, query string, t catalog.MediaType, page int) (catalog.Page, error) {
	f.mu.Lock()
	f.searches = append(f.searches, fmt.Sprintf("%s|%s|%d", query, t, page))
	f.mu.Unlock()
	if err := f.record(ctx, "Search"); err != nil {
		return catalog.Page{}, err
	}
	if f.searchFn != nil {
		return f.searchFn(query, t, page)
	}
	return defaultPage(t, page), nil
}

func (f *fakeCatalog) SearchMulti(ctx context.Context, query string, page int) (catalog.Page, error) {
	f.mu.Lock()
	f.searches = append(f.searches, fmt.Sprintf("%s|multi|%d", query, page))
	f.mu.Unlock()
	if err := f.record(ctx, "SearchMulti"); err != nil {
		return catalog.Page{}, err
	}
	if f.searchMultiFn != nil {
		return f.searchMultiFn(query, page)
	}
	// Interleaved, like the real client, and not exact for the same reason.
	items := make([]catalog.MediaItem, 0, 6)
	for i := 0; i < 3; i++ {
		items = append(items, catalog.MediaItem{
			ID:    catalog.ID{Type: catalog.TypeMovie, TMDBID: 100 + i}.String(),
			Title: fmt.Sprintf("Film %d", i+1), Type: catalog.TypeMovie, Year: "2025",
			VoteAverage: 6.5,
		})
		items = append(items, catalog.MediaItem{
			ID:    catalog.ID{Type: catalog.TypeSerie, TMDBID: 200 + i}.String(),
			Title: fmt.Sprintf("Dizi %d", i+1), Type: catalog.TypeSerie, Year: "2025",
			VoteAverage: 7.5,
		})
	}
	return catalog.Page{
		Items: items,
		Pagination: catalog.PaginationInfo{
			Total: 120, Page: page, PerPage: 20, LastPage: 6, TotalPage: 6, Exact: false,
		},
	}, nil
}

func (f *fakeCatalog) Discover(ctx context.Context, q catalog.DiscoverQuery) (catalog.Page, error) {
	f.mu.Lock()
	f.discoverQueries = append(f.discoverQueries, q)
	f.mu.Unlock()
	if err := f.record(ctx, "Discover"); err != nil {
		return catalog.Page{}, err
	}
	if f.discoverFn != nil {
		return f.discoverFn(q)
	}
	return defaultPage(q.MediaType, q.Page), nil
}

func (f *fakeCatalog) Detail(ctx context.Context, id catalog.ID) (catalog.Detail, error) {
	f.mu.Lock()
	f.details = append(f.details, id)
	f.mu.Unlock()
	if err := f.record(ctx, "Detail"); err != nil {
		return catalog.Detail{}, err
	}
	if f.detailFn != nil {
		return f.detailFn(ctx, id)
	}
	return defaultDetail(id), nil
}

func (f *fakeCatalog) Similar(ctx context.Context, id catalog.ID, page int) (catalog.Page, error) {
	if err := f.record(ctx, "Similar"); err != nil {
		return catalog.Page{}, err
	}
	if f.similarFn != nil {
		return f.similarFn(id, page)
	}
	return defaultPage(id.Type, page), nil
}

func (f *fakeCatalog) Genres(ctx context.Context) ([]catalog.Genre, error) {
	if err := f.record(ctx, "Genres"); err != nil {
		return nil, err
	}
	if f.genresFn != nil {
		return f.genresFn()
	}
	return defaultCatalogGenres(), nil
}

func (f *fakeCatalog) LatestEpisodes(ctx context.Context, limit int) ([]catalog.MediaItem, error) {
	if err := f.record(ctx, "LatestEpisodes"); err != nil {
		return nil, err
	}
	if f.latestEpsFn != nil {
		return f.latestEpsFn(limit)
	}
	items := make([]catalog.MediaItem, 0, limit)
	for i := 0; i < limit; i++ {
		items = append(items, catalog.MediaItem{
			ID:            catalog.ID{Type: catalog.TypeSerie, TMDBID: 2000 + i}.String(),
			Title:         fmt.Sprintf("Dizi %d", i+1),
			Type:          catalog.TypeSerie,
			Year:          "2026",
			Poster:        "https://image.tmdb.org/t/p/w500/p.jpg",
			Backdrop:      "https://image.tmdb.org/t/p/w1280/b.jpg",
			VoteAverage:   7.5,
			EpisodeName:   fmt.Sprintf("Bölüm %d", i+1),
			EpisodeNumber: i + 1,
			SeasonNumber:  new(1),
		})
	}
	return items, nil
}

// defaultPage builds a page of n plausible items of the given kind.
func defaultPage(t catalog.MediaType, page int) catalog.Page {
	if !t.Valid() {
		t = catalog.TypeMovie
	}
	if page <= 0 {
		page = 1
	}
	items := make([]catalog.MediaItem, 0, 3)
	for i := 0; i < 3; i++ {
		id := catalog.ID{Type: t, TMDBID: 100 + i}.String()
		items = append(items, catalog.MediaItem{
			ID:            id,
			Title:         fmt.Sprintf("Başlık %d-%d", page, i+1),
			Type:          t,
			Year:          "2025",
			Poster:        "https://image.tmdb.org/t/p/w500/p.jpg",
			Backdrop:      "https://image.tmdb.org/t/p/w1280/b.jpg",
			Overview:      "Özet",
			VoteAverage:   6.5 + float64(i)/10,
			ReleaseDate:   "2025-01-01",
			OriginalTitle: fmt.Sprintf("Title %d", i+1),
			GenreIDs:      []int{28},
			Genres:        []catalog.GenreRef{{Key: "action", LabelTR: "Aksiyon"}},
		})
	}
	return catalog.Page{
		Items: items,
		Pagination: catalog.PaginationInfo{
			Total:     120,
			Page:      page,
			PerPage:   20,
			LastPage:  6,
			TotalPage: 6,
			Exact:     true,
		},
	}
}

// defaultDetail builds a detail document of the given kind.
func defaultDetail(id catalog.ID) catalog.Detail {
	d := catalog.Detail{
		MediaItem: catalog.MediaItem{
			ID:            id.String(),
			Title:         "Detaylı Başlık",
			Type:          id.Type,
			Year:          "2024",
			Poster:        "https://image.tmdb.org/t/p/w500/p.jpg",
			Backdrop:      "https://image.tmdb.org/t/p/w1280/b.jpg",
			Overview:      "Uzun özet",
			VoteAverage:   8.1,
			ReleaseDate:   "2024-03-01",
			OriginalTitle: "Detailed Title",
			GenreIDs:      []int{28},
			Genres:        []catalog.GenreRef{{Key: "action", LabelTR: "Aksiyon"}},
			Runtime:       120,
		},
		Tagline: "Slogan",
		Status:  "Released",
		Seasons: []catalog.Season{},
		Cast:    []catalog.Person{{ID: 1, Name: "Oyuncu", Character: "Rol", Profile: "https://image.tmdb.org/t/p/w185/p.jpg"}},
		Crew:    []catalog.Person{{ID: 2, Name: "Yönetmen", Job: "Director", Department: "Directing"}},
	}
	if id.Type.TMDBPath() == "tv" {
		d.Seasons = []catalog.Season{{
			Number: 1,
			Name:   "1. Sezon",
			Episodes: []catalog.Episode{{
				Number:   1,
				Name:     "Pilot",
				Overview: "İlk bölüm",
				Still:    "https://image.tmdb.org/t/p/w300/s.jpg",
				AirDate:  "2024-03-01",
				Runtime:  45,
			}},
		}}
		d.Runtime = 45
	}
	return d
}

// defaultCatalogGenres is the dictionary Genres() returns: every key the
// project filters on, with TMDB's two id spaces.
func defaultCatalogGenres() []catalog.Genre {
	return []catalog.Genre{
		{Key: "action", LabelTR: "Aksiyon", MovieID: 28, TVID: 10759},
		{Key: "comedy", LabelTR: "Komedi", MovieID: 35, TVID: 35},
		{Key: "crime", LabelTR: "Suç", MovieID: 80, TVID: 80},
		{Key: "mystery", LabelTR: "Gizem", MovieID: 9648, TVID: 9648},
		{Key: "animation", LabelTR: "Animasyon", MovieID: 16, TVID: 16},
	}
}

// ---------------------------------------------------------------------------
// provider.Sources fake
// ---------------------------------------------------------------------------

// fakeSources implements provider.Sources.
type fakeSources struct {
	mu    sync.Mutex
	calls []provider.StreamRequest
	// resolveCalls records the ids Resolve was asked for, in order.
	resolveCalls []string
	// resolveReqs records the full requests, because Order is part of the cache key
	// and a play that ranked the pool differently from the listing would miss the
	// entry it was trying to read.
	resolveReqs []provider.StreamRequest

	// delay is applied to every call.
	delay time.Duration
	// block makes every call wait for the context to be done.
	block bool

	// sourcesErr / resolveErr are the injected errors.
	sourcesErr error
	resolveErr error

	// result overrides the default SourcesResult.
	result *provider.SourcesResult
	// candidate is what Resolve returns by default.
	candidate provider.Candidate

	// script overrides what StreamsStream replays.
	script *streamScript
	// cached is what CachedSources serves, when set.
	cached *provider.SourcesResult
	// refuseStore makes StoreStreamResult report that it kept nothing, standing in for
	// the real client's truncated rule (which a fake cannot see: `truncated` is
	// unexported and set by the decoder).
	refuseStore bool
	// serveStored makes CachedSources answer from the LAST stored stream, which is
	// what the real client does. Without it a test can only exercise the cache-hit
	// branch by priming `cached`, i.e. by assuming what the cache would say; with it
	// the two halves are chained, and a run that never wrote its answer is visible
	// as a second fan-out.
	serveStored bool
	// stored records every StoreStreamResult call.
	stored []provider.StreamsResult
}

func newFakeSources() *fakeSources {
	return &fakeSources{
		candidate: provider.Candidate{
			Provider: "stub",
			URL:      "https://cdn.example/play.m3u8",
			Headers:  map[string]string{"Referer": "https://cdn.example/"},
			Quality:  "1080p",
			Format:   provider.FormatHLS,
			Lang:     "tr",
		},
	}
}

func (f *fakeSources) wait(ctx context.Context) error {
	f.mu.Lock()
	delay, block := f.delay, f.block
	f.mu.Unlock()
	if delay > 0 {
		select {
		case <-time.After(delay):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if block {
		<-ctx.Done()
		return ctx.Err()
	}
	return nil
}

func (f *fakeSources) Sources(ctx context.Context, req provider.StreamRequest) (provider.SourcesResult, error) {
	f.mu.Lock()
	f.calls = append(f.calls, req)
	result, err := f.result, f.sourcesErr
	f.mu.Unlock()

	if werr := f.wait(ctx); werr != nil {
		return provider.SourcesResult{}, werr
	}
	if err != nil {
		return provider.SourcesResult{}, err
	}
	if result != nil {
		return *result, nil
	}
	return provider.SourcesResult{
		Sources: []provider.Source{
			{ID: provider.SourceID(f.candidate), Provider: f.candidate.Provider, Quality: f.candidate.Quality,
				Format: f.candidate.Format, Lang: f.candidate.Lang},
			{ID: "other:720p:0123456789abcdef", Provider: "other", Quality: "720p",
				Format: provider.FormatMP4, Lang: "en"},
		},
		Missing: []string{},
	}, nil
}

func (f *fakeSources) Resolve(ctx context.Context, req provider.StreamRequest, sourceID string) (provider.Candidate, error) {
	f.mu.Lock()
	f.resolveCalls = append(f.resolveCalls, sourceID)
	f.resolveReqs = append(f.resolveReqs, req)
	cand, err := f.candidate, f.resolveErr
	f.mu.Unlock()

	if werr := f.wait(ctx); werr != nil {
		return provider.Candidate{}, werr
	}
	if err != nil {
		return provider.Candidate{}, err
	}
	return cand, nil
}

// requests returns the recorded fan-out requests.
func (f *fakeSources) requests() []provider.StreamRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]provider.StreamRequest, len(f.calls))
	copy(out, f.calls)
	return out
}

// --- the streaming half of the interface ---

// streamScript is what StreamsStream replays when a test sets it: a list of
// provider events, emitted one at a time. A test that leaves it nil gets the
// default script below, which is the same answer Sources gives, expressed as
// events — the equivalent behaviour is the point, because the relay must not be
// able to tell the two apart.
//
// The per-event delay is a field so a test can prove lines arrive progressively
// without waiting on a real fan-out.
type streamScript struct {
	events []provider.StreamEvent
	delay  time.Duration
}

func (f *fakeSources) StreamsStream(ctx context.Context, req provider.StreamRequest, emit func(provider.StreamEvent) error) (provider.StreamsResult, error) {
	f.mu.Lock()
	f.calls = append(f.calls, req)
	result, err := f.result, f.sourcesErr
	script := f.script
	cand := f.candidate
	f.mu.Unlock()

	// The stream takes the same injected error and delay as Sources, so a test can
	// exercise the relay's failure path through one knob.
	if werr := f.wait(ctx); werr != nil {
		return provider.StreamsResult{}, werr
	}
	if err != nil {
		return provider.StreamsResult{}, err
	}

	if script == nil {
		script = f.defaultStreamScript(cand, result)
	}

	var collected provider.StreamsResult
	for _, event := range script.events {
		if event.T == "source" && event.Candidate != nil {
			collected.Candidates = append(collected.Candidates, *event.Candidate)
		}
		if script.delay > 0 {
			select {
			case <-time.After(script.delay):
			case <-ctx.Done():
				return collected, ctx.Err()
			}
		}
		if err := emit(event); err != nil {
			return collected, err
		}
	}
	return collected, nil
}

// defaultStreamScript expresses the default Sources answer as events.
func (f *fakeSources) defaultStreamScript(cand provider.Candidate, result *provider.SourcesResult) *streamScript {
	// Through the real constructor, so the fixture carries the same fields the
	// production path does — the `headers` flag was added to one relay path and not
	// the other once already.
	sources := []provider.Source{
		provider.NewSource(cand),
		{ID: "other:720p:0123456789abcdef", Provider: "other", Quality: "720p",
			Format: provider.FormatMP4, Lang: "en"},
	}
	partial := false
	if result != nil {
		sources = result.Sources
		partial = result.Partial
	}

	events := []provider.StreamEvent{{
		T:         "ready",
		RequestID: "test-run",
		Providers: []provider.StreamProvider{
			{Key: cand.Provider, Display: "Stub"},
			{Key: "other", Display: "Other"},
		},
		Total:    2,
		BudgetMS: 120000,
	}}
	for i := range sources {
		// The candidate reconstructed here is what the REAL client would have built
		// from the wire: the fake hands the relay a Candidate, and the relay is what
		// mints the SourceID. A test therefore proves the id on screen is the one
		// /api/stream/play can resolve.
		c := cand
		c.Provider = sources[i].Provider
		c.Quality = sources[i].Quality
		c.Format = sources[i].Format
		c.Lang = sources[i].Lang
		if i == 1 {
			c.URL = "https://cdn.example/other.mp4"
			c.Headers = nil
		}
		events = append(events, provider.StreamEvent{T: "source", Provider: c.Provider, Candidate: &c})
	}
	events = append(events, provider.StreamEvent{
		T: "done", Count: len(sources), ProvidersWithSources: len(sources),
		Partial: partial, ElapsedMS: 5,
	})
	return &streamScript{events: events}
}

// CacheKey mirrors the real key's identity: the four title fields plus the
// ordering preference. It does NOT reproduce provider's digest — a fake that
// reimplemented the hash would be a second copy of the thing under test. What it
// must get right is that two DIFFERENT titles never share a key, because the
// relay's run registry joins on it.
func (f *fakeSources) CacheKey(req provider.StreamRequest) string {
	return fmt.Sprintf("%d|%s|%d|%d|%v|%d", req.TMDBID, req.MediaType, req.Season, req.Episode, req.Order, req.Cap)
}

// CachedSources serves the stored result when a test primed one, which is how the
// relay's "second visit is instant" branch is exercised without a real cache.
func (f *fakeSources) CachedSources(req provider.StreamRequest) (provider.SourcesResult, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.cached != nil {
		return *f.cached, true
	}
	if !f.serveStored || len(f.stored) == 0 {
		return provider.SourcesResult{}, false
	}
	// The last write, mapped the way the real client maps it. Deliberately the same
	// mapping rather than a reimplementation of the cache: what this fake must NOT
	// copy is the key, which is the thing the run registry is tested on.
	last := f.stored[len(f.stored)-1]
	out := provider.SourcesResult{Sources: make([]provider.Source, 0, len(last.Candidates))}
	for _, candidate := range last.Candidates {
		out.Sources = append(out.Sources, provider.Source{
			ID:       provider.SourceID(candidate),
			Provider: candidate.Provider,
			Display:  candidate.Display,
			Quality:  candidate.Quality,
			Format:   candidate.Format,
			Lang:     candidate.Lang,
		})
	}
	return out, true
}

// StoreStreamResult records the answer a stream produced, so a test can assert the
// relay wrote it to the cache /api/stream/play reads.
func (f *fakeSources) StoreStreamResult(req provider.StreamRequest, streams provider.StreamsResult) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.refuseStore {
		return false
	}
	f.stored = append(f.stored, streams)
	return true
}

// storedResults returns what the relay cached, in order.
func (f *fakeSources) storedResults() []provider.StreamsResult {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]provider.StreamsResult, len(f.stored))
	copy(out, f.stored)
	return out
}

func (f *fakeCatalog) FindByExternalID(ctx context.Context, source, externalID string) ([]catalog.ID, error) {
	if err := f.record(ctx, "FindByExternalID"); err != nil {
		return nil, err
	}
	f.mu.Lock()
	findFn := f.findFn
	f.mu.Unlock()
	if findFn != nil {
		return findFn(source, externalID)
	}
	return nil, nil
}
