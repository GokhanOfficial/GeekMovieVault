package handler

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"geekmovievault/internal/catalog"
	"geekmovievault/internal/httputil"
	"geekmovievault/internal/models"
)

// --- Genres ---

// GenresOut is the response of GET /api/media/genres.
type GenresOut struct {
	Genres  []modelsGenreOut `json:"genres"`
	Count   int              `json:"count"`
	Source  string           `json:"source"`
	Version string           `json:"version"`
}

// modelsGenreOut is one row of the genre menu.
//
// It is a handler type rather than models.Genre so the wire shape is decided
// here: `movie_id` and `tv_id` replace the old `upstream_id`/`probe_state` pair,
// and `tv_id` is omitted entirely when the genre does not exist in TMDB's TV id
// space (there is nothing to probe any more — the list is fixed).
type modelsGenreOut struct {
	Key       string `json:"key"`
	MovieID   int    `json:"movie_id"`
	TVID      *int   `json:"tv_id,omitempty"`
	LabelTR   string `json:"label_tr"`
	Icon      string `json:"icon"`
	Group     string `json:"group"`
	SortOrder int    `json:"sort_order"`
	Enabled   bool   `json:"enabled"`
	UpdatedAt string `json:"updated_at,omitempty"`
}

func genreOut(g models.Genre) modelsGenreOut {
	return modelsGenreOut{
		Key:       g.Key,
		MovieID:   g.MovieID,
		TVID:      g.TVID,
		LabelTR:   g.LabelTR,
		Icon:      g.Icon,
		Group:     g.Group,
		SortOrder: g.SortOrder,
		Enabled:   g.Enabled,
		UpdatedAt: g.UpdatedAt,
	}
}

// Genres handles GET /api/media/genres
//
// This is the endpoint that makes every category reachable: the dictionary is the
// genres table merged with the catalogue's own list, so a category the operator
// disabled is hidden and every category the catalogue knows is present.
func (h *Handler) Genres(w http.ResponseWriter, r *http.Request) {
	snap := h.genres(r.Context())
	all := h.visibleGenres(r.Context())

	// An empty result means every category has been disabled. Serve the full
	// dictionary anyway so the menu is never blank, and say so in the payload.
	source := snap.source
	if len(all) == 0 {
		source = "tmdb"
		all = snap.ordered
	}

	out := make([]modelsGenreOut, 0, len(all))
	for _, g := range all {
		out = append(out, genreOut(g))
	}

	httputil.JSON(w, http.StatusOK, GenresOut{
		Genres:  out,
		Count:   len(out),
		Source:  source,
		Version: snap.version,
	})
}

// --- Genre ---

// GenreOut is the response of GET /api/media/genre/{genreKey}.
type GenreOut struct {
	Genre      string              `json:"genre"`
	GenreKey   string              `json:"genre_key"`
	Items      []catalog.MediaItem `json:"items"`
	Page       int                 `json:"page"`
	Limit      int                 `json:"limit"`
	TotalExact bool                `json:"total_exact"`
	HasNext    bool                `json:"has_next"`
	Strategy   string              `json:"strategy"`
}

// Genre handles GET /api/media/genre/{genreKey}
//
// The genre id is chosen by the media type, and that choice is the whole point of
// the two-id-space dictionary: TMDB's action is 28 for films and 10759 for series.
// Asking for a movie-only genre on a series is a 400 that says exactly that,
// rather than a browse with an invented id that silently returns the unfiltered
// catalogue.
func (h *Handler) Genre(w http.ResponseWriter, r *http.Request) {
	genreKey := strings.ToLower(strings.TrimSpace(r.PathValue("genreKey")))

	g, ok := h.genreByKey(r.Context(), genreKey)
	if !ok {
		httputil.ErrorCode(w, http.StatusNotFound, httputil.CodeGenreNotFound, "Genre not found")
		return
	}

	page := clampInt(parseIntParam(r, "page", 1), 1, maxPage, 1)
	limit := clampInt(parseIntParam(r, "limit", defaultSearchLimit), 1, maxLimit, defaultSearchLimit)
	mediaType, ok := parseMediaType(r.URL.Query().Get("media_type"))
	if !ok {
		httputil.ErrorCode(w, http.StatusBadRequest, httputil.CodeInvalidMediaType, "Invalid media_type (movie|serie|anime)")
		return
	}
	if mediaType == "" {
		mediaType = typeMovie
	}

	genreID, err := genreIDFor(g, catalog.MediaType(mediaType))
	if err != nil {
		httputil.ErrorParams(w, http.StatusBadRequest, httputil.CodeGenreTypeMismatch, err.Error(), map[string]any{"genres": g.Key, "type": mediaType})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), upstreamCallBudget)
	defer cancel()

	p, err := h.Catalog.Discover(ctx, catalog.DiscoverQuery{
		MediaType: catalog.MediaType(mediaType),
		GenreIDs:  []int{genreID},
		Sort:      "popularity.desc",
		Page:      page,
	})
	items := []catalog.MediaItem{}
	if err != nil {
		// Keep answering 200 with an empty list so the client renders "nothing
		// here" instead of an error page; the cause is logged with the genre.
		slog.Warn("genre listing failed", "genre", genreKey, "page", page, "err", err)
	} else {
		items = p.Items
	}

	items = limitItems(items, limit)
	h.cacheMedia(ctx, items...)

	httputil.JSON(w, http.StatusOK, GenreOut{
		Genre:      g.LabelTR,
		GenreKey:   genreKey,
		Items:      items,
		Page:       page,
		Limit:      limit,
		TotalExact: err == nil && p.Pagination.Exact,
		HasNext:    err == nil && p.HasNext(),
		Strategy:   "tmdb",
	})
}

// genreIDFor picks the catalogue id for a genre in the requested media type's id
// space.
//
// The error text is user-facing and specific: "history" on a series is not a
// missing genre, it is a genre TMDB does not have a TV id for, and telling the
// operator "not found" would send them looking for a typo in a key that is fine.
func genreIDFor(g models.Genre, t catalog.MediaType) (int, error) {
	if t.TMDBPath() == "tv" {
		if g.TVID == nil || *g.TVID == 0 {
			return 0, fmt.Errorf("the %q category has no series id: TMDB lists it for films only", g.Key)
		}
		return *g.TVID, nil
	}
	if g.MovieID == 0 {
		return 0, fmt.Errorf("the %q category has no film id", g.Key)
	}
	return g.MovieID, nil
}

// --- Search ---

// SearchOut is the response of GET /api/media/search.
type SearchOut struct {
	Items      []catalog.MediaItem `json:"items"`
	Total      int                 `json:"total"`
	TotalExact bool                `json:"total_exact"`
	HasNext    bool                `json:"has_next"`
	Page       int                 `json:"page"`
	Limit      int                 `json:"limit"`
	Returned   int                 `json:"returned"`
	Query      string              `json:"query"`
	Type       string              `json:"type"`
}

const (
	defaultSearchLimit = 20
	maxLimit           = 60
	defaultBrowseLimit = 24
	// maxPage caps pagination so a client cannot ask for page 1e9 and make the
	// server hammer upstream forever.
	maxPage = 500
	// upstreamCallBudget is the per-request ceiling for a single upstream call
	// made outside the home assembly (search, browse, detail, similar).
	upstreamCallBudget = 6 * time.Second
)

// Search handles GET /api/media/search
//
// An empty `type` means "all kinds" and is answered by SearchMulti. An empty `q`
// with a type is a browse of the newest titles of that type, which is what the
// search page's type tabs show before anything is typed.
func (h *Handler) Search(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	rawType := r.URL.Query().Get("type")
	page := clampInt(parseIntParam(r, "page", 1), 1, maxPage, 1)
	limit := clampInt(parseIntParam(r, "limit", defaultSearchLimit), 1, maxLimit, defaultSearchLimit)

	mediaType, ok := parseMediaType(rawType)
	if !ok {
		httputil.ErrorCode(w, http.StatusBadRequest, httputil.CodeInvalidMediaType, "Invalid type (movie|serie|anime)")
		return
	}
	if mediaType == "" && r.URL.Query().Get("limit") == "" {
		// An all-kinds page holds two TMDB pages. Cutting it to one would drop the
		// lower-ranked half for good: the next page continues after both.
		limit = 2 * defaultSearchLimit
	}

	ctx, cancel := context.WithTimeout(r.Context(), upstreamCallBudget)
	defer cancel()

	out := SearchOut{
		Items: []catalog.MediaItem{}, Page: page, Limit: limit,
		Query: q, Type: mediaType, TotalExact: true,
	}

	var (
		p   catalog.Page
		err error
	)
	switch {
	case q == "" && mediaType == "":
		// Nothing to search and no type filter: browse the newest of every kind.
		p, err = h.Catalog.SearchMulti(ctx, "", page)
	case q == "":
		p, err = h.Catalog.Latest(ctx, catalog.MediaType(mediaType), page)
	case mediaType == "":
		p, err = h.Catalog.SearchMulti(ctx, q, page)
	default:
		p, err = h.Catalog.Search(ctx, q, catalog.MediaType(mediaType), page)
	}
	if err != nil {
		// A 200 with an empty list, not a 5xx: the search page shows its "no
		// results" state, which is honest about this request failing to produce
		// rows, and the cause is in the log.
		//
		// total_exact is turned off with it. It is seeded true above because the
		// successful paths all know their total, and leaving it set on the failure
		// path answered "0 results, and that is the exact total" for a request that
		// never reached the catalogue — the client would print a page count of one
		// page over a failure it cannot tell from an empty search.
		slog.Warn("search failed", "q", q, "type", mediaType, "page", page, "err", err)
		out.TotalExact = false
		httputil.JSON(w, http.StatusOK, out)
		return
	}

	items := limitItems(p.Items, limit)
	h.cacheMedia(ctx, items...)

	out.Items = items
	out.Returned = len(items)
	out.Total = p.Pagination.Total
	out.TotalExact = p.Pagination.Exact
	out.HasNext = hasNextPage(p.Pagination, page, len(items))
	httputil.JSON(w, http.StatusOK, out)
}

// hasNextPage decides whether another page exists, using the strongest signal
// available and never inventing one.
func hasNextPage(pag catalog.PaginationInfo, page, got int) bool {
	if pag.TotalPage > 0 {
		return page < pag.TotalPage
	}
	if pag.Total > 0 && pag.PerPage > 0 {
		return page*pag.PerPage < pag.Total
	}
	// No trustworthy total: a full page is the only evidence there is more.
	return got > 0 && got >= pag.PerPage && pag.PerPage > 0
}

// limitItems truncates a page to the caller's limit.
//
// TMDB fixes its page size at 20, so a client asking for 24 gets 20 rows from one
// page and the server says so through applied_filters.limit. Asking for 60 does
// not become three pages: that would triple the upstream cost of one request and
// make the page boundaries disagree with `page`.
func limitItems(items []catalog.MediaItem, limit int) []catalog.MediaItem {
	if limit <= 0 || len(items) <= limit {
		return orEmpty(items)
	}
	return items[:limit]
}

// --- Browse ---

// BrowseOut is the response of GET /api/media/browse.
//
// Paging is real now: `page` is TMDB's page, `total` its total_results, and
// total_exact is true whenever the query ran as a single discover/search call.
// The window/sort_applied machinery is gone because the catalogue sorts
// server-side — keeping the fields would have meant reporting "sorted a bounded
// window" over a result set that is not bounded.
type BrowseOut struct {
	Items          []catalog.MediaItem `json:"items"`
	Total          int                 `json:"total"`
	TotalExact     bool                `json:"total_exact"`
	HasNext        bool                `json:"has_next"`
	Page           int                 `json:"page"`
	Limit          int                 `json:"limit"`
	Returned       int                 `json:"returned"`
	Sort           string              `json:"sort"`
	SortApplied    string              `json:"sort_applied"`
	Strategy       string              `json:"strategy"`
	Genres         []string            `json:"genres"`
	AppliedFilters map[string]any      `json:"applied_filters"`
}

// Browse handles GET /api/media/browse
func (h *Handler) Browse(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	page := clampInt(parseIntParam(r, "page", 1), 1, maxPage, 1)
	limit := clampInt(parseIntParam(r, "limit", defaultBrowseLimit), 1, maxLimit, defaultBrowseLimit)
	sortKey := strings.ToLower(strings.TrimSpace(q.Get("sort")))
	if sortKey == "" {
		sortKey = "newest"
	}
	switch sortKey {
	case "newest", "rating", "year", "title":
	default:
		httputil.ErrorCode(w, http.StatusBadRequest, httputil.CodeInvalidCatalogSort, "Invalid sort (newest|rating|year|title)")
		return
	}

	mediaType, ok := parseMediaType(q.Get("type"))
	if !ok {
		httputil.ErrorCode(w, http.StatusBadRequest, httputil.CodeInvalidMediaType, "Invalid type (movie|serie|anime)")
		return
	}
	if mediaType == "" {
		mediaType = typeMovie
	}

	genreKeys := splitCSV(q.Get("genre"))
	genreIDs := make([]int, 0, len(genreKeys))
	unknown := make([]string, 0)
	foreign := make([]string, 0)
	for _, k := range genreKeys {
		g, known := h.genreByKey(r.Context(), k)
		if !known {
			unknown = append(unknown, k)
			continue
		}
		id, err := genreIDFor(g, catalog.MediaType(mediaType))
		if err != nil {
			foreign = append(foreign, k)
			continue
		}
		genreIDs = append(genreIDs, id)
	}
	if len(unknown) > 0 {
		httputil.ErrorParams(w, http.StatusBadRequest, httputil.CodeUnknownGenre, "Unknown genre: "+strings.Join(unknown, ", "), map[string]any{"genres": strings.Join(unknown, ", ")})
		return
	}
	if len(foreign) > 0 {
		// A genre that exists but has no id in this type's space is a different
		// failure from an unknown key, and the message has to say which: dropping
		// the filter would answer with the whole catalogue under a label that says
		// it was applied.
		httputil.ErrorParams(w, http.StatusBadRequest, httputil.CodeGenreTypeMismatch, "The "+strings.Join(foreign, ", ")+" category has no id for type="+mediaType+
			": TMDB lists it for films only", map[string]any{"genres": strings.Join(foreign, ", "), "type": mediaType})
		return
	}

	yearMin := parseIntParam(r, "year_min", 0)
	yearMax := parseIntParam(r, "year_max", 0)
	minVote := parseFloatParam(r, "min_vote", 0)
	searchQuery := strings.TrimSpace(q.Get("q"))

	out := BrowseOut{
		Items:  []catalog.MediaItem{},
		Page:   page,
		Limit:  limit,
		Sort:   sortKey,
		Genres: genreKeys,
		AppliedFilters: map[string]any{
			"type":     mediaType,
			"genre":    genreKeys,
			"sort":     sortKey,
			"q":        searchQuery,
			"year_min": yearMin,
			"year_max": yearMax,
			"min_vote": minVote,
			"page":     page,
			"limit":    limit,
		},
	}

	ctx, cancel := context.WithTimeout(r.Context(), upstreamCallBudget*2)
	defer cancel()

	var (
		p        catalog.Page
		err      error
		strategy string
	)
	switch {
	case searchQuery != "":
		// TMDB's discover endpoint cannot filter by text, so a query is answered by
		// search and the numeric filters are applied here over its page. Saying so
		// in applied_filters.strategy is what stops a client reading the result as
		// a discover query that happened to match.
		strategy = "tmdb_search"
		p, err = h.Catalog.Search(ctx, searchQuery, catalog.MediaType(mediaType), page)
	default:
		strategy = "tmdb_discover"
		p, err = h.Catalog.Discover(ctx, catalog.DiscoverQuery{
			MediaType: catalog.MediaType(mediaType),
			GenreIDs:  genreIDs,
			YearMin:   yearMin,
			YearMax:   yearMax,
			MinVote:   minVote,
			Sort:      browseSort(sortKey, mediaType),
			Page:      page,
		})
	}
	out.Strategy = strategy
	out.SortApplied = strategy
	out.AppliedFilters["strategy"] = strategy

	if err != nil {
		slog.Warn("browse failed", "type", mediaType, "genre", genreKeys, "page", page, "err", err)
		httputil.JSON(w, http.StatusOK, out)
		return
	}

	items := p.Items
	if searchQuery != "" {
		// The text search cannot filter on these, so they are applied to the page.
		// TMDB's page still advances by 20 rows, which is why total_exact stays true
		// for the *page* but the totals describe the unfiltered search: reflected by
		// leaving Exact as the catalogue reported it.
		items = filterByYearAndVote(items, yearMin, yearMax, minVote)
	}
	items = limitItems(items, limit)

	h.cacheMedia(ctx, items...)

	out.Items = items
	out.Returned = len(items)
	out.SortApplied = strategy
	out.Total = p.Pagination.Total
	out.TotalExact = p.Pagination.Exact
	out.HasNext = hasNextPage(p.Pagination, page, len(items))
	httputil.JSON(w, http.StatusOK, out)
}

// browseSort maps the project's sort keys onto TMDB's sort_by.
//
// `year` and `newest` are the same order, and that is documented rather than
// hidden: TMDB has no "release year" sort distinct from the release date, and a
// client asking for newest-first by year means exactly the release order. `title`
// uses original_title/original_name, which TMDB sorts case-sensitively — a known
// limitation, since TMDB accepts no collation parameter.
func browseSort(sortKey string, mediaType string) string {
	tv := mediaType != typeMovie
	switch sortKey {
	case "rating":
		return "vote_average.desc"
	case "title":
		if tv {
			return "original_name.asc"
		}
		return "original_title.asc"
	case "year", "newest":
		fallthrough
	default:
		if tv {
			return "first_air_date.desc"
		}
		return "primary_release_date.desc"
	}
}

// filterByYearAndVote applies the range filters TMDB's search endpoint does not
// take.
func filterByYearAndVote(items []catalog.MediaItem, min, max int, minVote float64) []catalog.MediaItem {
	if min <= 0 && max <= 0 && minVote <= 0 {
		return items
	}
	out := make([]catalog.MediaItem, 0, len(items))
	for _, it := range items {
		if min > 0 || max > 0 {
			y := yearInt(it.Year)
			if y == 0 {
				continue
			}
			if min > 0 && y < min {
				continue
			}
			if max > 0 && y > max {
				continue
			}
		}
		if minVote > 0 && it.VoteAverage < minVote {
			continue
		}
		out = append(out, it)
	}
	return out
}

// --- Similar ---

// SimilarOut is the response of GET /api/media/media/{id}/similar.
//
// SeedGenres and Scoring are retained ONLY for wire compatibility with the
// frontend's existing type and are always empty/zero now: the recommendation comes
// from TMDB's own recommendations endpoint, which has no genre scoring to
// describe. The alternative — deleting the fields — would break a client that
// reads them without a version bump.
type SimilarOut struct {
	Source     catalog.MediaItem   `json:"source"`
	Items      []catalog.MediaItem `json:"items"`
	Count      int                 `json:"count"`
	Limit      int                 `json:"limit"`
	Strategy   string              `json:"strategy"`
	SeedGenres []string            `json:"seed_genres"`
	Scoring    map[string]float64  `json:"scoring"`
}

const defaultSimilarLimit = 12
const maxSimilarLimit = 24

// Similar handles GET /api/media/media/{mediaID}/similar
func (h *Handler) Similar(w http.ResponseWriter, r *http.Request) {
	id, ok := h.parseMediaID(w, r.PathValue("mediaID"), r.URL.Query().Get("type"))
	if !ok {
		return
	}
	limit := clampInt(parseIntParam(r, "limit", defaultSimilarLimit), 1, maxSimilarLimit, defaultSimilarLimit)

	ctx, cancel := context.WithTimeout(r.Context(), upstreamCallBudget*2)
	defer cancel()

	// --- Source item ---
	source, hit := h.cachedMedia(ctx, id.String(), string(id.Type))
	if !hit {
		d, err := h.Catalog.Detail(ctx, id)
		if err != nil {
			if catalog.IsNotFound(err) {
				httputil.ErrorCode(w, http.StatusNotFound, httputil.CodeMediaNotFound, "Media not found")
				return
			}
			slog.Warn("similar: source detail failed", "id", id.String(), "err", err)
			httputil.ErrorCode(w, http.StatusBadGateway, httputil.CodeCatalogUnavailable, "Katalog servisine ulaşılamadı")
			return
		}
		source = d.MediaItem
		h.cacheMedia(ctx, source)
	}

	p, err := h.Catalog.Similar(ctx, id, 1)
	if err != nil {
		slog.Warn("similar: recommendations failed", "id", id.String(), "err", err)
		// Not an error page: "more like this" is decoration. An empty shelf is the
		// honest rendering of "the catalogue had nothing to say", and the detail
		// page itself still works.
		httputil.JSON(w, http.StatusOK, SimilarOut{
			Source: source, Items: []catalog.MediaItem{}, Count: 0, Limit: limit,
			Strategy: "tmdb_recommendations", SeedGenres: []string{}, Scoring: map[string]float64{},
		})
		return
	}

	// Never recommend the source back to the viewer: TMDB's list occasionally
	// contains it, and "more like this" offering the page you are on is a bug the
	// user notices immediately.
	items := make([]catalog.MediaItem, 0, limit)
	for _, it := range p.Items {
		if it.ID == id.String() {
			continue
		}
		items = append(items, it)
		if len(items) >= limit {
			break
		}
	}
	h.cacheMedia(ctx, items...)

	httputil.JSON(w, http.StatusOK, SimilarOut{
		Source:     source,
		Items:      items,
		Count:      len(items),
		Limit:      limit,
		Strategy:   "tmdb_recommendations",
		SeedGenres: []string{},
		Scoring:    map[string]float64{},
	})
}
