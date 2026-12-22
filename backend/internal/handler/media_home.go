package handler

import (
	"context"
	"log/slog"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/errgroup"
	"golang.org/x/sync/singleflight"

	"geekmovievault/internal/catalog"
	"geekmovievault/internal/httputil"
)

// --- Home page response types ---

// HomeMeta tells the client how the payload was produced.
//
// The old handler swallowed every upstream error with `_` and always answered
// 200, so a dead upstream looked exactly like "no new content" — the frontend
// rendered empty shelves with no indication that anything was wrong. Degraded +
// FailedSections make that state visible instead of silently misleading.
type HomeMeta struct {
	GeneratedAt    time.Time `json:"generated_at"`
	CacheHit       bool      `json:"cache_hit"`
	UpstreamCalls  int       `json:"upstream_calls"`
	UpstreamMs     int64     `json:"upstream_ms"`
	FailedSections []string  `json:"failed_sections"`
	Degraded       bool      `json:"degraded"`
	Version        string    `json:"version"`
}

// Shelf is one horizontal row of the home page.
//
// The frontend used to hard-code nine rows; `shelves[]` lets the server decide
// how many rows exist and, via Variant, lets every row use a different card
// layout. That is what breaks the "every module looks identical" monotony
// without a frontend change.
type Shelf struct {
	Key      string              `json:"key"`
	Title    string              `json:"title"`
	Subtitle string              `json:"subtitle"`
	Variant  string              `json:"variant"`
	Items    []catalog.MediaItem `json:"items"`
	GenreKey string              `json:"genre_key,omitempty"`
	Type     string              `json:"type,omitempty"`
}

// HeroOut is the single large banner item at the top of the home page.
type HeroOut struct {
	Item     catalog.MediaItem `json:"item"`
	Backdrop string            `json:"backdrop"`
	Badge    string            `json:"badge,omitempty"`
}

// Home section keys. These nine names are the pre-existing public contract of
// GET /api/media/home and must not be renamed or removed.
const (
	secLatestMovies    = "latest_movies"
	secLatestSeries    = "latest_series"
	secLatestAnime     = "latest_anime"
	secLatestEpisodes  = "latest_episodes"
	secCrimeMovies     = "crime_movies"
	secMysteryMovies   = "mystery_movies"
	secActionMovies    = "action_movies"
	secKoreanSeries    = "korean_series"
	secAnimationMovies = "animation_movies"
)

const (
	// homeBudget is the wall-clock budget for assembling the whole home page.
	// Anything not finished within it is simply missing from the response; the
	// previous serial implementation had no budget at all and could spend ~14
	// minutes on a cold cache (9 sequential calls x (30s x 3 attempts + backoff)).
	homeBudget = 8 * time.Second
	// homeMaxConcurrency caps simultaneous upstream calls per home request.
	homeMaxConcurrency = 6
	// homeTopRatedLimit is the size of the derived "top rated" shelf.
	homeTopRatedLimit = 20
	// homeVersion is the schema version of the home payload; it is exposed so a
	// client can tell whether its own cached copy is stale after a deploy.
	homeVersion = "v3"
	// homeLatestEpisodes is how many episodes the "new episodes" shelf asks the
	// catalogue for.
	homeLatestEpisodes = 12
)

// homeSectionDef describes one catalogue call feeding the home page.
type homeSectionDef struct {
	key string
	ttl time.Duration
	// fetch returns the section's items. It must honour the context.
	fetch func(ctx context.Context) ([]catalog.MediaItem, error)
}

// homeSectionDefs returns the nine home sections.
//
// The five genre-backed keys are a public contract and are always fetched,
// regardless of the `enabled` column, which only governs the menu.
//
// Genre shelves resolve their TMDB id from the genre dictionary at call time
// (single source of truth) and pick the MOVIE id, because all five are film
// shelves. A genre with no movie id is treated as "the operator removed this
// category" and the shelf comes back empty rather than being fetched with a
// fabricated id.
func homeSectionDefs(h *Handler) []homeSectionDef {
	genreShelf := func(genreKey string) func(context.Context) ([]catalog.MediaItem, error) {
		return func(ctx context.Context) ([]catalog.MediaItem, error) {
			g, ok := h.genreByKey(ctx, genreKey)
			if !ok || g.MovieID == 0 {
				return nil, nil
			}
			p, err := h.Catalog.Discover(ctx, catalog.DiscoverQuery{
				MediaType: catalog.TypeMovie,
				GenreIDs:  []int{g.MovieID},
				Sort:      "popularity.desc",
				Page:      1,
			})
			if err != nil {
				return nil, err
			}
			return p.Items, nil
		}
	}

	return []homeSectionDef{
		{
			key: secLatestMovies, ttl: 10 * time.Minute,
			fetch: func(ctx context.Context) ([]catalog.MediaItem, error) {
				p, err := h.Catalog.Latest(ctx, catalog.TypeMovie, 1)
				return p.Items, err
			},
		},
		{
			key: secLatestSeries, ttl: 10 * time.Minute,
			fetch: func(ctx context.Context) ([]catalog.MediaItem, error) {
				p, err := h.Catalog.Latest(ctx, catalog.TypeSerie, 1)
				return p.Items, err
			},
		},
		{
			key: secLatestAnime, ttl: 10 * time.Minute,
			fetch: func(ctx context.Context) ([]catalog.MediaItem, error) {
				p, err := h.Catalog.Latest(ctx, catalog.TypeAnime, 1)
				return p.Items, err
			},
		},
		{
			// Episodes change constantly, so this row is the one that gets the
			// short TTL; the genre shelves below get the long one.
			key: secLatestEpisodes, ttl: 3 * time.Minute,
			fetch: func(ctx context.Context) ([]catalog.MediaItem, error) {
				return h.Catalog.LatestEpisodes(ctx, homeLatestEpisodes)
			},
		},
		{key: secCrimeMovies, ttl: 30 * time.Minute, fetch: genreShelf("crime")},
		{key: secMysteryMovies, ttl: 30 * time.Minute, fetch: genreShelf("mystery")},
		{key: secActionMovies, ttl: 30 * time.Minute, fetch: genreShelf("action")},
		{
			// "Kore" is a language, not a genre: TMDB has no Korean genre id (10769
			// was the old panel's invention), so the shelf is a TV discover with
			// with_original_language=ko. That also removes the old union of Korean
			// films and series, which existed only because the panel's pseudo-genre
			// was TV-oriented and returned nothing on the movie side.
			key: secKoreanSeries, ttl: 30 * time.Minute,
			fetch: func(ctx context.Context) ([]catalog.MediaItem, error) {
				p, err := h.Catalog.Discover(ctx, catalog.DiscoverQuery{
					MediaType:        catalog.TypeSerie,
					OriginalLanguage: "ko",
					Sort:             "popularity.desc",
					Page:             1,
				})
				return p.Items, err
			},
		},
		{key: secAnimationMovies, ttl: 30 * time.Minute, fetch: genreShelf("animation")},
	}
}

// --- Home response cache ---

// homeSectionState is one cached section.
type homeSectionState struct {
	items     []catalog.MediaItem
	fetchedAt time.Time
	ttl       time.Duration
}

func (s *homeSectionState) fresh(now time.Time) bool {
	return s != nil && now.Before(s.fetchedAt.Add(s.ttl))
}

// homeCache is the response-level cache for GET /api/media/home.
//
// It exists in addition to the catalogue client's own LRU: the LRU holds
// per-endpoint results, but the assembled home page still had to be rebuilt (and
// its nine sections re-mapped) on every request. Storing the assembled sections
// lets a cache hit cost zero calls and zero allocation-heavy mapping.
//
// Staleness is per section, so a stale "new episodes" row is refreshed without
// throwing away the 30-minute genre shelves.
type homeCache struct {
	mu       sync.Mutex
	version  string
	sections map[string]*homeSectionState
	failed   []string
	flights  singleflight.Group
}

func (h *Handler) home(ctx context.Context) *homeCache {
	h.homeMu.Lock()
	defer h.homeMu.Unlock()
	if h.homeState == nil {
		h.homeState = make(map[string]*homeCache)
	}
	lang := catalog.LanguageOf(ctx)
	if h.homeState[lang] == nil {
		h.homeState[lang] = &homeCache{sections: make(map[string]*homeSectionState)}
	}
	return h.homeState[lang]
}

// staleSectionsLocked requires c.mu.
func (c *homeCache) staleSectionsLocked(defs []homeSectionDef) []homeSectionDef {
	now := time.Now()
	var stale []homeSectionDef
	for _, d := range defs {
		if !c.sections[d.key].fresh(now) {
			stale = append(stale, d)
		}
	}
	return stale
}

type homeRefresh struct {
	calls  int
	ms     int64
	failed []string
}

// WarmHome shares the cold path with the first request.
func (h *Handler) WarmHome() {
	if h.Catalog == nil || h.Config == nil || !h.Config.TMDBConfigured() {
		return
	}
	go h.loadHome(context.Background(), homeSectionDefs(h))
}

func (h *Handler) loadHome(ctx context.Context, defs []homeSectionDef) homeRefresh {
	version := homeVersion + "-" + h.genres(ctx).version
	hc := h.home(ctx)
	hc.mu.Lock()
	if hc.version != version {
		hc.version = version
		hc.sections = make(map[string]*homeSectionState, len(defs))
		hc.failed = nil
	}
	stale := hc.staleSectionsLocked(defs)
	warm := len(hc.sections) > 0
	previous := homeRefresh{failed: append([]string(nil), hc.failed...)}
	hc.mu.Unlock()
	if len(stale) == 0 {
		return previous
	}

	ch := hc.flights.DoChan(version, func() (any, error) {
		hc.mu.Lock()
		if hc.version != version {
			hc.mu.Unlock()
			return homeRefresh{}, nil
		}
		pending := hc.staleSectionsLocked(defs)
		hc.mu.Unlock()
		if len(pending) == 0 {
			return homeRefresh{}, nil
		}
		base := h.SyncBase
		if base == nil {
			base = context.Background()
		}
		lookup, cancel := context.WithTimeout(catalog.WithLanguage(base, catalog.LanguageOf(ctx)), homeBudget)
		defer cancel()
		return hc.refresh(lookup, version, pending), nil
	})
	if warm {
		return previous
	}
	select {
	case result := <-ch:
		stats := result.Val.(homeRefresh)
		stats.failed = append([]string(nil), stats.failed...)
		return stats
	case <-ctx.Done():
		previous.failed = nil
		for _, d := range stale {
			previous.failed = append(previous.failed, d.key)
		}
		return previous
	}
}

func (hc *homeCache) refresh(ctx context.Context, version string, stale []homeSectionDef) homeRefresh {
	// --- Parallel fetch of the stale sections ---
	upstreamCalls := 0
	var upstreamMs int64
	failed := make([]string, 0, len(stale))

	if len(stale) > 0 {
		type result struct {
			items []catalog.MediaItem
			dur   time.Duration
			err   error
		}
		results := make([]result, len(stale))

		var callMu sync.Mutex
		g, gctx := errgroup.WithContext(ctx)
		g.SetLimit(homeMaxConcurrency)
		for i := range stale {
			i := i
			def := stale[i]
			g.Go(func() error {
				sectionStart := time.Now()
				sctx, requests := catalog.CountUpstream(gctx)
				items, err := def.fetch(sctx)
				dur := time.Since(sectionStart)

				results[i] = result{err: err, dur: dur}
				if err == nil {
					results[i].items = items
				}

				callMu.Lock()
				// The requests this section really cost: an episode fan-out is twenty
				// of them and an untranslated page one more. At least one, because a
				// section the catalogue client answered from its own cache (or joined
				// another request's flight for) was still not a home-cache hit.
				upstreamCalls += max(requests(), 1)
				upstreamMs += dur.Milliseconds()
				callMu.Unlock()

				// Never return an error here: a single dead section must not
				// abort the errgroup, because the other eight are still worth
				// shipping. The group context is cancelled by the deadline
				// itself, which is what bounds the wait.
				return nil
			})
		}
		_ = g.Wait() // deadline/cancellation lands here

		states := make(map[string]*homeSectionState, len(stale))
		now := time.Now()
		for i, def := range stale {
			res := results[i]
			if res.err != nil {
				failed = append(failed, def.key)
				slog.Warn("home section failed",
					"section", def.key, "err", res.err, "duration_ms", millisOf(res.dur))
				continue
			}
			states[def.key] = &homeSectionState{items: res.items, fetchedAt: now, ttl: def.ttl}
		}
		hc.mu.Lock()
		if hc.version == version {
			for k, v := range states {
				hc.sections[k] = v
			}
			hc.failed = failed
		}
		hc.mu.Unlock()
	}
	return homeRefresh{calls: upstreamCalls, ms: upstreamMs, failed: failed}
}

// current returns every section currently held, without touching freshness.
func (c *homeCache) current() map[string][]catalog.MediaItem {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make(map[string][]catalog.MediaItem, len(c.sections))
	for k, v := range c.sections {
		out[k] = v.items
	}
	return out
}

// Home handles GET /api/media/home
//
// The nine legacy keys are preserved verbatim; hero, top_rated, genres, shelves
// and meta are additive.
func (h *Handler) Home(w http.ResponseWriter, r *http.Request) {
	started := time.Now()

	// Hard budget: whatever is missing at the deadline is reported in
	// meta.failed_sections instead of extending the request.
	ctx, cancel := context.WithTimeout(r.Context(), homeBudget)
	defer cancel()

	defs := homeSectionDefs(h)
	stats := h.loadHome(ctx, defs)
	upstreamCalls, upstreamMs, failed := stats.calls, stats.ms, stats.failed
	hc := h.home(ctx)

	// Sections that were not refreshed keep their previous (possibly stale)
	// contents; a section that never succeeded stays empty.
	sections := hc.current()
	for _, def := range defs {
		if _, ok := sections[def.key]; !ok {
			sections[def.key] = []catalog.MediaItem{}
		}
	}

	heroCtx, heroCalls := catalog.CountUpstream(ctx)
	payload := h.buildHomePayload(heroCtx, sections)
	upstreamCalls += heroCalls()

	// Addon shelves are a SEPARATE step with their own sub-budget, and they report
	// their cost back so the metrics below stay honest.
	//
	// Both halves of that matter. A shelf that hangs must cost its own row and not
	// the page, so it cannot be one of the sections above (which share one errgroup
	// and one budget). And a request that spent six seconds on four addon
	// catalogues must not report cache_hit: true — that field is what an operator
	// reads to decide the home cache is working, so it has to mean "no upstream
	// call of ANY kind".
	addonShelfRows, addonCatalogs, addonFailed, addonCalls, addonMs := h.buildAddonShelves(ctx)
	failed = append(failed, addonFailed...)
	upstreamCalls += addonCalls
	upstreamMs += addonMs
	if addonShelfRows == nil {
		// Always an array on the wire. A null here is a crash in the frontend's
		// `.map`, not an empty row.
		addonShelfRows = []AddonShelf{}
	}
	if addonCatalogs == nil {
		addonCatalogs = []AddonCatalogMeta{}
	}
	payload["addon_shelves"] = addonShelfRows
	payload["addon_catalogs"] = addonCatalogs

	meta := HomeMeta{
		GeneratedAt:    time.Now().UTC(),
		CacheHit:       upstreamCalls == 0,
		UpstreamCalls:  upstreamCalls,
		UpstreamMs:     upstreamMs,
		FailedSections: failed,
		Degraded:       len(failed) > 0,
		Version:        homeVersion,
	}
	if meta.FailedSections == nil {
		meta.FailedSections = []string{}
	}
	payload["meta"] = meta

	slog.Debug("home served",
		"upstream_calls", upstreamCalls,
		"cache_hit", meta.CacheHit,
		"failed", len(failed),
		"total_ms", millisOf(time.Since(started)))

	httputil.JSON(w, http.StatusOK, payload)
}

// buildHomePayload assembles the response body from the cached sections.
func (h *Handler) buildHomePayload(ctx context.Context, sections map[string][]catalog.MediaItem) map[string]any {
	payload := map[string]any{
		// --- legacy contract: nine keys, unchanged names ---
		secLatestMovies:    orEmpty(sections[secLatestMovies]),
		secLatestSeries:    orEmpty(sections[secLatestSeries]),
		secLatestAnime:     orEmpty(sections[secLatestAnime]),
		secLatestEpisodes:  orEmpty(sections[secLatestEpisodes]),
		secCrimeMovies:     orEmpty(sections[secCrimeMovies]),
		secMysteryMovies:   orEmpty(sections[secMysteryMovies]),
		secActionMovies:    orEmpty(sections[secActionMovies]),
		secKoreanSeries:    orEmpty(sections[secKoreanSeries]),
		secAnimationMovies: orEmpty(sections[secAnimationMovies]),
	}

	topRated := h.deriveTopRated(sections)
	payload["top_rated"] = topRated
	payload["hero"] = h.deriveHero(ctx, sections)
	payload["genres"] = h.visibleGenres(ctx)
	payload["shelves"] = h.buildShelves(ctx, sections, topRated)

	// Warm the persistent metadata cache for the hero + top rated items so a
	// later /similar or favourites view can render without upstream.
	h.cacheMedia(ctx, pickSeedItems(sections, 12)...)

	return payload
}

func orEmpty(items []catalog.MediaItem) []catalog.MediaItem {
	if items == nil {
		return []catalog.MediaItem{}
	}
	return items
}

// deriveTopRated builds the "highest rated" shelf from the already-fetched
// sections — no extra upstream call, no extra latency.
func (h *Handler) deriveTopRated(sections map[string][]catalog.MediaItem) []catalog.MediaItem {
	// A fixed section order, not a map range: the pool is sorted by rating only,
	// so a random range order would make which duplicate survives (and the shelf
	// order for equal ratings) differ between two identical responses.
	pool := dedupeMediaItems(
		sections[secLatestMovies],
		sections[secLatestSeries],
		sections[secLatestAnime],
		sections[secLatestEpisodes],
		sections[secCrimeMovies],
		sections[secMysteryMovies],
		sections[secActionMovies],
		sections[secKoreanSeries],
		sections[secAnimationMovies],
	)
	sort.SliceStable(pool, func(i, j int) bool { return pool[i].VoteAverage > pool[j].VoteAverage })
	if len(pool) > homeTopRatedLimit {
		pool = pool[:homeTopRatedLimit]
	}
	return pool
}

// mediaItemKey is the identity used everywhere a pool of media items is merged
// from more than one source (genre shelves, the derived top-rated list). One
// definition, so "the same film appears once" cannot mean one thing on the home
// page and another in browse.
//
// The id already carries the kind ("tmdb:movie:603"), so it alone is the identity.
func mediaItemKey(it catalog.MediaItem) string { return it.ID }

// appendUniqueMediaItems appends the items of batch that are not already in
// seen, recording each accepted key. The first occurrence wins, so upstream
// order — and therefore the order any later sort is applied to — is preserved.
func appendUniqueMediaItems(dst []catalog.MediaItem, seen map[string]bool, batch []catalog.MediaItem) []catalog.MediaItem {
	for _, it := range batch {
		key := mediaItemKey(it)
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		dst = append(dst, it)
	}
	return dst
}

// dedupeMediaItems is appendUniqueMediaItems over several batches, in order.
func dedupeMediaItems(batches ...[]catalog.MediaItem) []catalog.MediaItem {
	seen := make(map[string]bool)
	out := make([]catalog.MediaItem, 0, len(batches))
	for _, batch := range batches {
		out = appendUniqueMediaItems(out, seen, batch)
	}
	return out
}

const (
	// heroMinVotes is how many votes a title needs before its rating says more
	// about the title than about who voted.
	heroMinVotes = 50
	// heroPriorVotes and heroPriorRating are the Bayesian prior: a rating counts as
	// if this many people had already given TMDB's typical score.
	heroPriorVotes  = 100
	heroPriorRating = 6.5
)

// heroRating is the vote average weighted by how many votes are behind it.
func heroRating(it catalog.MediaItem) float64 {
	v := float64(it.VoteCount)
	return (v*it.VoteAverage + heroPriorVotes*heroPriorRating) / (v + heroPriorVotes)
}

// heroFitness ranks candidates by what the banner can render, before any rating:
// an overview, then a readable title, then freshness, then enough votes. They are
// preferences and not filters, so a thin day still has a banner; only the backdrop
// is a hard requirement.
func heroFitness(ctx context.Context, it catalog.MediaItem, latest bool) int {
	n := 0
	for _, ok := range []bool{
		strings.TrimSpace(it.Overview) != "",
		it.Title != "" && !catalog.UnreadableTitle(ctx, it.Title),
		latest,
		it.VoteCount >= heroMinVotes,
	} {
		n *= 2
		if ok {
			n++
		}
	}
	return n
}

// deriveHero picks the banner item. The newest films and series come first; the
// other shelves only step in when none of those can fill the banner.
func (h *Handler) deriveHero(ctx context.Context, sections map[string][]catalog.MediaItem) any {
	// A fixed order, and the first of equals wins, so identical sections always
	// give the same banner. latest_episodes is left out: its rows describe an
	// episode, not a title.
	var (
		best        catalog.MediaItem
		bestFitness = -1
	)
	for i, key := range []string{
		secLatestMovies, secLatestSeries,
		secActionMovies, secCrimeMovies, secMysteryMovies, secAnimationMovies, secKoreanSeries, secLatestAnime,
	} {
		for _, it := range sections[key] {
			if it.Backdrop == "" {
				continue
			}
			fitness := heroFitness(ctx, it, i < 2)
			rating, bestRating := heroRating(it), heroRating(best)
			// Without vote counts (unknown, not zero) every weighted rating is the
			// prior, and the plain average is all there is to compare.
			if fitness > bestFitness ||
				fitness == bestFitness && (rating > bestRating ||
					rating == bestRating && it.VoteAverage > best.VoteAverage) {
				best, bestFitness = it, fitness
			}
		}
	}
	if bestFitness < 0 {
		return nil
	}
	if strings.TrimSpace(best.Overview) == "" && catalog.LanguageOf(ctx) != "en" {
		if lookup, ok := h.Catalog.(interface {
			HeroOverview(context.Context, catalog.ID) string
		}); ok {
			if id, valid := catalog.ParseID(best.ID); valid {
				best.Overview = lookup.HeroOverview(ctx, id)
			}
		}
	}
	return HeroOut{Item: best, Backdrop: best.Backdrop, Badge: "Öne Çıkan"}
}

// buildShelves turns the sections into the dynamic row list.
//
// Each genre row carries two different keys and they are NOT interchangeable:
// `genreKey` is the dictionary key the UI filters and pages by ("action"), while
// `sectionKey` is the cache key its items live under ("action_movies"). Reading
// the items with the genre key returned nil for all five genre rows and the
// empty-row filter below then silently deleted them from the page — a home page
// with no genre shelves at all, and no error to explain it.
func (h *Handler) buildShelves(ctx context.Context, sections map[string][]catalog.MediaItem, topRated []catalog.MediaItem) []Shelf {
	genreShelf := func(genreKey, sectionKey, variant, subtitle, mediaType string) Shelf {
		return Shelf{
			Key:      genreKey,
			Title:    h.genreLabel(ctx, genreKey, genreKey),
			Subtitle: subtitle,
			Variant:  variant,
			Items:    orEmpty(sections[sectionKey]),
			GenreKey: genreKey,
			Type:     mediaType,
		}
	}

	shelves := []Shelf{
		{
			Key:      "top_rated",
			Title:    "En Yüksek Puanlılar",
			Subtitle: "Koleksiyonun en sevilen yapımları",
			Variant:  "top10",
			Items:    orEmpty(topRated),
		},
		{
			Key:      "new_releases",
			Title:    "Yeni Eklenenler",
			Subtitle: "Vizyona giren son filmler",
			Variant:  "poster",
			Items:    orEmpty(sections[secLatestMovies]),
			Type:     "movie",
		},
		genreShelf("korean", secKoreanSeries, "backdrop", "Kore yapımı diziler", "serie"),
		{
			Key:      "new_episodes",
			Title:    "Yeni Bölümler",
			Subtitle: "Yayınlanan son bölümler",
			Variant:  "wide",
			Items:    orEmpty(sections[secLatestEpisodes]),
			Type:     "serie",
		},
		{
			Key:      "anime",
			Title:    "Animeler",
			Subtitle: "Yeni eklenen animeler",
			Variant:  "poster",
			Items:    orEmpty(sections[secLatestAnime]),
			Type:     "anime",
		},
		genreShelf("action", secActionMovies, "poster", "Aksiyon filmleri", "movie"),
		genreShelf("crime", secCrimeMovies, "poster", "Suç ve gerilim", "movie"),
		genreShelf("mystery", secMysteryMovies, "poster", "Gizem ve dedektif", "movie"),
		genreShelf("animation", secAnimationMovies, "poster", "Animasyon filmleri", "movie"),
	}

	// A row with no items is dead weight in the UI; drop it. The legacy keys
	// above always ship (as []) so the contract holds even when degraded.
	out := shelves[:0]
	for _, s := range shelves {
		if len(s.Items) == 0 {
			continue
		}
		out = append(out, s)
	}
	return out
}

// pickSeedItems returns a handful of items to persist into the media cache.
func pickSeedItems(sections map[string][]catalog.MediaItem, perSection int) []catalog.MediaItem {
	out := make([]catalog.MediaItem, 0, perSection*2)
	for _, key := range []string{secLatestMovies, secLatestSeries} {
		items := sections[key]
		if len(items) > perSection {
			items = items[:perSection]
		}
		out = append(out, items...)
	}
	return out
}
