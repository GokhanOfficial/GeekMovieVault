// This file is the TMDB transport: it implements the Catalog interface declared
// in types.go against TMDB's v3 REST API. Everything a caller sees from here is
// normalised into this package's own types, so replacing TMDB later means
// replacing this file and nothing else.
//
// Two things it deliberately does NOT do:
//
//   - It never puts a credential in a log line or in an error. The v4 read token
//     travels in a header; the v3 key is appended to a copy of the query only at
//     the last moment (see requestURL). Every key, error and log line in this
//     file is built from a canonical request that contains neither.
//   - It never returns a raw upstream document. A cache hit hands back a typed,
//     already-normalised Page or Detail, so normalisation is paid once per TTL
//     rather than once per request.
package catalog

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"geekmovievault/internal/config"
	"geekmovievault/internal/httputil"
)

// Compile-time proof that *Client is the interface consumers depend on. If a
// method signature here drifts from types.go, this line is the error.
var _ Catalog = (*Client)(nil)

const (
	// defaultBaseURL is TMDB's v3 API root. A test points the client at an
	// httptest server with WithBaseURL.
	defaultBaseURL = "https://api.themoviedb.org/3"

	// imageBaseURL is TMDB's image CDN. Sizes are chosen per role rather than
	// hard-coded per call site; TMDB serves any registered width from the same
	// path.
	imageBaseURL = "https://image.tmdb.org/t/p/"
	posterSize   = "w500"
	backdropSize = "w1280"
	stillSize    = "w300"
	profileSize  = "w185"

	// tmdbPageSize is how many results TMDB returns per page. It is not a request
	// parameter — TMDB fixes it — so it is reported rather than asked for.
	tmdbPageSize = 20

	// maxPage is TMDB's own hard cap. Above it the API answers 400 invalid_page,
	// not an empty page, so page arithmetic has to be clamped here: a browse
	// route computing "page + 1" without a ceiling would turn "you reached the
	// end" into a server error.
	maxPage = 500

	// maxResponseBytes caps one upstream body.
	//
	// The largest document this client asks for is a season with its episodes or a
	// page of 20 results; both are well under 1 MiB of JSON, so 4 MiB keeps
	// generous headroom while keeping the memory a detached flight can pin
	// bounded. The read is bounded BEFORE decoding, so an oversized body is an
	// error naming the endpoint rather than a partially decoded struct that looks
	// like real data.
	maxResponseBytes = 4 << 20 // 4 MiB

	// maxAttempts is the total number of tries, not the number of retries. 4xx
	// answers other than 429 are final on the first attempt: retrying a 404 only
	// multiplies the latency of a genuine miss.
	maxAttempts = 3

	// retryBaseDelay/retryMaxDelay shape the backoff between attempts of a 5xx or
	// transport failure: 0.5 s, 1 s, 2 s, jittered. With maxAttempts = 3 only the
	// first two steps are reachable; the ceiling is kept because raising the
	// attempt cap must not silently produce an unbounded wait.
	retryBaseDelay = 500 * time.Millisecond
	retryMaxDelay  = 2 * time.Second

	// jitterFraction desynchronises retries from other clients (and from this
	// process's other flights) that failed at the same instant, so a TMDB
	// incident is not re-hit by a synchronised wall of retries.
	jitterFraction = 0.25

	// maxCast / maxCrew cap the credits lists. The detail page shows a handful of
	// names; TMDB returns 50+ cast and hundreds of crew, most of them for one
	// scene, and shipping all of it bloats the detail response for no reader.
	maxCast = 20
	maxCrew = 20

	// seasonFetchConcurrency bounds the per-season fan-out. A series with 30
	// seasons is 30 HTTP calls; four at a time keeps a detail page inside its
	// latency budget without opening a socket per season at once.
	seasonFetchConcurrency = 4

	// maxSeasons caps how many seasons one Detail fetches. Some long-running shows
	// have 40+ seasons and fetching all of them would turn one detail page into a
	// minute of upstream work; the first 30 are the ones a viewer browses, and the
	// cap is documented at the call site so the truncation is visible.
	maxSeasons = 30

	// latestEpisodesShows is how many on_the_air shows LatestEpisodes reads. The
	// endpoint returns 20 per page and the shelf shows a dozen; reading all 20
	// leaves room for the handful whose last_episode_to_air is absent without the
	// shelf running short.
	latestEpisodesShows = 20
)

// Cache TTLs per result class.
//
// One TTL for everything is wrong for every class at once: a "latest" shelf goes
// stale in minutes while a genre list changes about once a year. These are the
// brief's numbers.
const (
	ttlLatest      = 3 * time.Minute
	ttlSearch      = 10 * time.Minute
	ttlDetail      = 30 * time.Minute
	ttlDiscover    = 15 * time.Minute
	ttlSimilar     = 30 * time.Minute
	ttlGenres      = 24 * time.Hour
	ttlExternalIDs = 24 * time.Hour
)

// Client is the TMDB catalogue client. It implements Catalog.
//
// The typed caches share one admission semaphore, so maxConcurrentUpstream is a
// process-wide bound rather than a per-shape one that multiplies by four.
type Client struct {
	baseURL string
	token   string
	apiKey  string
	http    *http.Client

	// detachTimeout is the flight budget used for every fetcher this client
	// builds. It is a field only so WithDetachTimeout can set it before
	// construction finishes.
	detachTimeout time.Duration

	pages   *fetcher[Page]
	details *fetcher[Detail]
	genres  *fetcher[[]Genre]
	imdbIDs *fetcher[string]

	// english holds fallback titles and overviews; see english.go.
	// Lists and details fill it inside an existing flight. A nested admission
	// there could deadlock. Only a standalone hero needs its own flight.
	english *lruCache[englishText]
	// The hero requests only the English document, never credits or seasons.
	hero *fetcher[englishText]
}

// Option customises a Client. Every option is optional and the defaults are the
// production values; the only callers that pass one are tests.
type Option func(*Client)

// WithHTTPClient replaces the HTTP client, which tests use to point at an
// httptest server.
func WithHTTPClient(h *http.Client) Option {
	return func(c *Client) {
		if h != nil {
			c.http = h
		}
	}
}

// WithBaseURL replaces the API root. Images live on a separate CDN, so a test
// asserting an image URL asserts its prefix without a network call; this knob
// stays narrow on purpose.
func WithBaseURL(base string) Option {
	return func(c *Client) {
		if base != "" {
			c.baseURL = strings.TrimRight(base, "/")
		}
	}
}

// WithDetachTimeout overrides how long a detached flight keeps running. It exists
// for tests that need to drive teardown in milliseconds instead of waiting out
// flightDetachTimeout.
func WithDetachTimeout(d time.Duration) Option {
	return func(c *Client) {
		if d > 0 {
			c.detachTimeout = d
		}
	}
}

// NewClient builds a TMDB client.
//
// It returns an error when neither credential is configured. A client that
// silently answers empty pages is exactly the failure the config validator
// exists to prevent; failing here means a caller that forgot to validate still
// gets an error instead of an empty catalogue.
//
// Bearer wins when both are set. The v4 read token rides a header and cannot leak
// through a URL log, while the v3 key is a query parameter; using the better of
// the two when both are available costs nothing.
func NewClient(cfg *config.Config, opts ...Option) (*Client, error) {
	if cfg == nil {
		return nil, errors.New("catalog: NewClient called with a nil config")
	}
	token := strings.TrimSpace(cfg.TMDBReadToken)
	key := strings.TrimSpace(cfg.TMDBAPIKey)
	if token == "" && key == "" {
		return nil, fmt.Errorf("catalog: %w", config.ErrMissingTMDB)
	}

	c := &Client{
		baseURL: defaultBaseURL,
		token:   token,
		// Keeping the key even when the token wins is harmless: requestURL checks
		// the token first, and a test that clears the token still has a key.
		apiKey: key,
		http: &http.Client{
			// Per-request deadlines come from the flight context (15 s by default);
			// this is only a backstop for a connection that never yields a response
			// header.
			Timeout: 30 * time.Second,
		},
	}
	for _, opt := range opts {
		opt(c)
	}

	detach := c.detachTimeout
	if detach <= 0 {
		detach = flightDetachTimeout
	}
	// One semaphore shared by all three caches: the admission bound is "six
	// distinct upstream keys" for the whole client, not six per result shape.
	inflight := make(chan struct{}, maxConcurrentUpstream)
	c.pages = newFetcher(newLRUCache[Page](cacheMaxSize, clonePage), inflight, detach)
	c.details = newFetcher(newLRUCache[Detail](cacheMaxSize, cloneDetail), inflight, detach)
	c.genres = newFetcher(newLRUCache[[]Genre](cacheMaxSize, cloneGenres), inflight, detach)
	c.imdbIDs = newFetcher(newLRUCache[string](cacheMaxSize, func(s string) string { return s }), inflight, detach)
	c.english = newLRUCache[englishText](cacheMaxSize, nil)
	c.hero = newFetcher(c.english, inflight, detach)
	return c, nil
}

// --- Catalog implementation ---

// Latest returns the newest titles of one kind.
//
// The sort is a release date, not "recently added": TMDB has no added-at field,
// so the closest honest equivalent is the release date, descending. vote_count
// floors at 10 because a just-announced film with one vote is technically the
// newest release and would otherwise sit at the top of the shelf until the next
// premiere.
//
// Anime is not a TMDB endpoint. It is TV restricted to Japanese original language
// and the animation genre, the same definition the project uses everywhere else,
// applied here in one place instead of in the handler.
func (c *Client) Latest(ctx context.Context, t MediaType, page int) (Page, error) {
	if !t.Valid() {
		return Page{}, fmt.Errorf("catalog: Latest: invalid media type %q", t)
	}
	page = clampPage(page)

	params := url.Values{}
	params.Set("language", languageTag(ctx))
	params.Set("include_adult", "false")
	params.Set("page", strconv.Itoa(page))
	params.Set("vote_count.gte", "10")
	switch t {
	case TypeMovie:
		params.Set("sort_by", "primary_release_date.desc")
	case TypeSerie:
		params.Set("sort_by", "first_air_date.desc")
	case TypeAnime:
		params.Set("sort_by", "first_air_date.desc")
		params.Set("with_original_language", "ja")
		params.Set("with_genres", strconv.Itoa(animeGenreID))
	}

	path := "/discover/" + t.TMDBPath()
	key := canonicalKey(path, params)
	return c.pages.get(ctx, key, ttlLatest, func(fctx context.Context) (Page, error) {
		var raw tmdbList
		if err := c.do(fctx, path, params, &raw); err != nil {
			return Page{}, err
		}
		c.translateRows(fctx, path, params, raw.Results, t)
		return pageFromList(raw, t, true), nil
	})
}

// Search finds titles by name.
//
// It uses search/movie and search/tv rather than search/multi, because multi
// mixes movie and tv documents in one results array and the type of each row then
// has to be inferred from which fields are present. One endpoint per kind makes
// the MediaType on every item a fact rather than a guess.
//
// Anime has no search endpoint either. The TV search runs and is filtered on
// genre 16 plus Japanese original language. The upstream pagination is preserved
// even when the filter empties a page, so "next page" still advances — but Exact
// is false, because those totals describe the unfiltered set and a UI rendering
// them as a page count would promise pages the filter may never fill.
//
// Each page is re-ranked on its own (see rankSearch): TMDB's order favours neither
// an exact match nor a known title.
func (c *Client) Search(ctx context.Context, query string, t MediaType, page int) (Page, error) {
	if !t.Valid() {
		return Page{}, fmt.Errorf("catalog: Search: invalid media type %q", t)
	}
	page = clampPage(page)

	params := url.Values{}
	params.Set("query", query)
	params.Set("language", languageTag(ctx))
	params.Set("include_adult", "false")
	params.Set("page", strconv.Itoa(page))

	path := "/search/" + t.TMDBPath()
	key := canonicalKey(path, params)
	return c.pages.get(ctx, key, ttlSearch, func(fctx context.Context) (Page, error) {
		var raw tmdbList
		if err := c.do(fctx, path, params, &raw); err != nil {
			return Page{}, err
		}
		if t == TypeAnime {
			anime := make([]tmdbListItem, 0, len(raw.Results))
			for _, r := range raw.Results {
				if r.OriginalLanguage == "ja" && slices.Contains(r.GenreIDs, animeGenreID) {
					anime = append(anime, r)
				}
			}
			raw.Results = anime
		}
		// After the filter, so a page of dropped rows costs no English request.
		c.translateRows(fctx, path, params, raw.Results, t)
		// For anime the totals came from the unfiltered TV search. Claiming they
		// describe the filtered page is what would make a UI show "1.204 results"
		// above eight cards.
		p := pageFromList(raw, t, t != TypeAnime)
		rankSearch(p.Items, query)
		return p, nil
	})
}

// SearchMulti searches movies and TV at once, for the frontend's "all types"
// tab.
//
// It calls search/movie and search/tv concurrently and interleaves their rows
// (movie, tv, movie, tv, …), then ranks the merged page as a whole so the best
// match leads whichever kind it is; the interleaving is what breaks ties. That is
// deliberately NOT search/multi: multi
// answers with a different result type per row, so `type` would have to be
// inferred from which fields are present, and every row would then need mapping
// through a second dispatch of its own. Two typed calls cost one extra request
// per page and make the MediaType on every item a fact.
//
// Pagination is the one thing that cannot be exact: two independent listings of
// 20 rows each are not "page N of 40 rows". The per-kind totals are summed and
// Exact is left false, so a client renders "next" from page < min(last_pages)
// rather than promising a page that one of the two lists does not have. Anime is
// excluded on purpose — it is a filtered subset of TV, and including it would
// duplicate rows.
func (c *Client) SearchMulti(ctx context.Context, query string, page int) (Page, error) {
	page = clampPage(page)

	type kindResult struct {
		page Page
		err  error
	}
	kinds := []MediaType{TypeMovie, TypeSerie}
	out := make([]kindResult, len(kinds))

	var wg sync.WaitGroup
	for i, t := range kinds {
		wg.Add(1)
		go func(i int, t MediaType) {
			defer wg.Done()
			p, err := c.Search(ctx, query, t, page)
			out[i] = kindResult{page: p, err: err}
		}(i, t)
	}
	wg.Wait()

	// Both must answer, or the interleave below silently drops one whole kind and
	// the response looks like "there are no series for this term". A partial
	// answer here is a wrong answer, so the first error is returned.
	for _, r := range out {
		if r.err != nil {
			return Page{}, r.err
		}
	}

	movie, tv := out[0].page, out[1].page
	items := make([]MediaItem, 0, len(movie.Items)+len(tv.Items))
	for i := 0; i < len(movie.Items) || i < len(tv.Items); i++ {
		if i < len(movie.Items) {
			items = append(items, movie.Items[i])
		}
		if i < len(tv.Items) {
			items = append(items, tv.Items[i])
		}
	}
	rankSearch(items, query)

	lastPage := movie.Pagination.TotalPage
	if tv.Pagination.TotalPage < lastPage {
		lastPage = tv.Pagination.TotalPage
	}
	return Page{
		Items: items,
		Pagination: PaginationInfo{
			Total:     movie.Pagination.Total + tv.Pagination.Total,
			Page:      page,
			PerPage:   tmdbPageSize,
			LastPage:  lastPage,
			TotalPage: lastPage,
			// Two interleaved listings are not one result set with a page count.
			Exact: false,
		},
	}, nil
}

// Discover is the general browse path: genre, year, rating, language, sort.
// with_genres joins with commas, which TMDB reads as AND (every listed genre must
// be present); a pipe would be OR. Multi-genre AND is what the handler's filter
// expects, so the comma is part of the contract, not a formatting choice.
//
// Year bounds are inclusive in DiscoverQuery and map to a whole calendar year at
// each end. The date parameter name differs by kind — movies have
// primary_release_date, series have first_air_date — and TMDB silently ignores
// the wrong one, returning an unfiltered page that looks like a broad but valid
// answer.
func (c *Client) Discover(ctx context.Context, q DiscoverQuery) (Page, error) {
	if !q.MediaType.Valid() {
		return Page{}, fmt.Errorf("catalog: Discover: invalid media type %q", q.MediaType)
	}
	page := clampPage(q.Page)

	path := "/discover/" + q.MediaType.TMDBPath()
	params := url.Values{}
	params.Set("language", languageTag(ctx))
	params.Set("include_adult", "false")
	params.Set("page", strconv.Itoa(page))

	sortBy := strings.TrimSpace(q.Sort)
	if sortBy == "" {
		sortBy = "popularity.desc"
	}
	params.Set("sort_by", sortBy)

	genreIDs := q.GenreIDs
	if q.MediaType == TypeAnime {
		// Anime is a TV query restricted to Japanese animation. The restriction is
		// forced even when the caller passed its own genres: a caller asking for
		// "anime" has already named the genre, and dropping 16 would return every
		// Japanese TV show instead. The language is forced the same way, which is
		// also why q.OriginalLanguage is not consulted below for anime.
		if !slices.Contains(genreIDs, animeGenreID) {
			genreIDs = append(append([]int(nil), genreIDs...), animeGenreID)
		}
		params.Set("with_original_language", "ja")
	} else if q.OriginalLanguage != "" {
		params.Set("with_original_language", q.OriginalLanguage)
	}

	if len(genreIDs) > 0 {
		params.Set("with_genres", joinInts(genreIDs))
	}
	if q.YearMin > 0 {
		params.Set(yearParam(q.MediaType, "gte"), fmt.Sprintf("%04d-01-01", q.YearMin))
	}
	if q.YearMax > 0 {
		params.Set(yearParam(q.MediaType, "lte"), fmt.Sprintf("%04d-12-31", q.YearMax))
	}
	// Two orders put noise first unless bounded. By date, TMDB opens with titles
	// announced for decades from now; by rating, with single-vote 10.0s. The date
	// bound only applies when the caller did not name an earlier year itself.
	switch {
	case strings.HasSuffix(sortBy, "_date.desc"):
		today := time.Now().UTC()
		if q.YearMax <= 0 || q.YearMax >= today.Year() {
			params.Set(yearParam(q.MediaType, "lte"), today.Format("2006-01-02"))
		}
		params.Set("vote_count.gte", "10")
	case sortBy == "vote_average.desc":
		params.Set("vote_count.gte", "200")
	}
	if q.MinVote > 0 {
		params.Set("vote_average.gte", strconv.FormatFloat(q.MinVote, 'f', -1, 64))
	}

	key := canonicalKey(path, params)
	return c.pages.get(ctx, key, ttlDiscover, func(fctx context.Context) (Page, error) {
		var raw tmdbList
		if err := c.do(fctx, path, params, &raw); err != nil {
			return Page{}, err
		}
		c.translateRows(fctx, path, params, raw.Results, q.MediaType)
		return pageFromList(raw, q.MediaType, true), nil
	})
}

// Detail returns the full title page.
//
// Request credits and external IDs with the title. Season lookups and any
// missing credits are fetched concurrently after the document arrives.
//
// A failure in ANY sub-request fails the whole Detail rather than returning
// metadata with a silently missing season or an empty cast. Both alternatives are
// worse: an empty cast looks like a data bug to a user, and a detail page whose
// season list is quietly short looks like the show lost its episodes. Errors are
// not cached, so a retry re-fetches everything.
func (c *Client) Detail(ctx context.Context, id ID) (Detail, error) {
	if !id.Type.Valid() {
		return Detail{}, fmt.Errorf("catalog: Detail: invalid media type %q", id.Type)
	}
	if id.TMDBID <= 0 {
		return Detail{}, fmt.Errorf("catalog: Detail: invalid TMDB id %d", id.TMDBID)
	}

	path := fmt.Sprintf("/%s/%d", id.Type.TMDBPath(), id.TMDBID)
	params := url.Values{}
	params.Set("language", languageTag(ctx))

	key := "detail:" + canonicalKey(path, params)
	return c.details.get(ctx, key, ttlDetail, func(fctx context.Context) (Detail, error) {
		return c.fetchDetail(fctx, id, path, params)
	})
}

// FindByExternalID maps an external id (an IMDb "tt…" id, say) onto the TMDB ids
// that claim it.
//
// It is the LAST step of addon-card resolution, and it exists as its own method
// rather than as a lookup inside Detail because TMDB answers external ids with a
// document whose shape is nothing like a detail: four separate result arrays, one
// per kind, and no way to ask "give me whichever kind this is".
//
// Both arrays are returned as separate ID values, already typed, and the CALLER
// picks. That is deliberate: when a card resolves to both a film and a series,
// which one is right is decided by the catalogue the card came from, and picking
// here — by preferring movies, or by preferring whichever array came back
// non-empty first — would silently override the one piece of information that
// actually knows. See handler/addon.go.
//
// No id is a 404 from TMDB, which this client reports as a StatusError; the caller
// treats both "no results" and an error as "unresolved". Errors are not swallowed
// here, because a 429 and a 404 mean different things to an operator.
func (c *Client) FindByExternalID(ctx context.Context, source, externalID string) ([]ID, error) {
	source = strings.TrimSpace(source)
	externalID = strings.TrimSpace(externalID)
	if source == "" || externalID == "" {
		return nil, fmt.Errorf("catalog: FindByExternalID: source and id are required")
	}

	path := "/find/" + url.PathEscape(externalID)
	params := url.Values{}
	params.Set("external_source", source)

	// No cache here on purpose. The result is stored in media_aliases by the caller,
	// which is the durable and shared answer; a second in-process cache would be a
	// second TTL to reason about for a route that is already rate-limited and has a
	// permanent record behind it. This is also why it does not go through
	// c.pages/c.details: those caches are typed to list and detail shapes.
	var raw tmdbFind
	if err := c.do(ctx, path, params, &raw); err != nil {
		return nil, err
	}

	out := make([]ID, 0, len(raw.MovieResults)+len(raw.TVResults))
	for _, r := range raw.MovieResults {
		if r.ID > 0 {
			out = append(out, ID{Type: TypeMovie, TMDBID: r.ID})
		}
	}
	for _, r := range raw.TVResults {
		if r.ID > 0 {
			// TypeSerie, never a made-up "anime": /find cannot tell an anime from any
			// other series, and guessing would put a title on the wrong detail route.
			out = append(out, ID{Type: TypeSerie, TMDBID: r.ID})
		}
	}
	return out, nil
}

// IMDbID resolves a TMDB title id to its IMDb "tt..." identifier via TMDB's
// /{movie|tv}/{id}/external_ids endpoint, cached for 24 hours.
//
// Returns ("", nil) when TMDB has no IMDb id recorded for the title.
func (c *Client) IMDbID(ctx context.Context, id ID) (string, error) {
	if !id.Type.Valid() {
		return "", fmt.Errorf("catalog: IMDbID: invalid media type %q", id.Type)
	}
	if id.TMDBID <= 0 {
		return "", fmt.Errorf("catalog: IMDbID: invalid TMDB id %d", id.TMDBID)
	}

	path := fmt.Sprintf("/%s/%d/external_ids", id.Type.TMDBPath(), id.TMDBID)
	key := "imdb:" + path
	return c.imdbIDs.get(ctx, key, ttlExternalIDs, func(fctx context.Context) (string, error) {
		var raw struct {
			IMDbID string `json:"imdb_id"`
		}
		if err := c.do(fctx, path, nil, &raw); err != nil {
			return "", err
		}
		imdb := strings.TrimSpace(raw.IMDbID)
		if !strings.HasPrefix(imdb, "tt") {
			return "", nil
		}
		return imdb, nil
	})
}

// Similar returns TMDB's recommendation list for a title.
func (c *Client) Similar(ctx context.Context, id ID, page int) (Page, error) {
	if !id.Type.Valid() {
		return Page{}, fmt.Errorf("catalog: Similar: invalid media type %q", id.Type)
	}
	if id.TMDBID <= 0 {
		return Page{}, fmt.Errorf("catalog: Similar: invalid TMDB id %d", id.TMDBID)
	}
	page = clampPage(page)

	path := fmt.Sprintf("/%s/%d/recommendations", id.Type.TMDBPath(), id.TMDBID)
	params := url.Values{}
	params.Set("language", languageTag(ctx))
	params.Set("page", strconv.Itoa(page))

	key := canonicalKey(path, params)
	return c.pages.get(ctx, key, ttlSimilar, func(fctx context.Context) (Page, error) {
		var raw tmdbList
		if err := c.do(fctx, path, params, &raw); err != nil {
			return Page{}, err
		}
		c.translateRows(fctx, path, params, raw.Results, id.Type)
		return pageFromList(raw, id.Type, true), nil
	})
}

// LatestEpisodes returns series with their most recently aired episode, for the
// home page's "new episodes" shelf.
//
// TMDB has no "recently added episodes" endpoint. The closest honest source is
// /tv/on_the_air, which lists shows with an episode airing in the next week, and
// each show's `last_episode_to_air` field. Neither alone is enough: on_the_air
// answers "is this show current", while last_episode_to_air answers "which
// episode was it". Composing them is what turns a list of shows into a list of
// episodes.
//
// The result carries the SERIES id, not an episode id, because that is what a
// click has to open — the detail page, where the episode is one row of the season
// the viewer can then find. An episode has no page of its own in this app.
//
// The whole thing is cached under one key for ttlLatest. It is a fan-out of up to
// latestEpisodesShows+1 requests, so caching per show would only move the cost;
// what bounds the work is the show count and the shared admission semaphore,
// which the fan-out goes through because every sub-request is an ordinary c.do.
//
// A show whose last_episode_to_air is absent is SKIPPED rather than emitted with
// empty episode fields: the shelf exists to say "these episodes are new", and a
// row with no episode name and number 0 says something else entirely. A show
// whose detail fetch fails is skipped for a different reason — one broken show
// must not empty a shelf of twenty — and the failure is not silent either, it
// leaves the show out of a list the caller can compare against the upstream page.
func (c *Client) LatestEpisodes(ctx context.Context, limit int) ([]MediaItem, error) {
	if limit <= 0 || limit > latestEpisodesShows {
		limit = latestEpisodesShows
	}

	// One cache entry for every limit: the underlying set is the first
	// latestEpisodesShows shows of one page, and a caller asking for fewer takes a
	// prefix. Two keys would mean two fan-outs for the same data.
	key := "latest-episodes:" + LanguageOf(ctx) + ":" + strconv.Itoa(latestEpisodesShows)
	pages, err := c.pages.get(ctx, key, ttlLatest, func(fctx context.Context) (Page, error) {
		return c.fetchLatestEpisodes(fctx)
	})
	if err != nil {
		return nil, err
	}
	items := pages.Items
	if len(items) > limit {
		items = items[:limit]
	}
	// A clone, because pages.get already returns one and the caller may keep it;
	// returning a sub-slice of it is safe but making the truncation explicit keeps
	// the caller from seeing a slice whose cap points at rows it did not ask for.
	out := make([]MediaItem, len(items))
	copy(out, items)
	return out, nil
}

// fetchLatestEpisodes is the cached fetcher body for LatestEpisodes.
func (c *Client) fetchLatestEpisodes(ctx context.Context) (Page, error) {
	params := url.Values{}
	params.Set("language", languageTag(ctx))
	params.Set("page", "1")

	var raw tmdbList
	if err := c.do(ctx, "/tv/on_the_air", params, &raw); err != nil {
		return Page{}, err
	}
	c.translateRows(ctx, "/tv/on_the_air", params, raw.Results, TypeSerie)

	shows := raw.Results
	if len(shows) > latestEpisodesShows {
		shows = shows[:latestEpisodesShows]
	}

	// Fetched concurrently but bounded: on_the_air returns 20 shows and the shelf
	// shows a dozen, so twenty sequential detail calls at ~200 ms each would be
	// four seconds of a budget the home page already spends elsewhere.
	type result struct {
		it  MediaItem
		ok  bool
		err error
	}
	results := make([]result, len(shows))
	sem := make(chan struct{}, seasonFetchConcurrency)
	var wg sync.WaitGroup
	for i, show := range shows {
		wg.Add(1)
		go func(i int, show tmdbListItem) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				results[i] = result{err: ctx.Err()}
				return
			}
			var detail tmdbDetail
			dparams := url.Values{}
			dparams.Set("language", languageTag(ctx))
			path := fmt.Sprintf("/tv/%d", show.ID)
			if err := c.do(ctx, path, dparams, &detail); err != nil {
				results[i] = result{err: err}
				return
			}
			last := detail.LastEpisodeToAir
			if last == nil || last.EpisodeNumber == 0 {
				results[i] = result{}
				return
			}
			item := mediaItemFromList(show, TypeSerie)
			// The id must be the SERIES id even when the list row disagreed: the row
			// is what the click opens, and a card that opened the wrong title would
			// be worse than a missing card.
			item.ID = ID{Type: TypeSerie, TMDBID: detail.ID}.String()
			item.EpisodeName = last.Name
			item.EpisodeNumber = last.EpisodeNumber
			item.SeasonNumber = last.SeasonNumber
			if item.Year == "" && last.AirDate != "" {
				item.Year = yearOf(last.AirDate)
			}
			results[i] = result{it: item, ok: true}
		}(i, show)
	}
	wg.Wait()

	// Assembled in on_the_air order, not completion order: TMDB lists these by
	// popularity, and a shelf whose order changes between two identical requests
	// is the kind of instability that reads as a bug.
	items := make([]MediaItem, 0, len(results))
	for _, r := range results {
		if r.err != nil {
			slog.Warn("catalog: latest episodes: a show could not be read",
				"err", r.err)
			continue
		}
		if !r.ok {
			continue
		}
		items = append(items, r.it)
	}
	return Page{
		Items: items,
		Pagination: PaginationInfo{
			Total:     len(items),
			Page:      1,
			PerPage:   tmdbPageSize,
			TotalPage: 1,
			Exact:     false,
		},
	}, nil
}

// Stats reports cache occupancy across the client's caches, as
// (entries, live entries).
//
// An entry that has expired but has not been read or purged yet counts as live
// but stale in the difference between the two numbers, which is the useful
// diagnostic when deciding whether a TTL is too short for real traffic: a large
// gap means entries are expiring before anyone asks for them again.
func (c *Client) Stats() (entries, live int) {
	for _, s := range []struct{ total, live int }{
		statsOf(c.pages.cache),
		statsOf(c.details.cache),
		statsOf(c.genres.cache),
		statsOf(c.imdbIDs.cache),
		statsOf(c.english),
	} {
		entries += s.total
		live += s.live
	}
	return entries, live
}

// statsOf is a small adapter so Stats can sum three differently-typed caches
// without repeating the same pair of calls three times.
func statsOf[T any](c *lruCache[T]) struct{ total, live int } {
	total, live := c.stats()
	return struct{ total, live int }{total, live}
}

// --- detail assembly ---

// fetchDetail runs the sub-requests a Detail needs and maps them into this
// package's types. It is called only from inside the detail flight, so its
// context is the bounded, detached one.
func (c *Client) fetchDetail(ctx context.Context, id ID, path string, params url.Values) (Detail, error) {
	var raw tmdbDetail
	query := url.Values{"append_to_response": {"credits,external_ids"}}
	for key, values := range params {
		query[key] = values
	}
	if err := c.do(ctx, path, query, &raw); err != nil {
		return Detail{}, err
	}
	if ids := raw.ExternalIDs; ids != nil {
		if imdb := strings.TrimSpace(ids.IMDbID); strings.HasPrefix(imdb, "tt") {
			c.imdbIDs.cache.set("imdb:"+path+"/external_ids", imdb, ttlExternalIDs)
		}
	}
	var seasons []Season
	var seasonErr, creditErr error
	var wg sync.WaitGroup
	credits := raw.Credits
	if credits == nil {
		credits = &tmdbCredits{}
		wg.Go(func() { creditErr = c.do(ctx, path+"/credits", params, credits) })
	}
	if id.Type.TMDBPath() == "tv" {
		summary := raw
		wg.Go(func() { seasons, seasonErr = c.fetchSeasons(ctx, id, summary) })
	}
	c.translateDetail(ctx, path, params, &raw, id.Type)
	wg.Wait()
	if creditErr != nil {
		return Detail{}, creditErr
	}
	if seasonErr != nil {
		return Detail{}, seasonErr
	}

	d := Detail{
		MediaItem: mediaItemFromDetail(raw, id.Type),
		Tagline:   raw.Tagline,
		Status:    raw.Status,
		// Non-nil even for a film: the frontend renders seasons.length
		// unconditionally, and `seasons: null` is a TypeError there, not an empty
		// section.
		Seasons: []Season{},
		Cast:    peopleFromCredits(credits.Cast, maxCast),
		Crew:    peopleFromCrew(credits.Crew, maxCrew),
	}

	if id.Type.TMDBPath() == "tv" {
		d.Seasons = seasons
	}
	return d, nil
}

// fetchSeasons fetches every season of a series, four at a time.
//
// Specials (season 0) are excluded unless the show has no numbered seasons at
// all. Showing them alongside the main run puts a 30-episode "Season 0" before
// Season 1 on every long-running anime, where most of the numbered seasons are
// also listed — the viewer is looking for the story, not the extras.
//
// At most maxSeasons seasons are fetched. A 40-season show truncated to the first
// 30 is a documented limit, not a silent bug: the alternative is a detail page
// spending a minute of upstream time in the background while the request that
// triggered it was answered long ago.
func (c *Client) fetchSeasons(ctx context.Context, id ID, raw tmdbDetail) ([]Season, error) {
	eligible := make([]tmdbSeasonSummary, 0, len(raw.Seasons))
	for _, s := range raw.Seasons {
		if s.SeasonNumber == 0 && raw.NumberOfSeasons != 0 {
			continue
		}
		eligible = append(eligible, s)
		if len(eligible) == maxSeasons {
			break
		}
	}

	out := make([]Season, len(eligible))
	sem := make(chan struct{}, seasonFetchConcurrency)
	var (
		wg       sync.WaitGroup
		errOnce  sync.Once
		firstErr error
	)
	for i, s := range eligible {
		out[i] = Season{Number: s.SeasonNumber, Name: s.Name, Episodes: []Episode{}}
		if s.EpisodeCount == 0 {
			// A season with no episodes has nothing to fetch. The row is still
			// listed so the season selector matches what TMDB says exists.
			continue
		}
		wg.Add(1)
		go func(i int, s tmdbSeasonSummary) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				errOnce.Do(func() { firstErr = ctx.Err() })
				return
			}

			params := url.Values{}
			params.Set("language", languageTag(ctx))
			var season tmdbSeason
			path := fmt.Sprintf("/tv/%d/season/%d", id.TMDBID, s.SeasonNumber)
			if err := c.do(ctx, path, params, &season); err != nil {
				errOnce.Do(func() { firstErr = err })
				return
			}
			out[i].Episodes = episodesFromSeason(season)
		}(i, s)
	}
	wg.Wait()
	if firstErr != nil {
		return nil, firstErr
	}
	return out, nil
}

// --- HTTP transport ---

// do performs one GET with bounded retries and decodes the JSON body into out.
//
// params is the caller's query WITHOUT a credential. The v3 key is appended to a
// copy at request time (see requestURL), never to the caller's Values, so the
// canonical form used for the cache key, the error text and the log line is
// credential-free by construction rather than by redaction.
//
// Retry policy, the same for every endpoint:
//   - 429 honours Retry-After in either of its two wire forms; the retry sleeps
//     for the server's own window rather than guessing, because retrying into an
//     open window is how a client gets banned. When the header is absent or
//     unparseable the normal backoff applies.
//   - 5xx and transport errors use exponential backoff with jitter.
//   - Every other 4xx is final: a 400 (bad parameter) or 404 (no such title) does
//     not become true because it was asked again.
func (c *Client) do(ctx context.Context, path string, params url.Values, out any) error {
	return c.doAttempts(ctx, path, params, out, maxAttempts)
}

// doAttempts is do with the attempt cap spelled out, for a request whose answer is
// optional and not worth a retry.
func (c *Client) doAttempts(ctx context.Context, path string, params url.Values, out any, attempts int) error {
	canonical := canonicalKey(path, params)

	var (
		lastErr error
		retryIn time.Duration
	)
	for attempt := 0; attempt < attempts; attempt++ {
		if attempt > 0 {
			wait := retryIn
			if wait <= 0 {
				wait = backoff(attempt)
			}
			if err := sleepCtx(ctx, wait); err != nil {
				return fmt.Errorf("tmdb: %s: retry aborted: %w", canonical, err)
			}
		}
		retryIn = 0

		reqURL, err := c.requestURL(path, params)
		if err != nil {
			return err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
		if err != nil {
			return fmt.Errorf("tmdb: %s: build request: %w", canonical, err)
		}
		req.Header.Set("Accept", "application/json")
		// The bearer never enters the URL, so this branch is also what keeps the
		// credential out of every log line this file could produce.
		if c.token != "" {
			req.Header.Set("Authorization", "Bearer "+c.token)
		}

		countUpstream(ctx)
		resp, err := c.http.Do(req)
		if err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return fmt.Errorf("tmdb: %s: %w", canonical, ctxErr)
			}
			lastErr = err
			slog.Warn("tmdb request failed", "err", err, "endpoint", canonical, "attempt", attempt+1)
			continue
		}

		body, readErr := httputil.ReadBounded(resp.Body, maxResponseBytes)
		resp.Body.Close()
		if readErr != nil {
			// A body over the limit is deterministic: the same request will send the
			// same oversized document, and each retry reads another 4 MiB to learn
			// that again. Only a genuine read failure (a dropped connection mid-body)
			// is worth retrying; the limit itself is final and names the endpoint.
			if errors.Is(readErr, httputil.ErrResponseTooLarge) {
				return fmt.Errorf("tmdb: %s: %w", canonical, readErr)
			}
			lastErr = fmt.Errorf("%s: %w", canonical, readErr)
			slog.Warn("tmdb response unreadable", "err", lastErr, "endpoint", canonical, "attempt", attempt+1)
			continue
		}

		switch {
		case resp.StatusCode >= 200 && resp.StatusCode < 300:
			if err := decodeJSON(body, out); err != nil {
				// A malformed body is not a transient failure the way a 5xx is;
				// retrying would usually decode the same garbage. Report it with the
				// endpoint so the log names the document that was wrong.
				return fmt.Errorf("tmdb: %s: decode response: %w", canonical, err)
			}
			return nil

		case resp.StatusCode == http.StatusTooManyRequests:
			lastErr = &StatusError{StatusCode: resp.StatusCode, URL: canonical, Body: snippet(body)}
			retryIn = parseRetryAfter(resp.Header)
			slog.Warn("tmdb rate limited", "endpoint", canonical, "attempt", attempt+1,
				"retry_after", retryIn.String())

		case resp.StatusCode >= 500:
			lastErr = &StatusError{StatusCode: resp.StatusCode, URL: canonical, Body: snippet(body)}
			slog.Warn("tmdb HTTP error", "status", resp.StatusCode, "attempt", attempt+1, "endpoint", canonical)

		default:
			// 4xx other than 429: final. A 404 for a deleted title or a 400 for an
			// out-of-range page will not change on the next call.
			return &StatusError{StatusCode: resp.StatusCode, URL: canonical, Body: snippet(body)}
		}
	}
	return fmt.Errorf("tmdb: %s: failed after %d attempts: %w", canonical, attempts, lastErr)
}

// requestURL assembles the final URL, adding the v3 key at the last possible
// moment. It is separated from do so that no other code path can build a URL with
// a credential in it by accident.
func (c *Client) requestURL(path string, params url.Values) (string, error) {
	q := make(url.Values, len(params)+1)
	for k, vs := range params {
		q[k] = append([]string(nil), vs...)
	}
	// Never add api_key when a bearer token is configured: one credential per
	// request, and the better one. Sending both would put the v3 key in the URL as
	// well for no benefit.
	if c.token == "" && c.apiKey != "" {
		q.Set("api_key", c.apiKey)
	}
	u := c.baseURL + path
	if encoded := q.Encode(); encoded != "" {
		u += "?" + encoded
	}
	return u, nil
}

// backoff returns the delay before retry number n (1-based): 0.5 s, then 1 s,
// capped, with jitter added so concurrent flights do not retry in lockstep.
func backoff(retry int) time.Duration {
	d := retryBaseDelay << (retry - 1)
	if d > retryMaxDelay || d <= 0 {
		d = retryMaxDelay
	}
	// Jitter only ever adds, so a retry never fires earlier than the intended
	// backoff.
	d += time.Duration(rand.Float64() * jitterFraction * float64(d))
	return d
}

// StatusError is an upstream answer with a non-2xx status.
//
// Exposed so callers can react to a class instead of matching strings: a 404
// means the title does not exist and the page should say so, a 429 means back
// off, a 5xx means the source is having a bad day. URL is the canonical,
// credential-free request; Body is a short excerpt — never the whole document —
// so an error can be logged without pinning a 4 MiB body.
type StatusError struct {
	StatusCode int
	URL        string
	Body       string
}

func (e *StatusError) Error() string {
	if e.Body == "" {
		return fmt.Sprintf("tmdb HTTP %d (%s)", e.StatusCode, e.URL)
	}
	return fmt.Sprintf("tmdb HTTP %d (%s): %s", e.StatusCode, e.URL, e.Body)
}

// IsNotFound reports whether err is TMDB saying the title does not exist.
func IsNotFound(err error) bool {
	var se *StatusError
	return errors.As(err, &se) && se.StatusCode == http.StatusNotFound
}

// IsRateLimited reports whether err is TMDB's 429. The retry loop already honours
// Retry-After; this exists for callers that want to surface "busy, try again"
// instead of "this title is broken".
func IsRateLimited(err error) bool {
	var se *StatusError
	return errors.As(err, &se) && se.StatusCode == http.StatusTooManyRequests
}

// --- helpers ---

// canonicalKey builds the cache key and the log/error form of a request: the path
// plus the query sorted by url.Values.Encode. It never contains a credential,
// because callers pass params before api_key is appended.
func canonicalKey(path string, params url.Values) string {
	if len(params) == 0 {
		return path
	}
	return path + "?" + params.Encode()
}

// clampPage keeps a page number inside TMDB's accepted range. Zero and negatives
// mean "first page" (callers that leave the field unset mean the same thing);
// anything above 500 is answered by TMDB with a 400, so the ceiling is applied
// here rather than becoming a server error on the last page of a browse.
func clampPage(p int) int {
	if p < 1 {
		return 1
	}
	if p > maxPage {
		return maxPage
	}
	return p
}

// yearParam returns the date parameter that carries a year bound for this kind.
// The wrong name is silently ignored by TMDB, which is why this lives in one
// place.
func yearParam(t MediaType, bound string) string {
	if t.TMDBPath() == "tv" {
		return "first_air_date." + bound
	}
	return "primary_release_date." + bound
}

// joinInts renders genre ids the way TMDB's with_genres expects: a comma-separated
// AND list.
func joinInts(xs []int) string {
	parts := make([]string, len(xs))
	for i, x := range xs {
		parts[i] = strconv.Itoa(x)
	}
	return strings.Join(parts, ",")
}

// decodeJSON decodes one JSON document from an already-bounded body.
func decodeJSON(body []byte, out any) error {
	return json.NewDecoder(bytes.NewReader(body)).Decode(out)
}

// snippet trims an error body so an upstream HTML error page cannot bloat every
// log line or error return that carries it.
func snippet(body []byte) string {
	const max = 256
	s := strings.TrimSpace(string(body))
	if len(s) > max {
		return s[:max] + "…"
	}
	return s
}

// parseRetryAfter reads a Retry-After header in either of its two wire forms:
// delta-seconds or an HTTP date. An absent or unparseable value is zero, which
// the caller treats as "use the normal backoff".
func parseRetryAfter(h http.Header) time.Duration {
	v := strings.TrimSpace(h.Get("Retry-After"))
	if v == "" {
		return 0
	}
	if secs, err := strconv.Atoi(v); err == nil {
		if secs < 0 {
			return 0
		}
		return time.Duration(secs) * time.Second
	}
	if when, err := http.ParseTime(v); err == nil {
		if d := time.Until(when); d > 0 {
			return d
		}
	}
	return 0
}

// sleepCtx sleeps unless the context is done first.
func sleepCtx(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// --- upstream documents ---
//
// These mirror only the fields this package consumes. TMDB's documents carry
// dozens more (adult, video, softcore, ...); decoding into a narrow
// struct keeps the mapped result honest about what the catalogue actually uses.

type tmdbList struct {
	Page         int            `json:"page"`
	TotalPages   int            `json:"total_pages"`
	TotalResults int            `json:"total_results"`
	Results      []tmdbListItem `json:"results"`
}

// tmdbListItem is one row of a discover, search or recommendations list. Movie
// and TV documents share the shape but name their title and date fields
// differently, so both spellings are decoded and the mapper picks by kind.
type tmdbListItem struct {
	ID               int     `json:"id"`
	Title            string  `json:"title"`
	Name             string  `json:"name"`
	OriginalTitle    string  `json:"original_title"`
	OriginalName     string  `json:"original_name"`
	OriginalLanguage string  `json:"original_language"`
	Overview         string  `json:"overview"`
	PosterPath       string  `json:"poster_path"`
	BackdropPath     string  `json:"backdrop_path"`
	VoteAverage      float64 `json:"vote_average"`
	VoteCount        int     `json:"vote_count"`
	Popularity       float64 `json:"popularity"`
	ReleaseDate      string  `json:"release_date"`
	FirstAirDate     string  `json:"first_air_date"`
	GenreIDs         []int   `json:"genre_ids"`
}

type tmdbDetail struct {
	Credits     *tmdbCredits `json:"credits"`
	ExternalIDs *struct {
		IMDbID string `json:"imdb_id"`
	} `json:"external_ids"`
	ID              int                 `json:"id"`
	Title           string              `json:"title"`
	Name            string              `json:"name"`
	OriginalTitle   string              `json:"original_title"`
	OriginalName    string              `json:"original_name"`
	Overview        string              `json:"overview"`
	PosterPath      string              `json:"poster_path"`
	BackdropPath    string              `json:"backdrop_path"`
	VoteAverage     float64             `json:"vote_average"`
	VoteCount       int                 `json:"vote_count"`
	Popularity      float64             `json:"popularity"`
	ReleaseDate     string              `json:"release_date"`
	FirstAirDate    string              `json:"first_air_date"`
	Runtime         int                 `json:"runtime"`
	EpisodeRunTime  []int               `json:"episode_run_time"`
	Tagline         string              `json:"tagline"`
	Status          string              `json:"status"`
	Genres          []tmdbGenre         `json:"genres"`
	Seasons         []tmdbSeasonSummary `json:"seasons"`
	NumberOfSeasons int                 `json:"number_of_seasons"`
	// LastEpisodeToAir is what the home page's "new episodes" shelf is built from;
	// null when the show has not aired an episode TMDB can name.
	LastEpisodeToAir *tmdbEpisode `json:"last_episode_to_air"`
}

// tmdbEpisode is one episode, in both the season document's list and the detail
// document's last_episode_to_air field.
type tmdbEpisode struct {
	EpisodeNumber int    `json:"episode_number"`
	SeasonNumber  int    `json:"season_number"`
	Name          string `json:"name"`
	Overview      string `json:"overview"`
	StillPath     string `json:"still_path"`
	AirDate       string `json:"air_date"`
	Runtime       int    `json:"runtime"`
}

// tmdbFind is /find's answer. Only the two VOD arrays are decoded: the endpoint
// also returns person and episode results, and neither can be opened by this
// project's detail route, so decoding them would only create the question of what
// to do with them.
type tmdbFind struct {
	MovieResults []tmdbFindResult `json:"movie_results"`
	TVResults    []tmdbFindResult `json:"tv_results"`
}

type tmdbFindResult struct {
	ID int `json:"id"`
}

type tmdbGenre struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

type tmdbSeasonSummary struct {
	SeasonNumber int    `json:"season_number"`
	Name         string `json:"name"`
	EpisodeCount int    `json:"episode_count"`
}

type tmdbSeason struct {
	Episodes []tmdbEpisode `json:"episodes"`
}

type tmdbCredits struct {
	Cast []tmdbCastMember `json:"cast"`
	Crew []tmdbCrewMember `json:"crew"`
}

type tmdbCastMember struct {
	ID          int    `json:"id"`
	Name        string `json:"name"`
	Character   string `json:"character"`
	ProfilePath string `json:"profile_path"`
	Order       int    `json:"order"`
}

type tmdbCrewMember struct {
	ID          int    `json:"id"`
	Name        string `json:"name"`
	Job         string `json:"job"`
	Department  string `json:"department"`
	ProfilePath string `json:"profile_path"`
}

// --- normalisation ---

// pageFromList maps a TMDB list envelope into Page.
//
// Items is always non-nil, including when the upstream returned no results:
// the frontend reads .items.length and a null there is a crash, not an empty
// shelf. exact says whether the upstream totals describe the items the caller
// will actually see (they do not for a filtered anime search).
func pageFromList(raw tmdbList, t MediaType, exact bool) Page {
	items := make([]MediaItem, 0, len(raw.Results))
	for _, r := range raw.Results {
		items = append(items, mediaItemFromList(r, t))
	}
	return Page{
		Items: items,
		Pagination: PaginationInfo{
			Total:     raw.TotalResults,
			Page:      raw.Page,
			PerPage:   tmdbPageSize,
			LastPage:  raw.TotalPages,
			TotalPage: raw.TotalPages,
			Exact:     exact,
		},
	}
}

// mediaItemFromList maps one list row.
//
// The id is rendered through ID.String(), so it is "tmdb:movie:603" and carries
// the kind with it; a caller cannot hand a series id to the movie endpoint by
// mistaking an integer for a type. The type segment uses this project's kind, not
// TMDB's path, which is why an anime row says "anime" even though it came from
// /discover/tv.
func mediaItemFromList(r tmdbListItem, t MediaType) MediaItem {
	title := r.Title
	original := r.OriginalTitle
	date := r.ReleaseDate
	if t.TMDBPath() == "tv" {
		title = r.Name
		original = r.OriginalName
		date = r.FirstAirDate
	}
	return MediaItem{
		ID:            ID{Type: t, TMDBID: r.ID}.String(),
		Title:         title,
		Type:          t,
		Year:          yearOf(date),
		Poster:        imageURL(r.PosterPath, posterSize),
		Backdrop:      imageURL(r.BackdropPath, backdropSize),
		Overview:      r.Overview,
		VoteAverage:   r.VoteAverage,
		VoteCount:     r.VoteCount,
		Popularity:    r.Popularity,
		ReleaseDate:   date,
		OriginalTitle: original,
		GenreIDs:      nonNilInts(r.GenreIDs),
		Genres:        genreRefsForIDs(r.GenreIDs, t),
	}
}

// mediaItemFromDetail maps the detail document's own fields. Genres here are
// objects with localized labels rather than bare ids, so the labels come from the
// response instead of the static dictionary.
func mediaItemFromDetail(raw tmdbDetail, t MediaType) MediaItem {
	title := raw.Title
	original := raw.OriginalTitle
	date := raw.ReleaseDate
	if t.TMDBPath() == "tv" {
		title = raw.Name
		original = raw.OriginalName
		date = raw.FirstAirDate
	}

	genreIDs := make([]int, 0, len(raw.Genres))
	refs := make([]GenreRef, 0, len(raw.Genres))
	for _, g := range raw.Genres {
		genreIDs = append(genreIDs, g.ID)
		refs = append(refs, genreRef(g.ID, g.Name, t))
	}

	return MediaItem{
		ID:            ID{Type: t, TMDBID: raw.ID}.String(),
		Title:         title,
		Type:          t,
		Year:          yearOf(date),
		Poster:        imageURL(raw.PosterPath, posterSize),
		Backdrop:      imageURL(raw.BackdropPath, backdropSize),
		Overview:      raw.Overview,
		VoteAverage:   raw.VoteAverage,
		VoteCount:     raw.VoteCount,
		Popularity:    raw.Popularity,
		ReleaseDate:   date,
		OriginalTitle: original,
		GenreIDs:      genreIDs,
		Genres:        refs,
		Runtime:       runtimeOf(raw, t),
	}
}

// runtimeOf picks the runtime a card should show.
//
// Movies carry a single runtime. Series carry episode_run_time, an array that is
// often empty for shows TMDB has not measured; the first non-zero entry is the
// useful one, and the array is not indexed blindly because an empty array would
// panic.
func runtimeOf(raw tmdbDetail, t MediaType) int {
	if t.TMDBPath() != "tv" {
		return raw.Runtime
	}
	for _, rt := range raw.EpisodeRunTime {
		if rt > 0 {
			return rt
		}
	}
	return 0
}

// yearOf takes the first four characters of a YYYY-MM-DD date, and returns "" for
// anything shorter. TMDB uses "" for an unannounced title, and slicing that would
// panic.
func yearOf(date string) string {
	if len(date) < 4 {
		return ""
	}
	return date[:4]
}

// imageURL builds an absolute CDN URL, or "" when TMDB has no image. An empty
// path must never become "https://image.tmdb.org/t/p/w500", which is a 404 the
// browser renders as a broken-image icon on every card for a title TMDB has no
// artwork for.
func imageURL(path, size string) string {
	path = strings.TrimSpace(path)
	if path == "" {
		return ""
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return imageBaseURL + size + path
}

// nonNilInts guarantees `[]` rather than `null` in the JSON. GenreIDs is read
// with .length by the UI in the same way Items is.
func nonNilInts(xs []int) []int {
	if xs == nil {
		return []int{}
	}
	return xs
}

// peopleFromCredits maps and caps a credits list. The cap is applied after
// mapping so a nil input still yields an empty non-nil slice.
func peopleFromCredits(cast []tmdbCastMember, limit int) []Person {
	out := make([]Person, 0, len(cast))
	for i, c := range cast {
		if i >= limit {
			break
		}
		out = append(out, Person{
			ID:        c.ID,
			Name:      c.Name,
			Character: c.Character,
			Profile:   imageURL(c.ProfilePath, profileSize),
			Order:     c.Order,
		})
	}
	return out
}

// keyCrewJobs are the credits a title is known by, in billing order.
var keyCrewJobs = []string{"Director", "Screenplay", "Writer", "Story", "Producer", "Director of Photography", "Original Music Composer", "Editor"}

// peopleFromCrew maps and caps a crew list. Crew has no billing order, so Order
// stays zero (it is omitempty in the JSON). TMDB lists crew by department, and
// capping that as-is dropped the director of any large production, so the key
// jobs come first; everyone else keeps TMDB's order.
func peopleFromCrew(crew []tmdbCrewMember, limit int) []Person {
	rank := func(job string) int {
		for i, key := range keyCrewJobs {
			if job == key {
				return i
			}
		}
		return len(keyCrewJobs)
	}
	crew = append([]tmdbCrewMember(nil), crew...)
	sort.SliceStable(crew, func(i, j int) bool { return rank(crew[i].Job) < rank(crew[j].Job) })

	out := make([]Person, 0, len(crew))
	for i, c := range crew {
		if i >= limit {
			break
		}
		out = append(out, Person{
			ID:         c.ID,
			Name:       c.Name,
			Job:        c.Job,
			Department: c.Department,
			Profile:    imageURL(c.ProfilePath, profileSize),
		})
	}
	return out
}

// episodesFromSeason maps one season document. Episodes is non-nil for the same
// reason Seasons is.
func episodesFromSeason(s tmdbSeason) []Episode {
	out := make([]Episode, 0, len(s.Episodes))
	for _, e := range s.Episodes {
		out = append(out, Episode{
			Number:   e.EpisodeNumber,
			Name:     e.Name,
			Overview: e.Overview,
			Still:    imageURL(e.StillPath, stillSize),
			AirDate:  e.AirDate,
			Runtime:  e.Runtime,
		})
	}
	return out
}
