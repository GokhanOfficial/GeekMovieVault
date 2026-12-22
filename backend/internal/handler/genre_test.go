package handler

import (
	"context"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jmoiron/sqlx"
	_ "github.com/mattn/go-sqlite3"

	"geekmovievault/internal/catalog"
)

func urlEscape(s string) string { return url.QueryEscape(s) }

// genreKeysOfResponse returns the category keys from a /genres payload.
func genreKeysOfResponse(t *testing.T, body map[string]any) []string {
	t.Helper()
	items := mediaItemsOf(t, body["genres"])
	out := make([]string, 0, len(items))
	for _, g := range items {
		key, _ := g["key"].(string)
		out = append(out, key)
	}
	return out
}

func hasString(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

// TestGenresEndpointListsEveryCategory is the delivery goal: the category menu
// that finally makes every category reachable.
//
// The old hard-coded map had ten entries, and five of them (comedy, drama,
// horror, romance, scifi) were never referenced by any menu or route — they
// existed in the code and were unreachable from the product. This is the test
// that fails if any of them is dropped again.
func TestGenresEndpointListsEveryCategory(t *testing.T) {
	h, _ := newTestHandler(t)

	rec := doGet(h.Genres, "/api/media/genres")
	statusIs(t, rec, http.StatusOK)
	body := decodeMap(t, rec)

	// 20 seeded rows minus the deleted `korean` row: TMDB has no Korean genre.
	const want = 19
	if count, _ := body["count"].(float64); int(count) != want {
		t.Errorf("count = %v, want %d", body["count"], want)
	}
	keys := genreKeysOfResponse(t, body)
	if len(keys) != want {
		t.Errorf("genres has %d entries, want %d: %v", len(keys), want, keys)
	}
	for _, key := range []string{"comedy", "drama", "horror", "romance", "scifi"} {
		if !hasString(keys, key) {
			t.Errorf("category %q is unreachable again; it exists in the dictionary but is missing from the menu", key)
		}
	}
	// The old panel's "korean" is a language filter (with_original_language=ko),
	// not a genre, and 10769 is not a TMDB genre id. Offering it in the menu would
	// be a link that 400s on every click.
	if hasString(keys, "korean") {
		t.Error("the menu still offers `korean`, which is not a TMDB genre")
	}

	// Every entry needs a Turkish label and a movie id or the menu renders blanks
	// (or a browse filters on id 0).
	for _, g := range mediaItemsOf(t, body["genres"]) {
		if g["label_tr"] == "" || g["label_tr"] == nil {
			t.Errorf("genre %v has no Turkish label", g["key"])
		}
		if g["movie_id"] == nil || g["movie_id"].(float64) == 0 {
			t.Errorf("genre %v has no movie_id", g["key"])
		}
	}
}

// TestGenresCarriesBothIDSpaceColumns is the two-id-space contract on the menu.
//
// TMDB numbers film and TV genres separately, so a menu entry has to publish both
// or the client cannot know which categories a series browse can offer. `action`
// is 28/10759; `thriller` is film-only and its tv_id must be absent rather than 0
// (a 0 would look like a real id to a client that does not special-case it).
func TestGenresCarriesBothIDSpaceColumns(t *testing.T) {
	h, _ := newTestHandler(t)

	body := decodeMap(t, doGet(h.Genres, "/api/media/genres"))
	byKey := map[string]map[string]any{}
	for _, g := range mediaItemsOf(t, body["genres"]) {
		byKey[g["key"].(string)] = g
	}

	if got := byKey["action"]["movie_id"]; got != float64(28) {
		t.Errorf("action.movie_id = %v, want 28", got)
	}
	if got := byKey["action"]["tv_id"]; got != float64(10759) {
		t.Errorf("action.tv_id = %v, want 10759", got)
	}
	if got := byKey["thriller"]["movie_id"]; got != float64(53) {
		t.Errorf("thriller.movie_id = %v, want 53", got)
	}
	if _, present := byKey["thriller"]["tv_id"]; present {
		t.Errorf("thriller.tv_id = %v, want the field omitted: TMDB has no TV id for it", byKey["thriller"]["tv_id"])
	}
}

// TestGenresReportsTheDatabaseSource distinguishes a real table read from the
// fallback, so an operator can see which one is being served.
func TestGenresReportsTheDatabaseSource(t *testing.T) {
	h, _ := newTestHandler(t)
	rec := doGet(h.Genres, "/api/media/genres")
	statusIs(t, rec, http.StatusOK)
	if got := decodeMap(t, rec)["source"]; got != "database" {
		t.Errorf("source = %v, want \"database\"", got)
	}
}

// TestGenresFallsBackToTheCatalogueWhenTheTableIsMissing is the "menu is never
// empty" guard. A database that predates the genre migration (or a failed
// migration) must not make the whole category system disappear.
func TestGenresFallsBackToTheCatalogueWhenTheTableIsMissing(t *testing.T) {
	db := newUnmigratedTestDB(t)
	h := &Handler{DB: db, Catalog: newFakeCatalog()}

	rec := doGet(h.Genres, "/api/media/genres")
	statusIs(t, rec, http.StatusOK)
	body := decodeMap(t, rec)

	if body["source"] != "tmdb" {
		t.Errorf("source = %v, want \"tmdb\" when the genres table is unreadable", body["source"])
	}
	if count, _ := body["count"].(float64); count == 0 {
		t.Error("the catalogue fallback produced an empty menu")
	}
	for _, want := range []string{"action", "comedy", "crime"} {
		if !hasString(genreKeysOfResponse(t, body), want) {
			t.Errorf("fallback dictionary is missing %q", want)
		}
	}
	if body["version"] == "" || body["version"] == nil {
		t.Error("version is empty; the client cannot tell a fallback payload from a real one")
	}
}

// TestGenreRejectsAnUnknownKey keeps a typo from producing an upstream call with a
// garbage id.
func TestGenreRejectsAnUnknownKey(t *testing.T) {
	h, fake := newTestHandler(t)

	for _, key := range []string{"bogus", "act1on", "scifi2", "korean"} {
		rec := doGet(h.Genre, "/api/media/genre/"+key, withPathValue("genreKey", key))
		statusIs(t, rec, http.StatusNotFound)
		bodyContains(t, rec, "not found")
	}
	// Genres() is the dictionary read every route needs; Discover is the actual
	// listing, and that is what must not have run.
	if got := fake.countFor("Discover"); got != 0 {
		t.Errorf("Discover calls = %d for an unknown genre key, want 0", got)
	}
}

// TestGenreRejectsAnInjectedMediaType is the URL-injection guard. The previous
// handler forwarded any client string verbatim into the upstream path, so a
// caller could push arbitrary characters into the URL (and poison the cache key
// space).
func TestGenreRejectsAnInjectedMediaType(t *testing.T) {
	h, fake := newTestHandler(t)

	for _, mt := range []string{"<script>", "movie/../../admin", "mov ie", "MOVIE;drop", "1", "tv"} {
		rec := doGet(h.Genre, "/api/media/genre/action?media_type="+urlEscape(mt),
			withPathValue("genreKey", "action"))
		statusIs(t, rec, http.StatusBadRequest)
		bodyContains(t, rec, "media_type")
	}
	if got := fake.countFor("Discover"); got != 0 {
		t.Errorf("Discover calls = %d for an invalid media_type, want 0", got)
	}
}

// TestGenreDefaultsToMovies keeps an untyped request well defined: the shelf is a
// movie discover, not an error and not an unfiltered listing.
func TestGenreDefaultsToMovies(t *testing.T) {
	h, fake := newTestHandler(t)

	rec := doGet(h.Genre, "/api/media/genre/action", withPathValue("genreKey", "action"))
	statusIs(t, rec, http.StatusOK)

	if len(fake.discoverQueries) != 1 {
		t.Fatalf("%d discover calls, want 1", len(fake.discoverQueries))
	}
	q := fake.discoverQueries[0]
	if q.MediaType != catalog.TypeMovie {
		t.Errorf("discover media type = %q, want movie (an empty type must default to movie)", q.MediaType)
	}
	if len(q.GenreIDs) != 1 || q.GenreIDs[0] != actionMovieID {
		t.Errorf("discover genre ids = %v, want [%d]", q.GenreIDs, actionMovieID)
	}
	if items := mediaItemsOf(t, decodeMap(t, rec)["items"]); len(items) == 0 {
		t.Error("items is empty for a healthy genre")
	}
}

// TestGenreUsesTheSeriesIDSpace is the two-id-space guard on the shelf: a series
// browse of `action` must ask for 10759, not 28. TMDB answers the wrong id with an
// empty page rather than an error, so a wrong id is a silently empty shelf.
func TestGenreUsesTheSeriesIDSpace(t *testing.T) {
	h, fake := newTestHandler(t)

	rec := doGet(h.Genre, "/api/media/genre/action?media_type=serie", withPathValue("genreKey", "action"))
	statusIs(t, rec, http.StatusOK)

	if len(fake.discoverQueries) != 1 {
		t.Fatalf("%d discover calls, want 1", len(fake.discoverQueries))
	}
	q := fake.discoverQueries[0]
	if q.MediaType != catalog.TypeSerie {
		t.Errorf("discover media type = %q, want serie", q.MediaType)
	}
	if len(q.GenreIDs) != 1 || q.GenreIDs[0] != actionTVID {
		t.Errorf("discover genre ids = %v, want [%d]: action is %d for films but %d for series",
			q.GenreIDs, actionTVID, actionMovieID, actionTVID)
	}
}

// TestGenreRejectsAFilmOnlyCategoryForSeries keeps a movie-only category from
// becoming a silent empty shelf: `history` is 36 in the film space and has no TV
// id, so the answer is a 400 naming the reason.
func TestGenreRejectsAFilmOnlyCategoryForSeries(t *testing.T) {
	h, fake := newTestHandler(t)

	rec := doGet(h.Genre, "/api/media/genre/"+historyKey+"?media_type=serie", withPathValue("genreKey", historyKey))
	statusIs(t, rec, http.StatusBadRequest)
	bodyContains(t, rec, historyKey)
	bodyContains(t, rec, "films only")

	if got := fake.countFor("Discover"); got != 0 {
		t.Errorf("Discover calls = %d, want 0: an unfilterable category must be refused before the catalogue is asked", got)
	}
}

// TestGenreResolvesTheUpstreamIDFromTheDatabaseTable keeps the table the single
// source of truth for the operator's presentation fields: renaming a category in
// the table changes the label the shelf reports, without a code change.
func TestGenreResolvesTheUpstreamIDFromTheDatabaseTable(t *testing.T) {
	h, _ := newTestHandler(t)

	if _, err := h.DB.Exec("UPDATE genres SET label_tr = 'Özel Kategori' WHERE key = 'action'"); err != nil {
		t.Fatal(err)
	}
	h.genreMu.Lock()
	h.genreSnap = nil
	h.genreMu.Unlock()

	rec := doGet(h.Genre, "/api/media/genre/action", withPathValue("genreKey", "action"))
	statusIs(t, rec, http.StatusOK)
	if got := decodeMap(t, rec)["genre"]; got != "Özel Kategori" {
		t.Errorf("genre label = %v, want the value from the genres table", got)
	}
}

// TestGenreCachesTheDictionaryRead keeps SQLite off the hot path: browsing a
// category is per-user and frequent, and re-reading 20 rows every time is pure
// waste.
func TestGenreCachesTheDictionaryRead(t *testing.T) {
	h, _ := newTestHandler(t)

	first := h.genres(t.Context())
	if first.source != "database" {
		t.Fatalf("first load source = %q", first.source)
	}
	if second := h.genres(t.Context()); first != second {
		t.Error("the genres snapshot is re-read on every call; the 60s cache is not working")
	}
}

// TestGenresStampedeCollapsesToASingleQuery is the fix for the reload stampede.
//
// The TTL check happened *before* the lock was taken and the load *outside* it, so
// in the instant the TTL expired every concurrent request saw a stale snapshot,
// decided to reload, and issued its own identical SELECT — the whole request
// concurrency, at once, against one SQLite file. Home makes it worse: it calls
// genres() several times per request (once for the cache version, once per genre
// shelf).
//
// The spy holds the genres SELECT open, so without collapsing every caller really
// would do its own query.
func TestGenresStampedeCollapsesToASingleQuery(t *testing.T) {
	h, spy := newSpyHandler(t, nil)

	// Load once so the snapshot is warm, then expire it the way a TTL boundary
	// does. The hook is armed only now: holding the first query would run into the
	// handler's own load timeout rather than the stampede.
	if snap := h.genres(t.Context()); snap.source != "database" {
		t.Fatalf("first load source = %q", snap.source)
	}
	h.genreMu.Lock()
	h.genreSnap = nil
	h.genreMu.Unlock()

	spy.setHold(func(ctx context.Context, stmt string) error {
		if strings.Contains(stmt, "FROM genres") {
			// Long enough that every caller below is inside the reload.
			select {
			case <-time.After(200 * time.Millisecond):
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		return nil
	})
	spy.reset()

	const callers = 40
	snapshots := make([]*genreSnapshot, callers)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < callers; i++ {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			snapshots[i] = h.genres(t.Context())
		}()
	}
	close(start)
	wg.Wait()

	if got := spy.count("FROM genres"); got != 1 {
		t.Errorf("genres SELECT count = %d for %d concurrent callers, want 1: "+
			"the reload stampede is not collapsed", got, callers)
	}
	for i, snap := range snapshots {
		if snap == nil {
			t.Fatalf("caller %d got no snapshot", i)
		}
		if snap != snapshots[0] {
			t.Errorf("caller %d received a different snapshot object; the flight result is not shared", i)
		}
	}
	if snapshots[0].source != "database" {
		t.Errorf("source = %q, want database", snapshots[0].source)
	}
}

// TestGenresFallsBackWhenEveryCategoryIsDisabled is the last-resort guard: if an
// operator hides everything, the menu must still render the dictionary rather than
// a blank screen.
func TestGenresFallsBackWhenEveryCategoryIsDisabled(t *testing.T) {
	h, _ := newTestHandler(t)

	if _, err := h.DB.Exec("UPDATE genres SET enabled = 0"); err != nil {
		t.Fatal(err)
	}
	h.genreMu.Lock()
	h.genreSnap = nil
	h.genreMu.Unlock()

	rec := doGet(h.Genres, "/api/media/genres")
	statusIs(t, rec, http.StatusOK)
	body := decodeMap(t, rec)
	if n := len(genreKeysOfResponse(t, body)); n == 0 {
		t.Error("/genres listed nothing with everything disabled, want the full dictionary as a last resort")
	}
	if body["source"] != "tmdb" {
		t.Errorf("source = %v, want \"tmdb\" to flag the fallback", body["source"])
	}
}

// TestDisabledCategoriesLeaveTheMenuButKeepTheirShelf keeps `enabled` an honest UI
// preference: it hides a category from the menu and does not delete the row or the
// home-page shelf that uses it.
func TestDisabledCategoriesLeaveTheMenuButKeepTheirShelf(t *testing.T) {
	h, _ := newTestHandler(t)

	if _, err := h.DB.Exec("UPDATE genres SET enabled = 0 WHERE key = 'action'"); err != nil {
		t.Fatal(err)
	}
	h.genreMu.Lock()
	h.genreSnap = nil
	h.genreMu.Unlock()

	keys := genreKeysOfResponse(t, decodeMap(t, doGet(h.Genres, "/api/media/genres")))
	if hasString(keys, "action") {
		t.Error("a disabled category is still offered in the menu")
	}
	if !hasString(keys, "comedy") {
		t.Error("disabling one category hid the others too")
	}

	// The shelf itself still works: the id is the catalogue's, not the operator's.
	rec := doGet(h.Genre, "/api/media/genre/action", withPathValue("genreKey", "action"))
	statusIs(t, rec, http.StatusOK)
	if items := mediaItemsOf(t, decodeMap(t, rec)["items"]); len(items) == 0 {
		t.Error("the shelf of a disabled category is empty; only the menu entry should have gone")
	}
}

// newUnmigratedTestDB opens a database with no schema at all, simulating a
// deployment that predates the genre/media-cache migrations.
func newUnmigratedTestDB(t *testing.T) *sqlx.DB {
	t.Helper()
	dir, err := os.MkdirTemp("", "gmv-legacy-test-")
	if err != nil {
		t.Fatalf("temp dir: %v", err)
	}
	dsn := "file:" + filepath.Join(dir, "legacy.db") + "?_foreign_keys=ON"
	db, err := sqlx.Open("sqlite3", dsn)
	if err != nil {
		_ = os.RemoveAll(dir)
		t.Fatalf("open: %v", err)
	}
	db.SetMaxOpenConns(4)
	t.Cleanup(func() {
		_ = db.Close()
		_ = os.RemoveAll(dir)
	})
	return db
}
