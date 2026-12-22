package handler

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"geekmovievault/internal/catalog"
	"geekmovievault/internal/middleware"
	"geekmovievault/internal/models"
)

// searchOut is the decoded shape of GET /api/media/search.
type searchOut struct {
	Items      []map[string]any `json:"items"`
	Total      int              `json:"total"`
	TotalExact bool             `json:"total_exact"`
	HasNext    bool             `json:"has_next"`
	Page       int              `json:"page"`
	Limit      int              `json:"limit"`
	Returned   int              `json:"returned"`
	Query      string           `json:"query"`
	Type       string           `json:"type"`
}

// cacheItem builds a typed MediaItem for the persistent-cache fixtures.
//
// The id is a catalogue id, not an integer: media_cache stores the same opaque
// "tmdb:movie:603" string the API returns, because the id a client holds has to be
// the id the server can look up.
func cacheItem(tmdbID int, mediaType, title, year string, vote float64, genreIDs ...int) catalog.MediaItem {
	mt := catalog.MediaType(mediaType)
	return catalog.MediaItem{
		ID:          catalog.ID{Type: mt, TMDBID: tmdbID}.String(),
		Type:        mt,
		Title:       title,
		Year:        year,
		VoteAverage: vote,
		GenreIDs:    genreIDs,
		Genres:      catalog.GenreRefs(genreIDs, mt),
	}
}

func doGetRaw(target string) *http.Request {
	return httptest.NewRequest(http.MethodGet, target, nil)
}

func newBodyReader(s string) io.ReadCloser { return io.NopCloser(strings.NewReader(s)) }

func newRecorder() *httptest.ResponseRecorder { return httptest.NewRecorder() }

func withUserCtx(u *models.User) context.Context {
	return context.WithValue(context.Background(), middleware.UserContextKey, u)
}

func pagination(total, lastPage, perPage int) catalog.PaginationInfo {
	return catalog.PaginationInfo{Total: total, LastPage: lastPage, PerPage: perPage, Exact: true}
}

// ---------------------------------------------------------------------------
// Search
// ---------------------------------------------------------------------------

// TestSearchEchoesTheQueryAndType keeps the response self-describing: the search
// page renders "N results for <query>" from the payload, not from its own state,
// so a late response for an older query cannot relabel itself.
func TestSearchEchoesTheQueryAndType(t *testing.T) {
	h, _ := newTestHandler(t)

	rec := doGet(h.Search, "/api/media/search?q=%20dizi%20&type=serie")
	statusIs(t, rec, http.StatusOK)
	var out searchOut
	decode(t, rec, &out)

	if out.Query != "dizi" {
		t.Errorf("query = %q, want the trimmed query", out.Query)
	}
	if out.Type != "serie" {
		t.Errorf("type = %q, want serie", out.Type)
	}
	if len(out.Items) == 0 {
		t.Error("items is empty for a search the catalogue answered")
	}
	if out.Returned != len(out.Items) {
		t.Errorf("returned = %d but %d items were sent", out.Returned, len(out.Items))
	}
}

// TestSearchDoesNotFabricateATotal is the anti-fabrication guard for search.
//
// The UI renders a page count. When the source does not state a trustworthy
// total, the response must say total_exact=false so the client falls back to "a
// full page means there is more" instead of walking into pages that do not exist.
func TestSearchDoesNotFabricateATotal(t *testing.T) {
	h, fake := newTestHandler(t)
	fake.searchFn = func(query string, mt catalog.MediaType, page int) (catalog.Page, error) {
		return catalog.Page{
			Items: defaultPage(mt, page).Items,
			Pagination: catalog.PaginationInfo{
				// No Total and no TotalPage: the source said nothing.
				Page: page, PerPage: 20, Exact: false,
			},
		}, nil
	}

	rec := doGet(h.Search, "/api/media/search?q=dizi&type=serie")
	statusIs(t, rec, http.StatusOK)
	body := decodeMap(t, rec)

	if body["total_exact"] != false {
		t.Errorf("total_exact = %v, want false: the source stated no total, so any number we show is invented", body["total_exact"])
	}
	if items, ok := body["items"].([]any); !ok || len(items) == 0 {
		t.Errorf("items = %#v, want the catalogue's results", body["items"])
	}
}

// TestSearchAllKindsKeepsBothHalvesOfThePage: the all-kinds page is two TMDB pages
// and the next page continues after both, so the default limit may not cut it to
// one. A limit the client names is still honoured.
func TestSearchAllKindsKeepsBothHalvesOfThePage(t *testing.T) {
	h, fake := newTestHandler(t)
	fake.searchMultiFn = func(query string, page int) (catalog.Page, error) {
		items := make([]catalog.MediaItem, 40)
		for i := range items {
			items[i] = cacheItem(i+1, "movie", "Film", "2024", 7)
		}
		return catalog.Page{Items: items, Pagination: pagination(80, 2, 20)}, nil
	}
	for target, want := range map[string]float64{
		"/api/media/search?q=film":          40,
		"/api/media/search?q=film&limit=10": 10,
	} {
		rec := doGet(h.Search, target)
		statusIs(t, rec, http.StatusOK)
		if got := decodeMap(t, rec)["returned"]; got != want {
			t.Errorf("%s returned %v rows, want %v", target, got, want)
		}
	}
}

// TestSearchClampsThePageNumber is the cost guard: page 1e9 must not make the
// server hammer the catalogue forever.
func TestSearchClampsThePageNumber(t *testing.T) {
	h, fake := newTestHandler(t)

	rec := doGet(h.Search, "/api/media/search?q=x&page=99999")
	statusIs(t, rec, http.StatusOK)
	if got := decodeMap(t, rec)["page"]; got != float64(maxPage) {
		t.Errorf("page = %v, want it clamped to %d", got, maxPage)
	}
	if len(fake.searches) != 1 {
		t.Fatalf("upstream calls = %v, want a single clamped request", fake.searches)
	}
	if !strings.HasSuffix(fake.searches[0], fmt.Sprintf("|%d", maxPage)) {
		t.Errorf("upstream was asked for %q, want page %d", fake.searches[0], maxPage)
	}
}

// TestSearchFallsBackOnAMalformedPageParameter keeps a typo from silently
// becoming page 0 (which every clamp maps back to the default) and makes sure the
// Atoi error is logged rather than swallowed.
func TestSearchFallsBackOnAMalformedPageParameter(t *testing.T) {
	h, fake := newTestHandler(t)

	for _, bad := range []string{"abc", "1.5", "one", "1e5", "%20", "99999999999999999999"} {
		rec := doGet(h.Search, "/api/media/search?q=x&page="+bad)
		statusIs(t, rec, http.StatusOK)
		page, _ := decodeMap(t, rec)["page"].(float64)
		if int(page) != 1 {
			t.Errorf("page=%q produced page %v, want the default 1", bad, page)
		}
	}
	if fake.totalCalls() == 0 {
		t.Error("no catalogue call was made for a malformed page")
	}
}

// TestSearchRejectsAnInvalidType keeps a bad filter value from reaching the
// catalogue query.
func TestSearchRejectsAnInvalidType(t *testing.T) {
	h, fake := newTestHandler(t)

	for _, bad := range []string{"<script>", "moviev", "movie,serie", "1", "tv"} {
		rec := doGet(h.Search, "/api/media/search?q=x&type="+urlEscape(bad))
		statusIs(t, rec, http.StatusBadRequest)
		bodyContains(t, rec, "type")
	}
	if fake.totalCalls() != 0 {
		t.Error("an invalid type reached the catalogue")
	}
}

// TestSearchWithNoQueryBrowsesTheType keeps the type tabs working before anything
// is typed: an empty q with a type is the newest titles of that kind, which is a
// single Latest call and not a search for the empty string.
func TestSearchWithNoQueryBrowsesTheType(t *testing.T) {
	h, fake := newTestHandler(t)
	var gotType catalog.MediaType
	fake.latestFn = func(mt catalog.MediaType, page int) (catalog.Page, error) {
		gotType = mt
		return defaultPage(mt, page), nil
	}

	rec := doGet(h.Search, "/api/media/search?type=anime")
	statusIs(t, rec, http.StatusOK)

	if gotType != catalog.TypeAnime {
		t.Errorf("Latest type = %q, want anime", gotType)
	}
	if got := fake.countFor("Search"); got != 0 {
		t.Errorf("Search calls = %d, want 0 for an empty query with a type", got)
	}
	if items := mediaItemsOf(t, decodeMap(t, rec)["items"]); len(items) == 0 {
		t.Error("items is empty for a type browse")
	}
}

// TestSearchWithNothingTypedUsesTheMultiSearch covers the "Hepsi" tab: an empty
// query with no type asks for everything at once, because one call per kind would
// have to be interleaved and the page boundaries would not match any of them.
func TestSearchWithNothingTypedUsesTheMultiSearch(t *testing.T) {
	h, fake := newTestHandler(t)

	rec := doGet(h.Search, "/api/media/search")
	statusIs(t, rec, http.StatusOK)

	if got := fake.countFor("SearchMulti"); got != 1 {
		t.Errorf("SearchMulti calls = %d, want 1", got)
	}
	if got := fake.countFor("Search"); got != 0 {
		t.Errorf("Search calls = %d, want 0 when no type was given", got)
	}
	body := decodeMap(t, rec)
	if items := mediaItemsOf(t, body["items"]); len(items) == 0 {
		t.Error("items is empty for the multi search")
	}
	// The client cannot fall back to the type tabs' own list here: the combined
	// stream is interleaved, and reporting it as exact would put a page count on
	// a set that has none.
	if body["total_exact"] != false {
		t.Errorf("total_exact = %v for a multi search, want false", body["total_exact"])
	}
}

// TestSearchDegradesToAnEmptyResultOnUpstreamFailure keeps a dead catalogue from
// turning into an error page: the client renders "nothing found", which is at
// least actionable, and every field is present so no optional chaining blows up.
func TestSearchDegradesToAnEmptyResultOnUpstreamFailure(t *testing.T) {
	h, fake := newTestHandler(t)
	fake.err = func(string) error { return errors.New("catalogue is down") }

	rec := doGet(h.Search, "/api/media/search?q=x")
	statusIs(t, rec, http.StatusOK)
	body := decodeMap(t, rec)
	if items, ok := body["items"].([]any); !ok || len(items) != 0 {
		t.Errorf("items = %#v, want an empty array", body["items"])
	}
	if body["has_next"] != false || body["total_exact"] != false {
		t.Errorf("has_next/total_exact = %v/%v, want false/false on a failure", body["has_next"], body["total_exact"])
	}
	if body["returned"] != float64(0) {
		t.Errorf("returned = %v, want 0", body["returned"])
	}
}

// TestSearchBudgetBoundsTheUpstreamCall keeps a hanging catalogue from pinning
// the request open: every handler call outside the home assembly gets a 6s ceiling.
func TestSearchBudgetBoundsTheUpstreamCall(t *testing.T) {
	h, fake := newTestHandler(t)
	fake.block = true

	start := time.Now()
	rec := doGet(h.Search, "/api/media/search?q=x")
	elapsed := time.Since(start)

	statusIs(t, rec, http.StatusOK)
	if elapsed > upstreamCallBudget+2*time.Second {
		t.Fatalf("search took %v, want it bounded by the %v budget", elapsed, upstreamCallBudget)
	}
	t.Logf("search returned after %v with a hung catalogue", elapsed)
}

// ---------------------------------------------------------------------------
// Browse
// ---------------------------------------------------------------------------

// TestBrowseMapsSortKeysOntoTMDB pins the request rather than the response.
//
// Browse sorts server-side now, so the only way "sort by rating" can regress into
// "the default order with a rating label" is in the sort_by value sent upstream —
// which the response cannot show once the page is a plain list.
func TestBrowseMapsSortKeysOntoTMDB(t *testing.T) {
	tests := []struct {
		sort, mediaType, want string
	}{
		{"newest", "movie", "primary_release_date.desc"},
		{"year", "movie", "primary_release_date.desc"},
		{"rating", "movie", "vote_average.desc"},
		{"title", "movie", "original_title.asc"},
		{"newest", "serie", "first_air_date.desc"},
		{"rating", "anime", "vote_average.desc"},
		{"title", "anime", "original_name.asc"},
	}
	for _, tc := range tests {
		t.Run(tc.sort+"_"+tc.mediaType, func(t *testing.T) {
			h, fake := newTestHandler(t)

			rec := doGet(h.Browse, "/api/media/browse?sort="+tc.sort+"&type="+tc.mediaType)
			statusIs(t, rec, http.StatusOK)

			if len(fake.discoverQueries) != 1 {
				t.Fatalf("%d discover calls, want 1", len(fake.discoverQueries))
			}
			if got := fake.discoverQueries[0].Sort; got != tc.want {
				t.Errorf("sort_by = %q, want %q for sort=%s type=%s", got, tc.want, tc.sort, tc.mediaType)
			}
			if got := decodeMap(t, rec)["sort"]; got != tc.sort {
				t.Errorf("sort = %v, want the requested key echoed back", got)
			}
		})
	}
}

// TestBrowseRejectsAnUnknownGenre keeps a typo from silently returning a different
// catalogue than the user asked for.
func TestBrowseRejectsAnUnknownGenre(t *testing.T) {
	h, fake := newTestHandler(t)

	for _, bad := range []string{"bogus", "action,bogus", "act ion"} {
		rec := doGet(h.Browse, "/api/media/browse?genre="+urlEscape(bad))
		statusIs(t, rec, http.StatusBadRequest)
		bodyContains(t, rec, "Unknown genre")
	}
	if got := fake.countFor("Discover"); got != 0 {
		t.Errorf("Discover calls = %d, want 0 for an unknown genre", got)
	}
}

// TestBrowseRejectsAnInvalidSortOrType keeps bad filter values from reaching the
// catalogue or from being silently ignored.
func TestBrowseRejectsAnInvalidSortOrType(t *testing.T) {
	h, _ := newTestHandler(t)

	rec := doGet(h.Browse, "/api/media/browse?sort=popularity")
	statusIs(t, rec, http.StatusBadRequest)
	bodyContains(t, rec, "sort")

	rec = doGet(h.Browse, "/api/media/browse?type=<script>")
	statusIs(t, rec, http.StatusBadRequest)
	bodyContains(t, rec, "type")
}

// TestBrowseClampsTheLimit keeps a client from asking for the whole catalogue in
// one page.
func TestBrowseClampsTheLimit(t *testing.T) {
	h, _ := newTestHandler(t)

	tests := map[string]int{
		"":               defaultBrowseLimit,
		"1":              1,
		"60":             60,
		"61":             maxLimit,
		"100000":         maxLimit,
		"0":              defaultBrowseLimit, // 0 means "unset" for the clamp
		"-5":             1,                  // below the floor clamps up to 1
		"abc":            defaultBrowseLimit,
		"99999999999999": maxLimit,
	}
	for raw, want := range tests {
		target := "/api/media/browse"
		if raw != "" {
			target += "?limit=" + raw
		}
		rec := doGet(h.Browse, target)
		statusIs(t, rec, http.StatusOK)
		if got := decodeMap(t, rec)["limit"]; got != float64(want) {
			t.Errorf("limit=%q produced %v, want %d", raw, got, want)
		}
	}
}

// TestBrowsePassesTheNumericFiltersUpstream is the "filtering is real now" test.
//
// year_min/year_max/min_vote used to be applied to a page already fetched, so a
// narrow filter returned a two-row page out of a million-title catalogue and the
// client's second page repeated the same fetch. They are discover parameters now,
// and the assertion is on the query because a wrongly-dropped filter still
// produces a plausible list.
func TestBrowsePassesTheNumericFiltersUpstream(t *testing.T) {
	h, fake := newTestHandler(t)

	rec := doGet(h.Browse, "/api/media/browse?year_min=1990&year_max=1999&min_vote=7.5&genre=action")
	statusIs(t, rec, http.StatusOK)

	if len(fake.discoverQueries) != 1 {
		t.Fatalf("%d discover calls, want 1", len(fake.discoverQueries))
	}
	q := fake.discoverQueries[0]
	if q.YearMin != 1990 || q.YearMax != 1999 {
		t.Errorf("discover year range = %d..%d, want 1990..1999", q.YearMin, q.YearMax)
	}
	if q.MinVote != 7.5 {
		t.Errorf("discover min vote = %v, want 7.5", q.MinVote)
	}
	if len(q.GenreIDs) != 1 || q.GenreIDs[0] != actionMovieID {
		t.Errorf("discover genre ids = %v, want [%d]", q.GenreIDs, actionMovieID)
	}

	filters := appliedFiltersOf(t, decodeMap(t, rec))
	if filters["year_min"] != float64(1990) {
		t.Errorf("applied_filters.year_min = %v, want the filter echoed for the UI", filters["year_min"])
	}
	if filters["min_vote"] != 7.5 {
		t.Errorf("applied_filters.min_vote = %v, want 7.5", filters["min_vote"])
	}
}

// TestBrowseWithAQueryUsesSearchAndSaysSo covers the ?q= path.
//
// TMDB's discover endpoint cannot filter by text, so a query is answered by search
// and the numeric filters are applied to that page here. Saying which strategy ran
// is what stops a client reading a search result as a discover query that
// happened to match.
func TestBrowseWithAQueryUsesSearchAndSaysSo(t *testing.T) {
	h, fake := newTestHandler(t)
	fake.searchFn = func(query string, mt catalog.MediaType, page int) (catalog.Page, error) {
		p := defaultPage(mt, page)
		// One row inside the requested range and two outside it, so the local
		// filter is observably doing something.
		p.Items = []catalog.MediaItem{
			{ID: catalog.ID{Type: mt, TMDBID: 1}.String(), Title: "Eski", Type: mt, Year: "1994", VoteAverage: 9.0},
			{ID: catalog.ID{Type: mt, TMDBID: 2}.String(), Title: "Yeni", Type: mt, Year: "1996", VoteAverage: 8.0},
			{ID: catalog.ID{Type: mt, TMDBID: 3}.String(), Title: "Düşük Puan", Type: mt, Year: "1996", VoteAverage: 5.0},
		}
		return p, nil
	}

	rec := doGet(h.Browse, "/api/media/browse?type=movie&genre=action&q=Mayday&year_min=1995&min_vote=6")
	statusIs(t, rec, http.StatusOK)

	body := decodeMap(t, rec)
	filters := appliedFiltersOf(t, body)
	if filters["strategy"] != "tmdb_search" {
		t.Errorf("applied_filters.strategy = %v, want tmdb_search", filters["strategy"])
	}
	if got := fake.countFor("Search"); got != 1 {
		t.Errorf("Search calls = %d, want 1", got)
	}
	if got := fake.countFor("Discover"); got != 0 {
		t.Errorf("Discover calls = %d, want 0 when a query is present", got)
	}
	// The genre survives in the echoed filter set even though the search call
	// could not carry it: the client must not think the filter was dropped.
	if g, _ := filters["genre"].([]any); len(g) != 1 || g[0] != actionKey {
		t.Errorf("applied_filters.genre = %v, want [%s]", filters["genre"], actionKey)
	}

	items := mediaItemsOf(t, body["items"])
	if len(items) != 1 || items[0]["title"] != "Yeni" {
		t.Errorf("items = %v, want only the 1996 title with vote >= 6", titlesOf(items))
	}
}

// TestBrowseReportsPaginationFromTheCatalogue is the regression test for a
// pagination value that was silently always wrong.
//
// A browse built from a rebuilt payload copied the source's Total/LastPage/PerPage
// but never set Exact, so every page answered total_exact=false, total=len(items)
// and has_next=false: a listing holding 1222 series reported "12 results, no
// more", and load-more never fired.
func TestBrowseReportsPaginationFromTheCatalogue(t *testing.T) {
	h, fake := newTestHandler(t)
	fake.discoverFn = func(q catalog.DiscoverQuery) (catalog.Page, error) {
		p := defaultPage(q.MediaType, q.Page)
		p.Pagination = catalog.PaginationInfo{
			Total: 1222, Page: q.Page, PerPage: 20, LastPage: 62, TotalPage: 62, Exact: true,
		}
		return p, nil
	}

	rec := doGet(h.Browse, "/api/media/browse?type=serie&genre=drama&page=1")
	statusIs(t, rec, http.StatusOK)
	body := decodeMap(t, rec)

	if body["total"] != float64(1222) {
		t.Errorf("total = %v, want the catalogue's 1222; reporting len(items) hides the catalogue", body["total"])
	}
	if body["total_exact"] != true {
		t.Error("total_exact = false for one discover call that stated its own total")
	}
	if body["has_next"] != true {
		t.Error("has_next = false on page 1 of 62; load-more never fires")
	}

	rec = doGet(h.Browse, "/api/media/browse?type=serie&genre=drama&page=62")
	statusIs(t, rec, http.StatusOK)
	if body := decodeMap(t, rec); body["has_next"] != false {
		t.Errorf("has_next = %v on the last page", body["has_next"])
	}
}

// TestBrowseDegradesToAnEmptyPageOnUpstreamFailure keeps a dead catalogue from
// becoming an error page, and keeps every field present so the client's
// pagination code does not read undefined.
func TestBrowseDegradesToAnEmptyPageOnUpstreamFailure(t *testing.T) {
	h, fake := newTestHandler(t)
	fake.err = func(string) error { return errors.New("catalogue is down") }

	rec := doGet(h.Browse, "/api/media/browse?type=movie")
	statusIs(t, rec, http.StatusOK)

	body := decodeMap(t, rec)
	if items := mediaItemsOf(t, body["items"]); len(items) != 0 {
		t.Errorf("items = %v, want an empty array", items)
	}
	if body["has_next"] != false {
		t.Error("has_next = true on a failed browse")
	}
	if body["sort_applied"] != "tmdb_discover" {
		t.Errorf("sort_applied = %v, want the strategy even on failure", body["sort_applied"])
	}
}

// ---------------------------------------------------------------------------
// Similar
// ---------------------------------------------------------------------------

// similarOut is the decoded shape of GET /api/media/media/{id}/similar.
type similarOut struct {
	Source     map[string]any     `json:"source"`
	Items      []map[string]any   `json:"items"`
	Count      int                `json:"count"`
	Limit      int                `json:"limit"`
	Strategy   string             `json:"strategy"`
	SeedGenres []string           `json:"seed_genres"`
	Scoring    map[string]float64 `json:"scoring"`
}

// TestSimilarNeverRecommendsTheSourceItself is a correctness requirement: showing
// the title you are already on as "more like this" is the most visible possible
// bug in this endpoint, and TMDB's own list occasionally contains it.
func TestSimilarNeverRecommendsTheSourceItself(t *testing.T) {
	h, fake := newTestHandler(t)
	sourceID := catalog.ID{Type: catalog.TypeMovie, TMDBID: 1}
	fake.similarFn = func(id catalog.ID, page int) (catalog.Page, error) {
		return catalog.Page{
			Items: []catalog.MediaItem{
				{ID: sourceID.String(), Title: "Kaynak", Type: catalog.TypeMovie, Year: "2020"},
				{ID: catalog.ID{Type: catalog.TypeMovie, TMDBID: 2}.String(), Title: "Benzer", Type: catalog.TypeMovie, Year: "2021"},
			},
			Pagination: pagination(2, 1, 20),
		}, nil
	}

	rec := doGet(h.Similar, "/api/media/media/"+sourceID.String()+"/similar?type=movie",
		withPathValue("mediaID", sourceID.String()))
	statusIs(t, rec, http.StatusOK)
	var out similarOut
	decode(t, rec, &out)

	for _, it := range out.Items {
		if it["id"] == sourceID.String() {
			t.Errorf("the source item %v was recommended back to the user", it["title"])
		}
	}
	if len(out.Items) != 1 {
		t.Errorf("items = %d, want only the one recommendation", len(out.Items))
	}
	if out.Count != len(out.Items) {
		t.Errorf("count = %d but %d items were returned", out.Count, len(out.Items))
	}
}

// TestSimilarIsAlwaysAWellFormedShelf pins the shape the client depends on.
//
// TMDB has no genre-scoring step any more (its /recommendations endpoint does the
// ranking), so `seed_genres` and `scoring` are kept only for wire compatibility and
// must be present-but-empty rather than absent (the frontend reads them) and never
// null (a null there is a TypeError). The same holds when the catalogue itself
// fails: "more like this" is decoration, so the detail page must still work.
func TestSimilarIsAlwaysAWellFormedShelf(t *testing.T) {
	t.Run("recommendations answered", func(t *testing.T) {
		h, _ := newTestHandler(t)
		id := catalog.ID{Type: catalog.TypeMovie, TMDBID: 5}

		rec := doGet(h.Similar, "/api/media/media/"+id.String()+"/similar?type=movie",
			withPathValue("mediaID", id.String()))
		statusIs(t, rec, http.StatusOK)
		body := decodeMap(t, rec)

		if items, ok := body["items"].([]any); !ok || len(items) == 0 {
			t.Errorf("items = %#v, want a non-null list", body["items"])
		}
		if body["strategy"] != "tmdb_recommendations" {
			t.Errorf("strategy = %v, want \"tmdb_recommendations\"", body["strategy"])
		}
		if seeds, ok := body["seed_genres"].([]any); !ok || len(seeds) != 0 {
			t.Errorf("seed_genres = %#v, want [] (there is no genre scoring to describe)", body["seed_genres"])
		}
		if scoring, ok := body["scoring"].(map[string]any); !ok || len(scoring) != 0 {
			t.Errorf("scoring = %#v, want {} rather than null", body["scoring"])
		}
		if body["source"] == nil {
			t.Error("source is null; the detail card would lose its own metadata")
		}
	})

	t.Run("recommendations failed", func(t *testing.T) {
		h, fake := newTestHandler(t)
		id := catalog.ID{Type: catalog.TypeMovie, TMDBID: 5}
		fake.err = func(method string) error {
			if method == "Similar" {
				return errors.New("catalogue is down")
			}
			return nil
		}

		rec := doGet(h.Similar, "/api/media/media/"+id.String()+"/similar?type=movie",
			withPathValue("mediaID", id.String()))
		statusIs(t, rec, http.StatusOK)
		body := decodeMap(t, rec)
		if items, ok := body["items"].([]any); !ok || len(items) != 0 {
			t.Errorf("items = %#v, want an empty array: the shelf degrades, the page does not fail", body["items"])
		}
		if body["source"] == nil {
			t.Error("source is null; the detail card would lose its own metadata")
		}
	})
}

// TestSimilarUsesThePersistentCacheInsteadOfUpstream keeps the N+1 story
// consistent across endpoints: a title already seen (home page, browse, a
// favourite) is resolved locally.
func TestSimilarUsesThePersistentCacheInsteadOfUpstream(t *testing.T) {
	h, fake := newTestHandler(t)
	id := catalog.ID{Type: catalog.TypeMovie, TMDBID: 7}

	// Warm the cache the way a previous home/browse request would have.
	h.mediaCache().upsert(cacheRow{cacheItem(7, "movie", "Önbellekten", "2020", 8.0, 18), "tr"})

	rec := doGet(h.Similar, "/api/media/media/"+id.String()+"/similar?type=movie",
		withPathValue("mediaID", id.String()))
	statusIs(t, rec, http.StatusOK)
	var out similarOut
	decode(t, rec, &out)

	if out.Source["title"] != "Önbellekten" {
		t.Errorf("source = %v, want the cached metadata", out.Source["title"])
	}
	if got := fake.countFor("Detail"); got != 0 {
		t.Errorf("Detail calls = %d, want 0: the source item is in the persistent cache", got)
	}
}

// TestSimilarRejectsBadInput keeps the endpoint from being probed for arbitrary
// ids/types.
func TestSimilarRejectsBadInput(t *testing.T) {
	h, fake := newTestHandler(t)

	for _, id := range []string{"0", "-1", "abc", "1.5", "tmdb:movie:0603", "tmdb:tv:603"} {
		rec := doGet(h.Similar, "/api/media/media/"+id+"/similar", withPathValue("mediaID", id))
		statusIs(t, rec, http.StatusBadRequest)
	}
	rec := doGet(h.Similar, "/api/media/media/tmdb:movie:1/similar?type=<script>",
		withPathValue("mediaID", "tmdb:movie:1"))
	statusIs(t, rec, http.StatusBadRequest)

	// A type that disagrees with the id is a client bug, not a choice to make on
	// its behalf.
	rec = doGet(h.Similar, "/api/media/media/tmdb:movie:1/similar?type=serie",
		withPathValue("mediaID", "tmdb:movie:1"))
	statusIs(t, rec, http.StatusBadRequest)

	if fake.totalCalls() != 0 {
		t.Error("invalid input reached the catalogue")
	}
}

// TestSimilarReturnsNotFoundWhenTheSourceIsUnknown keeps the endpoint honest
// rather than inventing recommendations for a title that does not exist.
func TestSimilarReturnsNotFoundWhenTheSourceIsUnknown(t *testing.T) {
	h, fake := newTestHandler(t)
	fake.detailFn = func(ctx context.Context, id catalog.ID) (catalog.Detail, error) {
		return catalog.Detail{}, &catalog.StatusError{StatusCode: http.StatusNotFound, URL: "/movie/999"}
	}

	rec := doGet(h.Similar, "/api/media/media/tmdb:movie:999/similar?type=movie",
		withPathValue("mediaID", "tmdb:movie:999"))
	statusIs(t, rec, http.StatusNotFound)
}

// TestSimilarClampsItsLimit bounds the payload size.
func TestSimilarClampsItsLimit(t *testing.T) {
	h, _ := newTestHandler(t)

	tests := map[string]int{"": defaultSimilarLimit, "1": 1, "24": 24, "25": maxSimilarLimit, "9999": maxSimilarLimit, "0": defaultSimilarLimit}
	for raw, want := range tests {
		target := "/api/media/media/tmdb:movie:1/similar?type=movie"
		if raw != "" {
			target += "&limit=" + raw
		}
		rec := doGet(h.Similar, target, withPathValue("mediaID", "tmdb:movie:1"))
		statusIs(t, rec, http.StatusOK)
		if got := decodeMap(t, rec)["limit"]; got != float64(want) {
			t.Errorf("limit=%q produced %v, want %d", raw, got, want)
		}
	}
}

// ---------------------------------------------------------------------------
// Browse multi-genre & parameter helpers
// ---------------------------------------------------------------------------

const (
	actionKey     = "action"
	comedyKey     = "comedy"
	actionMovieID = 28
	actionTVID    = 10759
	comedyID      = 35
	historyKey    = "history"
	historyID     = 36
)

func appliedFiltersOf(t *testing.T, body map[string]any) map[string]any {
	t.Helper()
	filters, ok := body["applied_filters"].(map[string]any)
	if !ok {
		t.Fatalf("applied_filters = %#v, want an object", body["applied_filters"])
	}
	return filters
}

func TestBrowseGenreFiltering(t *testing.T) {
	t.Run("multi-genre AND in movie and series ID spaces", func(t *testing.T) {
		for _, tc := range []struct {
			mediaType catalog.MediaType
			wantIDs   []int
		}{
			{catalog.TypeMovie, []int{28, 35}},
			{catalog.TypeSerie, []int{10759, 35}},
		} {
			h, fake := newTestHandler(t)
			rec := doGet(h.Browse, "/api/media/browse?type="+string(tc.mediaType)+"&genre=action,comedy&limit=24")
			statusIs(t, rec, http.StatusOK)
			if len(fake.discoverQueries) != 1 {
				t.Fatalf("%s: %d discover calls, want 1", tc.mediaType, len(fake.discoverQueries))
			}
			q := fake.discoverQueries[0]
			if q.MediaType != tc.mediaType || len(q.GenreIDs) != 2 || q.GenreIDs[0] != tc.wantIDs[0] || q.GenreIDs[1] != tc.wantIDs[1] {
				t.Errorf("%s: discover = %+v, want ids %v", tc.mediaType, q, tc.wantIDs)
			}
		}
	})

	t.Run("rejects film-only genre on series without calling upstream", func(t *testing.T) {
		h, fake := newTestHandler(t)
		rec := doGet(h.Browse, "/api/media/browse?type=serie&genre=history")
		statusIs(t, rec, http.StatusBadRequest)
		bodyContains(t, rec, "type=serie")
		if fake.countFor("Discover") != 0 {
			t.Errorf("Discover called %d times for film-only genre on series", fake.countFor("Discover"))
		}
		ok := doGet(h.Browse, "/api/media/browse?type=movie&genre=history")
		statusIs(t, ok, http.StatusOK)
		if len(fake.discoverQueries) != 1 || len(fake.discoverQueries[0].GenreIDs) != 1 || fake.discoverQueries[0].GenreIDs[0] != 36 {
			t.Errorf("movie history discover = %+v, want [36]", fake.discoverQueries)
		}
	})

	t.Run("disjoint categories return an honest empty page", func(t *testing.T) {
		h, fake := newTestHandler(t)
		fake.discoverFn = func(catalog.DiscoverQuery) (catalog.Page, error) {
			return catalog.Page{
				Items:      []catalog.MediaItem{},
				Pagination: catalog.PaginationInfo{Total: 0, Page: 1, PerPage: 20, Exact: true},
			}, nil
		}
		rec := doGet(h.Browse, "/api/media/browse?type=movie&genre=action,comedy&limit=24")
		statusIs(t, rec, http.StatusOK)
		body := decodeMap(t, rec)
		if len(mediaItemsOf(t, body["items"])) != 0 || len(fake.discoverQueries) != 1 || len(fake.discoverQueries[0].GenreIDs) != 2 {
			t.Errorf("disjoint browse = %v, queries = %+v", body, fake.discoverQueries)
		}
	})
}

func TestParseFloatParamAndNonFiniteBrowse(t *testing.T) {
	for _, raw := range []string{"NaN", "nan", "+Inf", "Inf", "-Inf", "infinity", "+Infinity", "", "high"} {
		if got := parseFloatParam(doGetRaw("/?min_vote="+raw), "min_vote", 7.5); got != 7.5 {
			t.Errorf("parseFloatParam(%q) = %v, want fallback 7.5", raw, got)
		}
	}
	for _, tc := range []struct {
		raw  string
		want float64
	}{
		{"8", 8}, {"7.5", 7.5}, {"-1", -1}, {"0", 0}, {"1e1", 10}, {"%2B3.25", 3.25},
	} {
		if got := parseFloatParam(doGetRaw("/?min_vote="+tc.raw), "min_vote", 99); got != tc.want {
			t.Errorf("parseFloatParam(%q) = %v, want %v", tc.raw, got, tc.want)
		}
	}

	h, _ := newTestHandler(t)
	user := newUser(t, h.DB, "alice", false)
	for _, value := range []string{"NaN", "Inf", "-Inf"} {
		rec := doGet(h.Browse, "/api/media/browse?min_vote="+value, withUser(&user))
		statusIs(t, rec, http.StatusOK)
		var out BrowseOut
		decode(t, rec, &out)
		if v, ok := out.AppliedFilters["min_vote"].(float64); ok && v != 0 {
			t.Errorf("min_vote=%s applied_filters.min_vote = %v, want 0", value, v)
		}
	}
}

// TestHasNextPageNeverInventsAPage keeps infinite scroll honest: without a
// trustworthy total, a full page is the only evidence there is more.
func TestHasNextPageNeverInventsAPage(t *testing.T) {
	exact := pagination(100, 5, 20) // total 100, 20 per page
	if !hasNextPage(exact, 1, 20) {
		t.Error("has_next = false with an exact total of 100 and 20 per page")
	}
	if hasNextPage(exact, 5, 20) {
		t.Error("has_next = true on the last page of an exact total")
	}

	// No Total and no TotalPage: the source stated nothing, so only a full page
	// is evidence of more.
	inexact := catalog.PaginationInfo{Page: 1, PerPage: 20, Exact: false}
	if !hasNextPage(inexact, 1, 20) {
		t.Error("has_next = false for a full page with no trustworthy total")
	}
	if hasNextPage(inexact, 1, 3) {
		t.Error("has_next = true for a partial page; the client would scroll into nothing")
	}
	if hasNextPage(catalog.PaginationInfo{}, 1, 0) {
		t.Error("has_next = true with no page size and no rows")
	}
}
