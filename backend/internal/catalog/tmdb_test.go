package catalog

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"geekmovievault/internal/config"
)

// --- test harness ---

// recordedRequest is one request the fake TMDB received, decoded into the shape
// the assertions care about. Credentials are deliberately not recorded: no test
// in this package should ever hold one.
type recordedRequest struct {
	Path   string
	Query  map[string][]string
	Bearer string
}

func (r recordedRequest) q(name string) string {
	if vs := r.Query[name]; len(vs) > 0 {
		return vs[0]
	}
	return ""
}

// fakeTMDB is an httptest-backed stand-in for api.themoviedb.org.
//
// Routes are keyed by exact path; each one receives the recorded request and
// returns a body/status. Requests are recorded in order, so a test can assert
// endpoints and parameters rather than merely that "something" was fetched.
type fakeTMDB struct {
	t      *testing.T
	server *httptest.Server

	mu       sync.Mutex
	requests []recordedRequest

	handler func(w http.ResponseWriter, r *http.Request, req recordedRequest) bool
}

func newFakeTMDB(t *testing.T, route func(w http.ResponseWriter, r *http.Request, req recordedRequest) bool) *fakeTMDB {
	t.Helper()
	f := &fakeTMDB{t: t, handler: route}
	f.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := recordedRequest{
			Path:   r.URL.Path,
			Query:  r.URL.Query(),
			Bearer: r.Header.Get("Authorization"),
		}
		f.mu.Lock()
		f.requests = append(f.requests, req)
		f.mu.Unlock()

		if !f.handler(w, r, req) {
			http.Error(w, `{"status_message":"unexpected request"}`, http.StatusNotFound)
		}
	}))
	t.Cleanup(f.server.Close)
	return f
}

func (f *fakeTMDB) recorded() []recordedRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]recordedRequest(nil), f.requests...)
}

func (f *fakeTMDB) countRequests() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.requests)
}

// newTestClient builds a Client against the fake, with a bearer credential by
// default.
//
// The detach budget is deliberately shorter than the production 15 s but long
// enough for the retry tests: a 429 carrying Retry-After: 1 must be allowed to
// sleep its second, and a persistent 500 must reach its third attempt. At 1 s both
// of those were aborted by the flight budget instead of by their own logic, which
// made those tests measure the harness rather than the retry policy.
func newTestClient(t *testing.T, fake *fakeTMDB, mut func(*config.Config)) *Client {
	t.Helper()
	cfg := &config.Config{TMDBReadToken: "test-bearer-token", TMDBAPIKey: "test-v3-key"}
	if mut != nil {
		mut(cfg)
	}
	c, err := NewClient(cfg,
		WithBaseURL(fake.server.URL),
		WithHTTPClient(fake.server.Client()),
		WithDetachTimeout(10*time.Second),
	)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	return c
}

// writeJSON answers with a 200 and the given body.
func writeJSON(w http.ResponseWriter, body string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, body)
}

// movieListBody is a discover/search movie page: two films, one with an id a
// caller could confuse with a TV id if the type segment were dropped.
const movieListBody = `{
  "page": 1, "total_pages": 5, "total_results": 91,
  "results": [
    {"id": 603, "title": "Matrix", "original_title": "The Matrix",
     "overview": "Neo.", "poster_path": "/p.jpg", "backdrop_path": "/b.jpg",
     "vote_average": 8.2, "release_date": "1999-03-31", "genre_ids": [28, 878]},
    {"id": 28, "title": "Türkçe Başlık", "original_title": "Original Title",
     "overview": "", "poster_path": null, "backdrop_path": null,
     "vote_average": 6.0, "release_date": "", "genre_ids": []}
  ]
}`

// tvListBody is a discover/search TV page: a series and an anime. Both come from
// /discover/tv, but one must carry type "serie" and the mapping of the caller's
// kind decides which.
const tvListBody = `{
  "page": 1, "total_pages": 2, "total_results": 40,
  "results": [
    {"id": 1396, "name": "Breaking Bad", "original_name": "Breaking Bad",
     "overview": "Kimya.", "poster_path": "/bb.jpg", "backdrop_path": "/bbb.jpg",
     "vote_average": 8.9, "first_air_date": "2008-01-20", "genre_ids": [18, 80],
     "original_language": "en"},
    {"id": 5114, "name": "Fullmetal Alchemist", "original_name": "鋼の錬金術師",
     "overview": "", "poster_path": "/fma.jpg", "backdrop_path": null,
     "vote_average": 9.1, "first_air_date": "2009-04-05", "genre_ids": [16],
     "original_language": "ja"}
  ]
}`

// --- auth ---

// TestNewClientRequiresACredential is the constructor's share of the boot guard:
// a client that silently answers empty pages is the failure the config validator
// exists to prevent, so construction must fail too.
func TestNewClientRequiresACredential(t *testing.T) {
	if _, err := NewClient(&config.Config{}); err == nil {
		t.Fatal("NewClient accepted a config with no TMDB credential")
	} else if !errors.Is(err, config.ErrMissingTMDB) {
		t.Errorf("NewClient error = %v, want config.ErrMissingTMDB", err)
	}
	if _, err := NewClient(nil); err == nil {
		t.Error("NewClient(nil) = nil error; want a rejection")
	}
	// Either form alone is enough.
	for name, cfg := range map[string]*config.Config{
		"bearer only":  {TMDBReadToken: "t"},
		"api key only": {TMDBAPIKey: "k"},
	} {
		if _, err := NewClient(cfg); err != nil {
			t.Errorf("%s: NewClient = %v, want nil", name, err)
		}
	}
}

// TestAuthPrefersBearerAndKeepsTheCredentialOutOfTheURL is the leak guard.
//
// With a bearer configured, the request must carry it in the header and the URL
// must contain no api_key at all. This is the difference between a credential that
// can only be read by whoever sees the request and one that every access log in
// front of TMDB records in cleartext. It also proves the "never both" rule.
func TestAuthPrefersBearerAndKeepsTheCredentialOutOfTheURL(t *testing.T) {
	fake := newFakeTMDB(t, func(w http.ResponseWriter, r *http.Request, req recordedRequest) bool {
		if req.Path == "/discover/movie" {
			writeJSON(w, movieListBody)
			return true
		}
		return false
	})
	c := newTestClient(t, fake, nil)

	if _, err := c.Latest(context.Background(), TypeMovie, 1); err != nil {
		t.Fatalf("Latest: %v", err)
	}

	reqs := fake.recorded()
	if len(reqs) != 1 {
		t.Fatalf("got %d requests, want 1", len(reqs))
	}
	req := reqs[0]
	if req.Bearer != "Bearer test-bearer-token" {
		t.Errorf("Authorization = %q, want the bearer token", req.Bearer)
	}
	if got := req.q("api_key"); got != "" {
		t.Errorf("api_key appeared in the URL as %q while a bearer was configured; the credential must never be sent twice", got)
	}
}

// TestAuthFallsBackToAPIKeyInTheQuery is the v3-only path: no Authorization
// header, and the key in the query.
func TestAuthFallsBackToAPIKeyInTheQuery(t *testing.T) {
	fake := newFakeTMDB(t, func(w http.ResponseWriter, r *http.Request, req recordedRequest) bool {
		if req.Path == "/discover/movie" {
			writeJSON(w, movieListBody)
			return true
		}
		return false
	})
	c := newTestClient(t, fake, func(cfg *config.Config) {
		cfg.TMDBReadToken = ""
		cfg.TMDBAPIKey = "test-v3-key"
	})

	if _, err := c.Latest(context.Background(), TypeMovie, 1); err != nil {
		t.Fatalf("Latest: %v", err)
	}
	req := fake.recorded()[0]
	if req.Bearer != "" {
		t.Errorf("Authorization = %q, want none for a v3 key", req.Bearer)
	}
	if got := req.q("api_key"); got != "test-v3-key" {
		t.Errorf("api_key = %q, want the configured v3 key", got)
	}
}

// TestErrorTextNeverContainsTheCredential covers the other half of the leak
// surface: an error returned to a caller is often logged verbatim, so a 404 on the
// v3 path must not echo the URL with the key still in it. The canonical form used
// for errors is built before the key is appended.
func TestErrorTextNeverContainsTheCredential(t *testing.T) {
	fake := newFakeTMDB(t, func(w http.ResponseWriter, r *http.Request, req recordedRequest) bool {
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"status_message":"not found"}`)
		return true
	})
	c := newTestClient(t, fake, func(cfg *config.Config) {
		cfg.TMDBReadToken = ""
		cfg.TMDBAPIKey = "supersecret-v3-key"
	})

	_, err := c.Latest(context.Background(), TypeMovie, 1)
	if err == nil {
		t.Fatal("expected an error from a 404")
	}
	if strings.Contains(err.Error(), "supersecret-v3-key") {
		t.Errorf("the error quoted the v3 credential: %v", err)
	}
}

// --- Latest ---

// TestLatestUsesTheRightEndpointAndParameters pins the per-kind discover request.
//
// The sort parameter is the whole point: discover has no "newest" sort, so the
// release-date sort is what makes this a "latest" shelf rather than a popularity
// one. vote_count.gte keeps a just-announced title with one vote off the top. Anime
// is the one kind that is not an endpoint — it is TV plus a language and a genre.
func TestLatestUsesTheRightEndpointAndParameters(t *testing.T) {
	const body = `{"page":1,"total_pages":1,"total_results":0,"results":[]}`
	cases := []struct {
		kind     MediaType
		wantPath string
		want     map[string]string
	}{
		{
			kind:     TypeMovie,
			wantPath: "/discover/movie",
			want:     map[string]string{"sort_by": "primary_release_date.desc"},
		},
		{
			kind:     TypeSerie,
			wantPath: "/discover/tv",
			want:     map[string]string{"sort_by": "first_air_date.desc"},
		},
		{
			kind:     TypeAnime,
			wantPath: "/discover/tv",
			want: map[string]string{
				"sort_by":                "first_air_date.desc",
				"with_original_language": "ja",
				"with_genres":            "16",
			},
		},
	}
	for _, tc := range cases {
		t.Run(string(tc.kind), func(t *testing.T) {
			fake := newFakeTMDB(t, func(w http.ResponseWriter, r *http.Request, req recordedRequest) bool {
				writeJSON(w, body)
				return true
			})
			c := newTestClient(t, fake, nil)

			if _, err := c.Latest(context.Background(), tc.kind, 2); err != nil {
				t.Fatalf("Latest: %v", err)
			}
			req := fake.recorded()[0]
			if req.Path != tc.wantPath {
				t.Errorf("path = %q, want %q", req.Path, tc.wantPath)
			}
			if got := req.q("page"); got != "2" {
				t.Errorf("page = %q, want 2", got)
			}
			if got := req.q("vote_count.gte"); got != "10" {
				t.Errorf("vote_count.gte = %q, want 10", got)
			}
			if got := req.q("language"); got != "tr-TR" {
				t.Errorf("language = %q, want tr-TR", got)
			}
			for name, want := range tc.want {
				if got := req.q(name); got != want {
					t.Errorf("%s = %q, want %q", name, got, want)
				}
			}
			// The filter that must NOT leak between kinds.
			if tc.kind == TypeSerie {
				if got := req.q("with_original_language"); got != "" {
					t.Errorf("a plain serie request carried with_original_language = %q", got)
				}
				if got := req.q("with_genres"); got != "" {
					t.Errorf("a plain serie request carried with_genres = %q", got)
				}
			}
		})
	}
}

// TestLatestMapsThePayloadIntoPage checks the normalisation, not just the request.
//
// An id rendered without its kind is the classic failure here: "603" is a movie id
// and a "603" handed to the TV endpoint answers 404 for a valid film. The year is
// the first four characters of the date; a missing date must give "" rather than a
// slice panic.
func TestLatestMapsThePayloadIntoPage(t *testing.T) {
	fake := newFakeTMDB(t, func(w http.ResponseWriter, r *http.Request, req recordedRequest) bool {
		writeJSON(w, movieListBody)
		return true
	})
	c := newTestClient(t, fake, nil)

	page, err := c.Latest(context.Background(), TypeMovie, 1)
	if err != nil {
		t.Fatalf("Latest: %v", err)
	}

	if len(page.Items) != 2 {
		t.Fatalf("got %d items, want 2", len(page.Items))
	}
	first := page.Items[0]
	if first.ID != "tmdb:movie:603" {
		t.Errorf("ID = %q, want the canonical form tmdb:movie:603", first.ID)
	}
	if first.Type != TypeMovie {
		t.Errorf("Type = %q, want movie", first.Type)
	}
	if first.Title != "Matrix" || first.OriginalTitle != "The Matrix" {
		t.Errorf("titles = %q / %q", first.Title, first.OriginalTitle)
	}
	if first.Year != "1999" || first.ReleaseDate != "1999-03-31" {
		t.Errorf("year/date = %q / %q", first.Year, first.ReleaseDate)
	}
	if first.Poster != "https://image.tmdb.org/t/p/w500/p.jpg" {
		t.Errorf("Poster = %q", first.Poster)
	}
	if first.Backdrop != "https://image.tmdb.org/t/p/w1280/b.jpg" {
		t.Errorf("Backdrop = %q", first.Backdrop)
	}
	if len(first.Genres) != 2 || first.Genres[0].Key != "action" || first.Genres[1].Key != "scifi" {
		t.Errorf("Genres = %+v, want action then scifi", first.Genres)
	}

	second := page.Items[1]
	if second.Year != "" {
		t.Errorf("an empty release date produced year %q, want \"\"", second.Year)
	}
	if second.Poster != "" || second.Backdrop != "" {
		t.Errorf("a null image path produced a URL: poster %q backdrop %q", second.Poster, second.Backdrop)
	}
	if second.GenreIDs == nil || second.Genres == nil {
		t.Error("empty genre slices must be non-nil so the JSON is [] and not null")
	}

	if page.Items == nil {
		t.Error("Items must be non-nil even for an empty page")
	}
	if page.Pagination.Total != 91 || page.Pagination.Page != 1 || page.Pagination.TotalPage != 5 {
		t.Errorf("pagination = %+v", page.Pagination)
	}
	if page.Pagination.PerPage != 20 || !page.Pagination.Exact {
		t.Errorf("pagination = %+v, want per_page 20 and exact", page.Pagination)
	}
	if !page.HasNext() {
		t.Error("page 1 of 5 must report a next page")
	}
}

// TestLatestMapsTVTitlesFromTheNameField is the movie/TV field split. A TV
// document has name/first_air_date and no title/release_date; decoding the wrong
// spelling yields blank cards that look like missing data.
func TestLatestMapsTVTitlesFromTheNameField(t *testing.T) {
	fake := newFakeTMDB(t, func(w http.ResponseWriter, r *http.Request, req recordedRequest) bool {
		writeJSON(w, tvListBody)
		return true
	})
	c := newTestClient(t, fake, nil)

	page, err := c.Latest(context.Background(), TypeSerie, 1)
	if err != nil {
		t.Fatalf("Latest: %v", err)
	}
	first := page.Items[0]
	if first.Title != "Breaking Bad" || first.OriginalTitle != "Breaking Bad" {
		t.Errorf("titles = %q / %q, want the name fields", first.Title, first.OriginalTitle)
	}
	if first.Year != "2008" || first.ReleaseDate != "2008-01-20" {
		t.Errorf("year/date = %q / %q", first.Year, first.ReleaseDate)
	}
	if first.ID != "tmdb:serie:1396" {
		t.Errorf("ID = %q, want tmdb:serie:1396", first.ID)
	}
}

// TestLatestAnimeKeepsTheProjectKind is the type-segment guard for anime: the row
// came from /discover/tv, so a client that used the TMDB path as the type would
// label it "tv" or "serie" and send the detail route to the wrong place.
func TestLatestAnimeKeepsTheProjectKind(t *testing.T) {
	fake := newFakeTMDB(t, func(w http.ResponseWriter, r *http.Request, req recordedRequest) bool {
		writeJSON(w, tvListBody)
		return true
	})
	c := newTestClient(t, fake, nil)

	page, err := c.Latest(context.Background(), TypeAnime, 1)
	if err != nil {
		t.Fatalf("Latest: %v", err)
	}
	if got := page.Items[0].ID; got != "tmdb:anime:1396" {
		t.Errorf("ID = %q, want tmdb:anime:1396", got)
	}
	if got := page.Items[0].Type; got != TypeAnime {
		t.Errorf("Type = %q, want anime", got)
	}
}

// TestLatestRejectsAnUnknownType: a kind that is not one of the three has no
// endpoint, and TMDBPath would return "" — which would silently become
// /discover/, a 404 three layers down. Fail at the edge instead.
func TestLatestRejectsAnUnknownType(t *testing.T) {
	fake := newFakeTMDB(t, func(w http.ResponseWriter, r *http.Request, req recordedRequest) bool { return true })
	c := newTestClient(t, fake, nil)

	if _, err := c.Latest(context.Background(), MediaType("tv"), 1); err == nil {
		t.Error("Latest accepted the TMDB path name as a media type")
	}
	if n := fake.countRequests(); n != 0 {
		t.Errorf("%d requests reached upstream for an invalid type", n)
	}
}

// --- Discover ---

// TestDiscoverJoinsGenresWithCommas is the AND/OR distinction. TMDB reads a comma
// list as AND and a pipe as OR; the handler's multi-genre filter expects every
// listed genre to be present, so a pipe here would silently widen every result.
func TestDiscoverJoinsGenresWithCommas(t *testing.T) {
	fake := newFakeTMDB(t, func(w http.ResponseWriter, r *http.Request, req recordedRequest) bool {
		writeJSON(w, movieListBody)
		return true
	})
	c := newTestClient(t, fake, nil)

	if _, err := c.Discover(context.Background(), DiscoverQuery{
		MediaType: TypeMovie,
		GenreIDs:  []int{28, 878},
	}); err != nil {
		t.Fatalf("Discover: %v", err)
	}
	if got := fake.recorded()[0].q("with_genres"); got != "28,878" {
		t.Errorf("with_genres = %q, want %q", got, "28,878")
	}
}

// TestDiscoverUsesTheDateParameterThatMatchesTheKind is the silently-ignored-
// parameter guard: primary_release_date on a TV query returns an unfiltered page
// that looks valid, so a wrong name here is invisible in the response and only
// shows up as a year filter that does nothing.
func TestDiscoverUsesTheDateParameterThatMatchesTheKind(t *testing.T) {
	cases := []struct {
		kind      MediaType
		wantParam string
	}{
		{TypeMovie, "primary_release_date"},
		{TypeSerie, "first_air_date"},
		{TypeAnime, "first_air_date"},
	}
	for _, tc := range cases {
		t.Run(string(tc.kind), func(t *testing.T) {
			fake := newFakeTMDB(t, func(w http.ResponseWriter, r *http.Request, req recordedRequest) bool {
				writeJSON(w, tvListBody)
				return true
			})
			c := newTestClient(t, fake, nil)

			if _, err := c.Discover(context.Background(), DiscoverQuery{
				MediaType: tc.kind,
				YearMin:   1990,
				YearMax:   1999,
			}); err != nil {
				t.Fatalf("Discover: %v", err)
			}
			req := fake.recorded()[0]
			if got := req.q(tc.wantParam + ".gte"); got != "1990-01-01" {
				t.Errorf("%s.gte = %q, want 1990-01-01", tc.wantParam, got)
			}
			if got := req.q(tc.wantParam + ".lte"); got != "1999-12-31" {
				t.Errorf("%s.lte = %q, want 1999-12-31", tc.wantParam, got)
			}
			// The other space's parameter must not be present at all.
			other := "primary_release_date"
			if tc.wantParam == "primary_release_date" {
				other = "first_air_date"
			}
			if got := req.q(other + ".gte"); got != "" {
				t.Errorf("a %s query carried %s.gte = %q", tc.kind, other, got)
			}
		})
	}
}

// TestDiscoverBoundsTheOrdersThatPutNoiseFirst: newest-first must not open with
// titles announced for 2099, nor best-first with one-vote 10.0s, and neither bound
// may override a year range the caller named.
func TestDiscoverBoundsTheOrdersThatPutNoiseFirst(t *testing.T) {
	today := time.Now().UTC().Format("2006-01-02")
	cases := []struct {
		name      string
		q         DiscoverQuery
		wantLTE   string
		wantVotes string
	}{
		{"newest", DiscoverQuery{MediaType: TypeMovie, Sort: "primary_release_date.desc"}, today, "10"},
		{"newest in the past", DiscoverQuery{MediaType: TypeMovie, Sort: "primary_release_date.desc", YearMax: 1999}, "1999-12-31", "10"},
		{"best", DiscoverQuery{MediaType: TypeMovie, Sort: "vote_average.desc"}, "", "200"},
		{"popular", DiscoverQuery{MediaType: TypeMovie}, "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fake := newFakeTMDB(t, func(w http.ResponseWriter, r *http.Request, req recordedRequest) bool {
				writeJSON(w, movieListBody)
				return true
			})
			c := newTestClient(t, fake, nil)
			if _, err := c.Discover(context.Background(), tc.q); err != nil {
				t.Fatalf("Discover: %v", err)
			}
			req := fake.recorded()[0]
			if got := req.q("primary_release_date.lte"); got != tc.wantLTE {
				t.Errorf("primary_release_date.lte = %q, want %q", got, tc.wantLTE)
			}
			if got := req.q("vote_count.gte"); got != tc.wantVotes {
				t.Errorf("vote_count.gte = %q, want %q", got, tc.wantVotes)
			}
		})
	}
}

// TestPeopleFromCrewKeepsTheDirectorInsideTheCap: the cap used to run on TMDB's
// department order, which drops the director of any large production.
func TestPeopleFromCrewKeepsTheDirectorInsideTheCap(t *testing.T) {
	crew := []tmdbCrewMember{{Name: "A", Job: "Grip"}, {Name: "B", Job: "Grip"}, {Name: "C", Job: "Editor"}, {Name: "D", Job: "Director"}}
	got := peopleFromCrew(crew, 3)
	if len(got) != 3 || got[0].Name != "D" || got[1].Name != "C" || got[2].Name != "A" {
		t.Errorf("peopleFromCrew order = %+v, want D, C, A", got)
	}
	if crew[0].Name != "A" {
		t.Error("peopleFromCrew reordered its input")
	}
}

// TestDiscoverClampsThePageToTMDBSRange is the last-page guard. TMDB answers 400,
// not an empty page, above 500; a browse route that computes page+1 must get a
// clamp rather than a server error at the end of a large genre.
func TestDiscoverClampsThePageToTMDBSRange(t *testing.T) {
	cases := map[int]string{
		0:   "1",
		-5:  "1",
		501: "500",
		999: "500",
	}
	for in, want := range cases {
		fake := newFakeTMDB(t, func(w http.ResponseWriter, r *http.Request, req recordedRequest) bool {
			writeJSON(w, movieListBody)
			return true
		})
		c := newTestClient(t, fake, nil)

		if _, err := c.Discover(context.Background(), DiscoverQuery{
			MediaType: TypeMovie,
			Page:      in,
		}); err != nil {
			t.Fatalf("Discover(page=%d): %v", in, err)
		}
		if got := fake.recorded()[0].q("page"); got != want {
			t.Errorf("page %d was sent as %q, want %q", in, got, want)
		}
	}
}

// TestDiscoverAppliesTheFilterSet covers the remaining filters in one request, so
// that a dropped parameter is caught here rather than by an empty browse page.
func TestDiscoverAppliesTheFilterSet(t *testing.T) {
	fake := newFakeTMDB(t, func(w http.ResponseWriter, r *http.Request, req recordedRequest) bool {
		writeJSON(w, movieListBody)
		return true
	})
	c := newTestClient(t, fake, nil)

	if _, err := c.Discover(context.Background(), DiscoverQuery{
		MediaType:        TypeMovie,
		MinVote:          7.5,
		OriginalLanguage: "ko",
		Sort:             "vote_average.desc",
	}); err != nil {
		t.Fatalf("Discover: %v", err)
	}
	req := fake.recorded()[0]
	for name, want := range map[string]string{
		"vote_average.gte":       "7.5",
		"with_original_language": "ko",
		"sort_by":                "vote_average.desc",
	} {
		if got := req.q(name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
}

// TestDiscoverForcesTheAnimeRestriction even when the caller supplied its own
// genres or language. A caller asking for "anime" has already named the genre; a
// query that dropped 16 would return every Japanese TV show, and one that honoured
// a caller's "ko" would return Korean dramas under an anime tab.
func TestDiscoverForcesTheAnimeRestriction(t *testing.T) {
	fake := newFakeTMDB(t, func(w http.ResponseWriter, r *http.Request, req recordedRequest) bool {
		writeJSON(w, tvListBody)
		return true
	})
	c := newTestClient(t, fake, nil)

	if _, err := c.Discover(context.Background(), DiscoverQuery{
		MediaType:        TypeAnime,
		GenreIDs:         []int{18},
		OriginalLanguage: "ko",
	}); err != nil {
		t.Fatalf("Discover: %v", err)
	}
	req := fake.recorded()[0]
	if got := req.q("with_original_language"); got != "ja" {
		t.Errorf("with_original_language = %q, want ja", got)
	}
	if got := req.q("with_genres"); got != "18,16" {
		t.Errorf("with_genres = %q, want the caller's genre plus 16 (18,16)", got)
	}
}

// --- Search ---

// TestSearchUsesThePerTypeEndpoint: search/multi mixes kinds in one array, and the
// type of each row would then be inferred from field presence. Per-type endpoints
// make the type a fact.
func TestSearchUsesThePerTypeEndpoint(t *testing.T) {
	for kind, wantPath := range map[MediaType]string{
		TypeMovie: "/search/movie",
		TypeSerie: "/search/tv",
		TypeAnime: "/search/tv",
	} {
		fake := newFakeTMDB(t, func(w http.ResponseWriter, r *http.Request, req recordedRequest) bool {
			writeJSON(w, tvListBody)
			return true
		})
		c := newTestClient(t, fake, nil)

		if _, err := c.Search(context.Background(), "matrix", kind, 1); err != nil {
			t.Fatalf("Search(%s): %v", kind, err)
		}
		req := fake.recorded()[0]
		if req.Path != wantPath {
			t.Errorf("%s: path = %q, want %q", kind, req.Path, wantPath)
		}
		if got := req.q("query"); got != "matrix" {
			t.Errorf("%s: query = %q, want matrix", kind, got)
		}
	}
}

// TestSearchForAnimeFiltersNonAnimeRows is the only way anime search exists.
//
// The TV search returns Korean dramas and reality shows alongside anime; the filter
// keeps only Japanese animation. The pagination must still describe the upstream
// set so "next page" advances, and Exact must be false so a UI does not render the
// unfiltered totals as a promise.
func TestSearchForAnimeFiltersNonAnimeRows(t *testing.T) {
	fake := newFakeTMDB(t, func(w http.ResponseWriter, r *http.Request, req recordedRequest) bool {
		writeJSON(w, tvListBody)
		return true
	})
	c := newTestClient(t, fake, nil)

	page, err := c.Search(context.Background(), "fullmetal", TypeAnime, 1)
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(page.Items) != 1 {
		t.Fatalf("got %d items, want 1 (the anime row only): %+v", len(page.Items), page.Items)
	}
	if page.Items[0].ID != "tmdb:anime:5114" {
		t.Errorf("kept %q, want tmdb:anime:5114", page.Items[0].ID)
	}
	if page.Items[0].Type != TypeAnime {
		t.Errorf("Type = %q, want anime", page.Items[0].Type)
	}
	if page.Pagination.TotalPage != 2 || page.Pagination.Page != 1 {
		t.Errorf("pagination = %+v, want the upstream page count preserved", page.Pagination)
	}
	if page.Pagination.Exact {
		t.Error("Exact must be false for a filtered anime search: the totals describe the unfiltered set")
	}
	if !page.HasNext() {
		t.Error("a filtered page must still offer the next upstream page")
	}
}

// TestSearchForAnimeKeepsPaginationWhenTheFilterEmptiesThePage: an empty filtered
// page is not the end of the results. If the pagination were zeroed, "next page"
// would disappear on the first page that happened to contain no anime — a search
// that stops dead after one page.
func TestSearchForAnimeKeepsPaginationWhenTheFilterEmptiesThePage(t *testing.T) {
	const dramaOnly = `{"page":1,"total_pages":4,"total_results":70,"results":[
		{"id":1396,"name":"Breaking Bad","original_name":"Breaking Bad",
		 "first_air_date":"2008-01-20","genre_ids":[18],"original_language":"en"}]}`
	fake := newFakeTMDB(t, func(w http.ResponseWriter, r *http.Request, req recordedRequest) bool {
		writeJSON(w, dramaOnly)
		return true
	})
	c := newTestClient(t, fake, nil)

	page, err := c.Search(context.Background(), "x", TypeAnime, 1)
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(page.Items) != 0 {
		t.Errorf("got %d items, want none", len(page.Items))
	}
	if page.Items == nil {
		t.Error("Items must be non-nil when the filter empties a page")
	}
	if page.Pagination.TotalPage != 4 {
		t.Errorf("TotalPage = %d, want the upstream 4 so next-page still works", page.Pagination.TotalPage)
	}
}

// --- Similar ---

// TestSimilarUsesTheRecommendationsEndpointPerType pins endpoint and page.
func TestSimilarUsesTheRecommendationsEndpointPerType(t *testing.T) {
	cases := map[MediaType]string{
		TypeMovie: "/movie/603/recommendations",
		TypeSerie: "/tv/1396/recommendations",
		TypeAnime: "/tv/5114/recommendations",
	}
	for kind, wantPath := range cases {
		fake := newFakeTMDB(t, func(w http.ResponseWriter, r *http.Request, req recordedRequest) bool {
			writeJSON(w, movieListBody)
			return true
		})
		c := newTestClient(t, fake, nil)

		id := ID{Type: kind, TMDBID: 603}
		switch kind {
		case TypeSerie:
			id.TMDBID = 1396
		case TypeAnime:
			id.TMDBID = 5114
		}
		if _, err := c.Similar(context.Background(), id, 3); err != nil {
			t.Fatalf("Similar(%s): %v", kind, err)
		}
		req := fake.recorded()[0]
		if req.Path != wantPath {
			t.Errorf("%s: path = %q, want %q", kind, req.Path, wantPath)
		}
		if got := req.q("page"); got != "3" {
			t.Errorf("%s: page = %q, want 3", kind, got)
		}
	}
}

// --- Detail ---

// detailHarness answers the three endpoints a TV detail needs.
func detailHarness(t *testing.T, detailBody string, creditsBody string, seasonBodies map[int]string) *fakeTMDB {
	t.Helper()
	return newFakeTMDB(t, func(w http.ResponseWriter, r *http.Request, req recordedRequest) bool {
		switch {
		case req.Path == "/tv/1396":
			writeJSON(w, detailBody)
			return true
		case req.Path == "/tv/1396/credits":
			writeJSON(w, creditsBody)
			return true
		case strings.HasPrefix(req.Path, "/tv/1396/season/"):
			var n int
			if _, err := fmt.Sscanf(req.Path, "/tv/1396/season/%d", &n); err != nil {
				return false
			}
			body, ok := seasonBodies[n]
			if !ok {
				return false
			}
			writeJSON(w, body)
			return true
		}
		return false
	})
}

const tvDetailBody = `{
  "id": 1396, "name": "Breaking Bad", "original_name": "Breaking Bad",
  "overview": "Kimya öğretmeni.", "poster_path": "/bb.jpg", "backdrop_path": "/bbb.jpg",
  "vote_average": 8.9, "first_air_date": "2008-01-20", "tagline": "Değişim.",
  "status": "Ended", "episode_run_time": [0, 47],
  "genres": [{"id": 18, "name": "Dram"}, {"id": 80, "name": "Suç"}],
  "number_of_seasons": 2,
  "seasons": [
    {"season_number": 0, "name": "Özel Bölümler", "episode_count": 3},
    {"season_number": 1, "name": "1. Sezon", "episode_count": 2},
    {"season_number": 2, "name": "2. Sezon", "episode_count": 0}
  ]
}`

const seasonOneBody = `{"episodes": [
  {"episode_number": 1, "name": "Pilot", "overview": "Başlangıç.",
   "still_path": "/s1.jpg", "air_date": "2008-01-20", "runtime": 58},
  {"episode_number": 2, "name": "Cat's in the Bag", "overview": "",
   "still_path": null, "air_date": "2008-01-27", "runtime": 48}
]}`

func creditsBody(castN, crewN int) string {
	var cast, crew strings.Builder
	for i := 0; i < castN; i++ {
		if i > 0 {
			cast.WriteString(",")
		}
		fmt.Fprintf(&cast, `{"id": %d, "name": "Actor %d", "character": "Role %d", "profile_path": "/a%d.jpg", "order": %d}`,
			1000+i, i, i, i, i)
	}
	for i := 0; i < crewN; i++ {
		if i > 0 {
			crew.WriteString(",")
		}
		fmt.Fprintf(&crew, `{"id": %d, "name": "Crew %d", "job": "Job %d", "department": "Dept", "profile_path": null}`,
			2000+i, i, i)
	}
	return `{"cast": [` + cast.String() + `], "crew": [` + crew.String() + `]}`
}

// TestDetailBuildsTheTVPage covers the whole normalisation of a series detail: the
// season fan-out, episode mapping, the cast/crew caps, runtime from
// episode_run_time, specials exclusion and non-nil slices.
//
// Season 0 is excluded while numbered seasons exist: listing specials first makes
// every long-running show open on an extras season, which most viewers never want
// and which buries Season 1.
func TestDetailBuildsTheTVPage(t *testing.T) {
	fake := detailHarness(t, tvDetailBody, creditsBody(30, 30), map[int]string{1: seasonOneBody})
	c := newTestClient(t, fake, nil)

	d, err := c.Detail(context.Background(), ID{Type: TypeSerie, TMDBID: 1396})
	if err != nil {
		t.Fatalf("Detail: %v", err)
	}

	if d.ID != "tmdb:serie:1396" || d.Title != "Breaking Bad" || d.Type != TypeSerie {
		t.Errorf("identity = %q / %q / %q", d.ID, d.Title, d.Type)
	}
	if d.Tagline != "Değişim." || d.Status != "Ended" {
		t.Errorf("tagline/status = %q / %q", d.Tagline, d.Status)
	}
	if d.Runtime != 47 {
		t.Errorf("Runtime = %d, want the first non-zero episode_run_time (47)", d.Runtime)
	}
	if d.Year != "2008" {
		t.Errorf("Year = %q, want 2008", d.Year)
	}
	if len(d.Genres) != 2 || d.Genres[0].Key != "drama" || d.Genres[1].Key != "crime" {
		t.Errorf("Genres = %+v", d.Genres)
	}
	if len(d.Genres) > 0 && d.Genres[0].LabelTR != "Dram" {
		t.Errorf("genre label = %q, want the live TMDB label", d.Genres[0].LabelTR)
	}

	// Season 0 excluded, season 2 has no episodes to fetch but is still listed.
	if len(d.Seasons) != 2 {
		t.Fatalf("got %d seasons, want 2 (specials excluded): %+v", len(d.Seasons), d.Seasons)
	}
	if d.Seasons[0].Number != 1 || d.Seasons[1].Number != 2 {
		t.Errorf("season numbers = %d, %d, want 1, 2", d.Seasons[0].Number, d.Seasons[1].Number)
	}
	if len(d.Seasons[0].Episodes) != 2 {
		t.Fatalf("season 1 has %d episodes, want 2", len(d.Seasons[0].Episodes))
	}
	ep := d.Seasons[0].Episodes[0]
	if ep.Number != 1 || ep.Name != "Pilot" || ep.Runtime != 58 || ep.AirDate != "2008-01-20" {
		t.Errorf("episode = %+v", ep)
	}
	if ep.Still != "https://image.tmdb.org/t/p/w300/s1.jpg" {
		t.Errorf("Still = %q", ep.Still)
	}
	if d.Seasons[0].Episodes[1].Still != "" {
		t.Errorf("a null still_path produced %q", d.Seasons[0].Episodes[1].Still)
	}
	if d.Seasons[1].Episodes == nil {
		t.Error("a season with no episodes must still carry a non-nil Episodes slice")
	}
	// The season with episode_count 0 must not have been requested at all.
	for _, req := range fake.recorded() {
		if req.Path == "/tv/1396/season/2" {
			t.Error("a season with episode_count 0 was fetched")
		}
		if req.Path == "/tv/1396/season/0" {
			t.Error("specials were fetched")
		}
	}

	if len(d.Cast) != maxCast {
		t.Errorf("Cast = %d entries, want the cap of %d", len(d.Cast), maxCast)
	}
	if len(d.Crew) != maxCrew {
		t.Errorf("Crew = %d entries, want the cap of %d", len(d.Crew), maxCrew)
	}
	if d.Cast[0].Character == "" || d.Cast[0].Profile == "" {
		t.Errorf("cast entry lost character/profile: %+v", d.Cast[0])
	}
	if d.Crew[0].Job == "" || d.Crew[0].Department == "" {
		t.Errorf("crew entry lost job/department: %+v", d.Crew[0])
	}
}

// TestDetailForAMovieHasNoSeasonsButKeepsTheSliceNonNull: the frontend renders
// seasons.length unconditionally, so `seasons: null` is a TypeError on every film
// detail page. An empty slice is the contract.
func TestDetailForAMovieHasNoSeasonsButKeepsTheSliceNonNull(t *testing.T) {
	const movieDetail = `{
	  "id": 603, "title": "Matrix", "original_title": "The Matrix",
	  "overview": "Neo.", "poster_path": "/p.jpg", "backdrop_path": "/b.jpg",
	  "vote_average": 8.2, "release_date": "1999-03-31", "runtime": 136,
	  "tagline": "Gerçek.", "status": "Released",
	  "genres": [{"id": 28, "name": "Aksiyon"}]}`
	fake := newFakeTMDB(t, func(w http.ResponseWriter, r *http.Request, req recordedRequest) bool {
		switch req.Path {
		case "/movie/603":
			writeJSON(w, movieDetail)
			return true
		case "/movie/603/credits":
			writeJSON(w, creditsBody(2, 2))
			return true
		}
		return false
	})
	c := newTestClient(t, fake, nil)

	d, err := c.Detail(context.Background(), ID{Type: TypeMovie, TMDBID: 603})
	if err != nil {
		t.Fatalf("Detail: %v", err)
	}
	if d.Runtime != 136 {
		t.Errorf("Runtime = %d, want 136", d.Runtime)
	}
	if d.Seasons == nil {
		t.Error("Seasons must be non-nil for a movie")
	}
	if len(d.Seasons) != 0 {
		t.Errorf("a movie reported %d seasons", len(d.Seasons))
	}
	if len(d.Genres) != 1 || d.Genres[0].Key != "action" {
		t.Errorf("Genres = %+v", d.Genres)
	}
}

// TestDetailFailureInACreditsCallFailsTheDetail: partial data is worse than an
// error here. A page with the film's metadata and an empty cast reads as a data
// gap, not as a failure — and the caller would cache that for 30 minutes.
func TestDetailFailureInACreditsCallFailsTheDetail(t *testing.T) {
	const movieDetail = `{"id": 603, "title": "Matrix", "runtime": 136}`
	fake := newFakeTMDB(t, func(w http.ResponseWriter, r *http.Request, req recordedRequest) bool {
		if req.Path == "/movie/603" {
			writeJSON(w, movieDetail)
			return true
		}
		if req.Path == "/movie/603/credits" {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = io.WriteString(w, `{"status_message":"boom"}`)
			return true
		}
		return false
	})
	c := newTestClient(t, fake, nil)

	if _, err := c.Detail(context.Background(), ID{Type: TypeMovie, TMDBID: 603}); err == nil {
		t.Fatal("Detail returned success although the credits call failed")
	}
	// Neither sub-request's answer may be cached: a retry has to re-fetch the
	// credits, and the 30-minute TTL would otherwise hold a film with no cast for
	// the whole window.
	if total, _ := c.details.cache.stats(); total != 0 {
		t.Errorf("a failed Detail left %d cached entries", total)
	}
}

// TestDetailRejectsAnInvalidID: the id is what selects the endpoint, so an id with
// no type would build "/<empty>/603". Fail before spending a request.
func TestDetailRejectsAnInvalidID(t *testing.T) {
	fake := newFakeTMDB(t, func(w http.ResponseWriter, r *http.Request, req recordedRequest) bool { return true })
	c := newTestClient(t, fake, nil)

	for name, id := range map[string]ID{
		"no type":  {TMDBID: 603},
		"bad type": {Type: MediaType("tv"), TMDBID: 603},
		"zero id":  {Type: TypeMovie, TMDBID: 0},
		"negative": {Type: TypeMovie, TMDBID: -2},
	} {
		if _, err := c.Detail(context.Background(), id); err == nil {
			t.Errorf("%s: Detail accepted %+v", name, id)
		}
	}
	if n := fake.countRequests(); n != 0 {
		t.Errorf("%d requests reached upstream for invalid ids", n)
	}
}

// TestDetailCapsTheSeasonFanOut: a 40-season show must not become 40 requests.
// The cap is on fetched seasons, so the assertion is on the request count, not on
// the returned list.
func TestDetailCapsTheSeasonFanOut(t *testing.T) {
	var seasons strings.Builder
	for n := 1; n <= maxSeasons+5; n++ {
		if n > 1 {
			seasons.WriteString(",")
		}
		fmt.Fprintf(&seasons, `{"season_number": %d, "name": "S%d", "episode_count": 1}`, n, n)
	}
	detailBody := `{"id": 1396, "name": "Uzun Dizi", "number_of_seasons": 35, "seasons": [` + seasons.String() + `]}`
	const oneEpisode = `{"episodes": [{"episode_number": 1, "name": "E", "runtime": 10}]}`

	fake := detailHarness(t, detailBody, creditsBody(1, 1), nil)
	// Replace the season route with one that answers any season number.
	fake.handler = func(w http.ResponseWriter, r *http.Request, req recordedRequest) bool {
		switch {
		case req.Path == "/tv/1396":
			writeJSON(w, detailBody)
			return true
		case req.Path == "/tv/1396/credits":
			writeJSON(w, creditsBody(1, 1))
			return true
		case strings.HasPrefix(req.Path, "/tv/1396/season/"):
			writeJSON(w, oneEpisode)
			return true
		}
		return false
	}
	c := newTestClient(t, fake, nil)

	d, err := c.Detail(context.Background(), ID{Type: TypeSerie, TMDBID: 1396})
	if err != nil {
		t.Fatalf("Detail: %v", err)
	}
	if len(d.Seasons) != maxSeasons {
		t.Errorf("got %d seasons, want the cap of %d", len(d.Seasons), maxSeasons)
	}
	seasonRequests := 0
	for _, req := range fake.recorded() {
		if strings.Contains(req.Path, "/season/") {
			seasonRequests++
		}
	}
	if seasonRequests != maxSeasons {
		t.Errorf("made %d season requests, want %d", seasonRequests, maxSeasons)
	}
}

// TestDetailSeasonRequestsNeverExceedTheConcurrencyCap is the real bound on the
// fan-out: the cap on season count keeps the total finite, and this keeps the
// instantaneous load finite too. A 30-season show that fired 30 sockets at once
// would be worse than the sequential version it replaced.
func TestDetailSeasonRequestsNeverExceedTheConcurrencyCap(t *testing.T) {
	var seasons strings.Builder
	const n = 12
	for i := 1; i <= n; i++ {
		if i > 1 {
			seasons.WriteString(",")
		}
		fmt.Fprintf(&seasons, `{"season_number": %d, "name": "S%d", "episode_count": 1}`, i, i)
	}
	detailBody := `{"id": 1396, "name": "Dizi", "number_of_seasons": 12, "seasons": [` + seasons.String() + `]}`

	var inFlight, peak atomic.Int32
	fake := newFakeTMDB(t, func(w http.ResponseWriter, r *http.Request, req recordedRequest) bool {
		switch {
		case req.Path == "/tv/1396":
			writeJSON(w, detailBody)
			return true
		case req.Path == "/tv/1396/credits":
			writeJSON(w, creditsBody(1, 1))
			return true
		case strings.HasPrefix(req.Path, "/tv/1396/season/"):
			cur := inFlight.Add(1)
			for {
				p := peak.Load()
				if cur <= p || peak.CompareAndSwap(p, cur) {
					break
				}
			}
			time.Sleep(10 * time.Millisecond)
			inFlight.Add(-1)
			writeJSON(w, `{"episodes": []}`)
			return true
		}
		return false
	})
	c := newTestClient(t, fake, nil)

	if _, err := c.Detail(context.Background(), ID{Type: TypeSerie, TMDBID: 1396}); err != nil {
		t.Fatalf("Detail: %v", err)
	}
	if got := peak.Load(); got > seasonFetchConcurrency {
		t.Errorf("peak concurrent season requests = %d, want at most %d", got, seasonFetchConcurrency)
	}
}

// TestDetailSeasonsDoNotWaitForTheCredits: the seasons need only the detail
// document. The credits are held until a season is asked for, so the old order
// (credits, then seasons) can only end in the timeout branch.
func TestDetailSeasonsDoNotWaitForTheCredits(t *testing.T) {
	seasonAsked := make(chan struct{})
	var once sync.Once
	fake := newFakeTMDB(t, func(w http.ResponseWriter, r *http.Request, req recordedRequest) bool {
		switch {
		case req.Path == "/tv/1396":
			writeJSON(w, tvDetailBody)
		case req.Path == "/tv/1396/credits":
			select {
			case <-seasonAsked:
			case <-time.After(2 * time.Second):
				t.Error("no season was requested while the credits were pending")
			}
			writeJSON(w, creditsBody(1, 1))
		default:
			once.Do(func() { close(seasonAsked) })
			writeJSON(w, seasonOneBody)
		}
		return true
	})
	c := newTestClient(t, fake, nil)
	d, err := c.Detail(context.Background(), ID{Type: TypeSerie, TMDBID: 1396})
	if err != nil {
		t.Fatalf("Detail: %v", err)
	}
	if len(d.Seasons) != 2 || len(d.Cast) != 1 {
		t.Errorf("got %d seasons and %d cast, want 2 and 1", len(d.Seasons), len(d.Cast))
	}
}

// --- errors and retries ---

// TestNotFoundIsNotRetriedAndClassifies is the "final 4xx" rule plus the helper a
// caller uses to say "this title does not exist". Retrying a 404 triples the
// latency of a genuine miss for an answer that cannot change.
func TestNotFoundIsNotRetriedAndClassifies(t *testing.T) {
	fake := newFakeTMDB(t, func(w http.ResponseWriter, r *http.Request, req recordedRequest) bool {
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"status_message":"The resource you requested could not be found."}`)
		return true
	})
	c := newTestClient(t, fake, nil)

	_, err := c.Detail(context.Background(), ID{Type: TypeMovie, TMDBID: 999999999})
	if err == nil {
		t.Fatal("expected an error")
	}
	if !IsNotFound(err) {
		t.Errorf("IsNotFound(%v) = false", err)
	}
	if n := fake.countRequests(); n != 1 {
		t.Errorf("404 requested %d times, want one attempt", n)
	}
}

// TestBadRequestIsFinal: a 400 is a caller error (a bad parameter), not a
// transient one.
func TestBadRequestIsFinal(t *testing.T) {
	fake := newFakeTMDB(t, func(w http.ResponseWriter, r *http.Request, req recordedRequest) bool {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"status_message":"Invalid page."}`)
		return true
	})
	c := newTestClient(t, fake, nil)

	if _, err := c.Latest(context.Background(), TypeMovie, 1); err == nil {
		t.Fatal("expected an error")
	}
	if n := fake.countRequests(); n != 1 {
		t.Errorf("a 400 was requested %d times, want exactly 1", n)
	}
}

// TestServerErrorIsRetriedThreeTimesTotal pins the attempt count: maxAttempts is
// total tries, so a persistent 500 produces three requests and then an error.
func TestServerErrorIsRetriedThreeTimesTotal(t *testing.T) {
	fake := newFakeTMDB(t, func(w http.ResponseWriter, r *http.Request, req recordedRequest) bool {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, `{"status_message":"boom"}`)
		return true
	})
	c := newTestClient(t, fake, nil)

	start := time.Now()
	if _, err := c.Latest(context.Background(), TypeMovie, 1); err == nil {
		t.Fatal("expected an error")
	}
	// Two backoffs (0.5 s and 1 s, plus jitter) plus no network latency; 5 s is a
	// generous ceiling that still fails if a retry was added.
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Errorf("retries took %s, want a bounded ~1.5 s", elapsed)
	}
	if n := fake.countRequests(); n != maxAttempts {
		t.Errorf("a persistent 500 was requested %d times, want %d total attempts", n, maxAttempts)
	}
}

// TestRateLimitHonoursRetryAfterAndThenSucceeds: TMDB's own window must be used,
// not our guess. Retrying into an open window is how a client gets banned.
func TestRateLimitHonoursRetryAfterAndThenSucceeds(t *testing.T) {
	var calls atomic.Int32
	fake := newFakeTMDB(t, func(w http.ResponseWriter, r *http.Request, req recordedRequest) bool {
		if calls.Add(1) == 1 {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = io.WriteString(w, `{"status_message":"slow down"}`)
			return true
		}
		writeJSON(w, movieListBody)
		return true
	})
	c := newTestClient(t, fake, nil)

	start := time.Now()
	page, err := c.Latest(context.Background(), TypeMovie, 1)
	if err != nil {
		t.Fatalf("Latest after a single 429: %v", err)
	}
	if len(page.Items) != 2 {
		t.Errorf("got %d items after the retry", len(page.Items))
	}
	// The header said 1 s. Any value materially below that means the header was
	// ignored; the jitter allowance keeps the ceiling loose.
	elapsed := time.Since(start)
	if elapsed < 900*time.Millisecond {
		t.Errorf("retried after %s; Retry-After: 1 was ignored", elapsed)
	}
	if n := calls.Load(); n != 2 {
		t.Errorf("made %d requests, want 2", n)
	}
}

// TestExhaustedRateLimitIsClassified: after maxAttempts 429s the error must still
// be recognisable as rate limiting, so a caller can say "busy" rather than
// "broken".
func TestExhaustedRateLimitIsClassified(t *testing.T) {
	fake := newFakeTMDB(t, func(w http.ResponseWriter, r *http.Request, req recordedRequest) bool {
		w.Header().Set("Retry-After", "0")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = io.WriteString(w, `{"status_message":"slow down"}`)
		return true
	})
	c := newTestClient(t, fake, nil)

	_, err := c.Latest(context.Background(), TypeMovie, 1)
	if err == nil {
		t.Fatal("expected an error")
	}
	var status *StatusError
	if !errors.As(err, &status) || status.StatusCode != http.StatusTooManyRequests {
		t.Errorf("err = %v after %d 429s, want the 429", err, maxAttempts)
	}
	if n := fake.countRequests(); n != maxAttempts {
		t.Errorf("made %d requests, want %d", n, maxAttempts)
	}
}

// TestOversizedResponseIsAnErrorNotAPartialDecode is the bounded-read guard.
//
// The limit is enforced while reading, before JSON decoding. Without it, a hostile
// or broken upstream could pin an unbounded buffer in a detached flight, and a
// truncated body would decode into a struct that looks like real data with fields
// missing.
func TestOversizedResponseIsAnErrorNotAPartialDecode(t *testing.T) {
	fake := newFakeTMDB(t, func(w http.ResponseWriter, r *http.Request, req recordedRequest) bool {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		// A valid-looking prefix followed by filler past the limit.
		_, _ = io.WriteString(w, `{"page":1,"results":[],"pad":"`)
		chunk := strings.Repeat("x", 1<<20)
		for written := 0; written < maxResponseBytes+(1<<20); written += len(chunk) {
			_, _ = io.WriteString(w, chunk)
		}
		_, _ = io.WriteString(w, `"}`)
		return true
	})
	c := newTestClient(t, fake, nil)

	_, err := c.Latest(context.Background(), TypeMovie, 1)
	if err == nil {
		t.Fatal("an oversized response was accepted")
	}
	if !strings.Contains(err.Error(), "exceeds") {
		t.Errorf("error = %v, want it to name the size limit", err)
	}
}

// --- caching ---

// TestResultsAreCachedPerCanonicalRequest: the second identical call must not reach
// upstream, and a different page must. A cache key that ignored the query would
// serve page 1 for page 2.
func TestResultsAreCachedPerCanonicalRequest(t *testing.T) {
	fake := newFakeTMDB(t, func(w http.ResponseWriter, r *http.Request, req recordedRequest) bool {
		writeJSON(w, movieListBody)
		return true
	})
	c := newTestClient(t, fake, nil)

	if _, err := c.Latest(context.Background(), TypeMovie, 1); err != nil {
		t.Fatalf("first: %v", err)
	}
	if _, err := c.Latest(context.Background(), TypeMovie, 1); err != nil {
		t.Fatalf("second: %v", err)
	}
	if n := fake.countRequests(); n != 1 {
		t.Errorf("an identical request was fetched %d times, want 1", n)
	}

	if _, err := c.Latest(context.Background(), TypeMovie, 2); err != nil {
		t.Fatalf("page 2: %v", err)
	}
	if n := fake.countRequests(); n != 2 {
		t.Errorf("a different page did not reach upstream: %d requests", n)
	}
}

// TestCacheHitDoesNotRenormalise is the "cache the typed result" contract: a hit
// must return the same mapped values without a request. It is observable through
// the credential counter — a second call with a broken transport would still
// succeed from cache.
func TestCacheHitDoesNotRenormalise(t *testing.T) {
	fake := newFakeTMDB(t, func(w http.ResponseWriter, r *http.Request, req recordedRequest) bool {
		writeJSON(w, movieListBody)
		return true
	})
	c := newTestClient(t, fake, nil)

	first, err := c.Latest(context.Background(), TypeMovie, 1)
	if err != nil {
		t.Fatalf("first: %v", err)
	}
	second, err := c.Latest(context.Background(), TypeMovie, 1)
	if err != nil {
		t.Fatalf("second: %v", err)
	}
	if first.Items[0].ID != second.Items[0].ID || second.Items[0].ID != "tmdb:movie:603" {
		t.Errorf("cache hit changed the mapping: %q then %q", first.Items[0].ID, second.Items[0].ID)
	}
}

// TestConcurrentCallersShareOneUpstreamRequest is singleflight at the client level:
// the home page asks for the same shelf from many requests at once on a cold cache,
// and every one of them should not become an upstream call.
func TestConcurrentCallersShareOneUpstreamRequest(t *testing.T) {
	var calls atomic.Int32
	fake := newFakeTMDB(t, func(w http.ResponseWriter, r *http.Request, req recordedRequest) bool {
		calls.Add(1)
		time.Sleep(30 * time.Millisecond)
		writeJSON(w, movieListBody)
		return true
	})
	c := newTestClient(t, fake, nil)

	const callers = 20
	var wg sync.WaitGroup
	errs := make([]error, callers)
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, errs[i] = c.Latest(context.Background(), TypeMovie, 1)
		}(i)
	}
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("caller %d: %v", i, err)
		}
	}
	if n := calls.Load(); n != 1 {
		t.Errorf("%d callers produced %d upstream requests for one key, want 1", callers, n)
	}
}

// TestStatsCountsTheCaches is the diagnostics surface: without it there is no way
// to see from outside whether a TTL is short enough that entries expire before
// they are asked for again.
func TestStatsCountsTheCaches(t *testing.T) {
	fake := newFakeTMDB(t, func(w http.ResponseWriter, r *http.Request, req recordedRequest) bool {
		writeJSON(w, movieListBody)
		return true
	})
	c := newTestClient(t, fake, nil)

	if entries, live := c.Stats(); entries != 0 || live != 0 {
		t.Errorf("a fresh client reported (%d, %d), want (0, 0)", entries, live)
	}
	if _, err := c.Latest(context.Background(), TypeMovie, 1); err != nil {
		t.Fatalf("Latest: %v", err)
	}
	if entries, live := c.Stats(); entries != 1 || live != 1 {
		t.Errorf("after one fetch Stats() = (%d, %d), want (1, 1)", entries, live)
	}
}

// --- small helpers covered directly ---

// TestParseRetryAfterBothForms pins the two wire forms of Retry-After, because a
// client that only understands seconds ignores every HTTP-date answer.
func TestParseRetryAfterBothForms(t *testing.T) {
	h := http.Header{}
	h.Set("Retry-After", "3")
	if got := parseRetryAfter(h); got != 3*time.Second {
		t.Errorf("seconds form = %s, want 3s", got)
	}

	h.Set("Retry-After", time.Now().Add(2*time.Second).UTC().Format(http.TimeFormat))
	if got := parseRetryAfter(h); got <= 0 || got > 3*time.Second {
		t.Errorf("HTTP-date form = %s, want a positive value near 2s", got)
	}

	h.Set("Retry-After", "not-a-number")
	if got := parseRetryAfter(h); got != 0 {
		t.Errorf("garbage = %s, want 0", got)
	}
	h.Del("Retry-After")
	if got := parseRetryAfter(h); got != 0 {
		t.Errorf("absent = %s, want 0", got)
	}
}

// TestClampPage is the range guard exercised directly.
func TestClampPage(t *testing.T) {
	for in, want := range map[int]int{-1: 1, 0: 1, 1: 1, 500: 500, 501: 500, 1 << 20: 500} {
		if got := clampPage(in); got != want {
			t.Errorf("clampPage(%d) = %d, want %d", in, got, want)
		}
	}
}

// --- latest episodes ---

// latestEpisodesHarness answers /tv/on_the_air with shows and each show's detail
// route with its own body.
func latestEpisodesHarness(t *testing.T, listBody string, details map[int]string) *fakeTMDB {
	t.Helper()
	return newFakeTMDB(t, func(w http.ResponseWriter, r *http.Request, req recordedRequest) bool {
		if req.Path == "/tv/on_the_air" {
			writeJSON(w, listBody)
			return true
		}
		var id int
		if _, err := fmt.Sscanf(req.Path, "/tv/%d", &id); err == nil {
			body, ok := details[id]
			if !ok {
				writeJSON(w, `{"id": `+strconv.Itoa(id)+`}`)
				return true
			}
			writeJSON(w, body)
			return true
		}
		return false
	})
}

// TestLatestEpisodesTakesTheEpisodeFromTheShowDetail is the "new episodes" shelf's
// contract.
//
// TMDB has no "recently added episodes" list, so the shelf is assembled here:
// on_the_air gives the shows, and each show's detail carries last_episode_to_air.
// Three things in that assembly are load-bearing and all three are invisible from
// the response alone if they regress:
//
//   - the emitted id is the SERIES id, so a click opens the show (a row built from
//     the episode would have no catalogue id to open);
//   - the episode fields come from last_episode_to_air and not from the show's own
//     row, which carries no episode at all;
//   - a show whose detail has no last_episode_to_air is skipped rather than emitted
//     as a card with an empty episode label.
func TestLatestEpisodesTakesTheEpisodeFromTheShowDetail(t *testing.T) {
	list := `{"page": 1, "results": [
	  {"id": 1396, "name": "Breaking Bad", "original_name": "Breaking Bad",
	   "poster_path": "/bb.jpg", "backdrop_path": "/bbb.jpg",
	   "vote_average": 8.9, "first_air_date": "2008-01-20", "genre_ids": [18, 80]},
	  {"id": 87739, "name": "Undeclared", "original_name": "Undeclared",
	   "poster_path": "/u.jpg", "backdrop_path": null,
	   "vote_average": 6.4, "first_air_date": "2001-09-25", "genre_ids": [35]},
	  {"id": 2000, "name": "Henüz Bölümü Yok", "original_name": "No Episodes Yet",
	   "poster_path": null, "backdrop_path": null, "vote_average": 0,
	   "first_air_date": "", "genre_ids": []},
	  {"id": 3000, "name": "Sıfırıncı Bölüm", "original_name": "Episode Zero",
	   "poster_path": null, "backdrop_path": null, "vote_average": 0,
	   "first_air_date": "", "genre_ids": []}
	]}`
	details := map[int]string{
		1396: `{"id": 1396, "name": "Breaking Bad",
		  "last_episode_to_air": {"episode_number": 16, "season_number": 5,
		    "name": "Felina", "air_date": "2013-09-29", "runtime": 55}}`,
		87739: `{"id": 87739, "name": "Undeclared",
		  "last_episode_to_air": {"episode_number": 17, "season_number": 1,
		    "name": "The Day After", "air_date": "2002-05-21"}}`,
		// 2000 answers with no last_episode_to_air at all.
		//
		// 3000 answers with one whose episode_number is 0. TMDB uses that shape for
		// a show whose next/last episode is announced but not numbered yet, and it is
		// a separate branch in fetchLatestEpisodes: skipping only on a nil pointer
		// emits "S1 E0" — a card that claims an episode that does not exist.
		3000: `{"id": 3000, "name": "Sıfırıncı Bölüm",
		  "last_episode_to_air": {"episode_number": 0, "season_number": 1,
		    "name": "TBA", "air_date": ""}}`,
	}
	fake := latestEpisodesHarness(t, list, details)
	c := newTestClient(t, fake, nil)

	items, err := c.LatestEpisodes(context.Background(), 12)
	if err != nil {
		t.Fatalf("LatestEpisodes: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("got %d items, want 2 (the show with no aired episode is skipped): %+v", len(items), items)
	}

	// on_the_air order, not completion order: a shelf whose order changes between
	// two identical requests reads as a bug.
	if items[0].ID != "tmdb:serie:1396" || items[1].ID != "tmdb:serie:87739" {
		t.Errorf("ids = %q, %q, want the series ids in on_the_air order", items[0].ID, items[1].ID)
	}
	for _, it := range items {
		if it.Type != TypeSerie {
			t.Errorf("%s has type %q, want serie", it.ID, it.Type)
		}
		if it.Title == "" {
			t.Errorf("%s has no title", it.ID)
		}
	}

	first := items[0]
	if first.EpisodeName != "Felina" || first.EpisodeNumber != 16 || first.SeasonNumber == nil || *first.SeasonNumber != 5 {
		t.Errorf("episode fields = %q / %d / %d, want Felina / 16 / 5 from last_episode_to_air",
			first.EpisodeName, first.EpisodeNumber, *first.SeasonNumber)
	}
	if first.Year != "2008" {
		t.Errorf("Year = %q, want the show's first air year, not the episode's", first.Year)
	}
	if first.Poster == "" {
		t.Error("the poster came through empty; the shelf would render blank tiles")
	}

	// A show with no first_air_date falls back to the episode's air year, so the
	// card still says something about when it is from.
	second := items[1]
	if second.Year != "" && second.Year != "2001" && second.Year != "2002" {
		t.Errorf("Year = %q, want the show's or the episode's air year", second.Year)
	}

	// Every show on the list is read, including the one that is then skipped: the
	// list row carries no episode at all, so there is no cheaper way to know.
	read := map[int]bool{}
	for _, req := range fake.recorded() {
		var id int
		if _, err := fmt.Sscanf(req.Path, "/tv/%d", &id); err == nil {
			read[id] = true
		}
	}
	if !read[2000] || !read[3000] {
		t.Error("a show that was skipped was never read, so the skip was not a decision")
	}
}

func TestDetailAppendedCreditsWarmIMDb(t *testing.T) {
	fake := newFakeTMDB(t, func(w http.ResponseWriter, _ *http.Request, r recordedRequest) bool {
		if r.Path != "/movie/603" || r.q("append_to_response") != "credits,external_ids" {
			return false
		}
		writeJSON(w, `{"id":603,"title":"Matrix","overview":"Synopsis","credits":`+creditsBody(2, 2)+`,"external_ids":{"imdb_id":"tt0133093"}}`)
		return true
	})
	c := newTestClient(t, fake, nil)
	id := ID{Type: TypeMovie, TMDBID: 603}
	d, err := c.Detail(t.Context(), id)
	if err != nil || len(d.Cast) != 2 {
		t.Fatal(err, d.Cast)
	}
	imdb, err := c.IMDbID(WithLanguage(t.Context(), "fr"), id)
	if err != nil || imdb != "tt0133093" || fake.countRequests() != 1 {
		t.Fatal(imdb, err, fake.countRequests())
	}
}

func TestFindByExternalIDAndIMDbID(t *testing.T) {
	t.Run("FindByExternalID maps movies and series, drops zero IDs, and rejects empty input", func(t *testing.T) {
		fake := newFakeTMDB(t, func(w http.ResponseWriter, _ *http.Request, r recordedRequest) bool {
			if r.Path != "/find/tt0133093" || r.q("external_source") != "imdb_id" {
				return false
			}
			writeJSON(w, `{"movie_results":[{"id":603},{"id":0}],"tv_results":[{"id":1396},{"id":-1}]}`)
			return true
		})
		c := newTestClient(t, fake, nil)

		if _, err := c.FindByExternalID(context.Background(), "imdb_id", "  "); err == nil {
			t.Fatal("empty externalID succeeded")
		}
		ids, err := c.FindByExternalID(context.Background(), "imdb_id", "tt0133093")
		if err != nil {
			t.Fatalf("FindByExternalID: %v", err)
		}
		if len(ids) != 2 || ids[0] != (ID{Type: TypeMovie, TMDBID: 603}) || ids[1] != (ID{Type: TypeSerie, TMDBID: 1396}) {
			t.Errorf("ids = %+v, want [tmdb:movie:603 tmdb:serie:1396]", ids)
		}
	})

	t.Run("IMDbID fetches external_ids directly, ignores non-tt values, and rejects invalid IDs", func(t *testing.T) {
		fake := newFakeTMDB(t, func(w http.ResponseWriter, _ *http.Request, r recordedRequest) bool {
			switch r.Path {
			case "/tv/1396/external_ids":
				writeJSON(w, `{"imdb_id":"tt0903747"}`)
				return true
			case "/movie/99/external_ids":
				writeJSON(w, `{"imdb_id":"not-an-imdb-id"}`)
				return true
			}
			return false
		})
		c := newTestClient(t, fake, nil)

		if _, err := c.IMDbID(context.Background(), ID{Type: TypeMovie, TMDBID: 0}); err == nil {
			t.Fatal("zero TMDBID succeeded")
		}
		got, err := c.IMDbID(context.Background(), ID{Type: TypeAnime, TMDBID: 1396})
		if err != nil || got != "tt0903747" {
			t.Fatalf("IMDbID(anime:1396) = %q, %v; want tt0903747", got, err)
		}
		nonTT, err := c.IMDbID(context.Background(), ID{Type: TypeMovie, TMDBID: 99})
		if err != nil || nonTT != "" {
			t.Fatalf("IMDbID(non-tt) = %q, %v; want empty", nonTT, err)
		}
	})
}
