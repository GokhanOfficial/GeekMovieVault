package handler

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"testing"

	"geekmovievault/internal/catalog"
	"geekmovievault/internal/models"
)

// mediaID renders the canonical id for a fixture row, so no test spells the
// "tmdb:<type>:<n>" form by hand and a format change breaks one place.
func mediaID(tmdbID int, mediaType string) string {
	return catalog.ID{Type: catalog.MediaType(mediaType), TMDBID: tmdbID}.String()
}

// favoritesOut is the decoded shape of GET /api/favorites.
type favoritesOut struct {
	Items []struct {
		ID        int              `json:"id"`
		UserID    int              `json:"user_id"`
		MediaID   string           `json:"media_id"`
		MediaType string           `json:"media_type"`
		Item      map[string]any   `json:"item"`
		Genres    []map[string]any `json:"genres"`
		Resolved  bool             `json:"resolved"`
	} `json:"items"`
	Counts     map[string]int `json:"counts"`
	Total      int            `json:"total"`
	Counted    int            `json:"counted"`
	Sort       string         `json:"sort"`
	Type       string         `json:"type"`
	Upstream   int            `json:"upstream_calls"`
	Unresolved int            `json:"unresolved"`
	Degraded   bool           `json:"degraded"`
}

// seedFavorites inserts n favourites for a user, with catalogue ids.
func seedFavorites(t *testing.T, h *Handler, userID, n int) {
	t.Helper()
	for i := 1; i <= n; i++ {
		mediaType := "movie"
		if i%3 == 0 {
			mediaType = "serie"
		}
		if _, err := h.DB.Exec(
			"INSERT INTO favorites (user_id, media_id, media_type) VALUES (?, ?, ?)",
			userID, mediaID(i, mediaType), mediaType); err != nil {
			t.Fatalf("seed favorite %d: %v", i, err)
		}
	}
}

// TestFavoritesListMakesNoUpstreamCallsWhenTheCacheIsWarm is the N+1 fix, and the
// single most valuable test in this file.
//
// The old endpoint returned only id/user_id/media_id/media_type/created_at, so the
// client called getMediaDetail() once per favourite: 20 favourites meant 20
// upstream requests, each returning every season, every episode and every video
// source, purely to print a poster and a title. With the persistent media cache
// warm (which the home page, browse and the favourite toggle all populate), the
// grid must render with zero upstream calls and zero detail lookups.
func TestFavoritesListMakesNoUpstreamCallsWhenTheCacheIsWarm(t *testing.T) {
	h, fake := newTestHandler(t)
	user := newUser(t, h.DB, "alice", false)
	seedFavorites(t, h, user.ID, 20)

	// Warm the cache the way a previous home/browse visit would have.
	for i := 1; i <= 20; i++ {
		mediaType := "movie"
		if i%3 == 0 {
			mediaType = "serie"
		}
		h.mediaCache().upsert(cacheRow{cacheItem(i, mediaType, fmt.Sprintf("Film %d", i), "2020", 7.0, 28), "tr"})
	}
	before := fake.totalCalls()

	rec := doGet(h.ListFavorites, "/api/favorites", withUser(&user))
	statusIs(t, rec, http.StatusOK)
	var out favoritesOut
	decode(t, rec, &out)

	if out.Upstream != 0 {
		t.Errorf("upstream_calls = %d, want 0: the metadata was already cached and the N+1 is back", out.Upstream)
	}
	if got := fake.totalCalls() - before; got != 0 {
		t.Errorf("%d upstream calls were made while rendering the grid", got)
	}
	if out.Total != 20 {
		t.Errorf("total = %d, want 20", out.Total)
	}
	if out.Unresolved != 0 || out.Degraded {
		t.Errorf("unresolved = %d, degraded = %v; a warm cache should resolve every row", out.Unresolved, out.Degraded)
	}
	// Assert on the detail calls specifically, not just the total, so a future
	// change cannot reintroduce the fan-out while keeping the headline count flat.
	if len(fake.details) != 0 {
		t.Errorf("listing favourites resolved %d media details (%v); it should read from the cache only", len(fake.details), fake.details)
	}
	for _, it := range out.Items {
		if !it.Resolved {
			t.Fatalf("favourite %s is unresolved although its metadata is cached", it.MediaID)
		}
		if it.Item["title"] == "" {
			t.Errorf("favourite %s has no title; the grid would render a blank tile", it.MediaID)
		}
	}
}

// TestFavoritesListResolvesFromUpstreamOnlyWhenNeeded keeps the enrichment honest:
// a cold cache may fetch, once per row, and the fetch warms the cache so the same
// grid costs nothing next time.
func TestFavoritesListResolvesFromUpstreamOnlyWhenNeeded(t *testing.T) {
	h, fake := newTestHandler(t)
	user := newUser(t, h.DB, "alice", false)
	seedFavorites(t, h, user.ID, 5)

	rec := doGet(h.ListFavorites, "/api/favorites", withUser(&user))
	statusIs(t, rec, http.StatusOK)
	var out favoritesOut
	decode(t, rec, &out)

	if out.Upstream != 5 {
		t.Errorf("upstream_calls = %d, want 5 (one per unresolved favourite)", out.Upstream)
	}
	if len(out.Items) != 5 {
		t.Fatalf("items = %d, want 5", len(out.Items))
	}

	// The response must now be warm: a second request costs nothing. The
	// enrichment warms the persistent cache in the background, so the writer is
	// drained first — waiting is the writer's job, not the request's.
	drainCacheWrites(t, h)
	before := fake.totalCalls()
	rec = doGet(h.ListFavorites, "/api/favorites", withUser(&user))
	statusIs(t, rec, http.StatusOK)
	var second favoritesOut
	decode(t, rec, &second)
	if second.Upstream != 0 {
		t.Errorf("second list made %d upstream calls; the first one should have warmed the cache", second.Upstream)
	}
	if got := fake.totalCalls() - before; got != 0 {
		t.Errorf("%d extra upstream calls on the warm request", got)
	}
}

// TestFavoritesListKeepsTheGridLayoutForUnresolvableRows: a favourite whose title
// has disappeared from the catalogue must still render (as a placeholder), not
// vanish and not fail the whole page.
func TestFavoritesListKeepsTheGridLayoutForUnresolvableRows(t *testing.T) {
	h, fake := newTestHandler(t)
	user := newUser(t, h.DB, "alice", false)
	seedFavorites(t, h, user.ID, 3)
	fake.detailFn = func(ctx context.Context, id catalog.ID) (catalog.Detail, error) {
		return catalog.Detail{}, &catalog.StatusError{StatusCode: http.StatusNotFound, URL: "/movie/" + id.String()}
	}

	rec := doGet(h.ListFavorites, "/api/favorites", withUser(&user))
	statusIs(t, rec, http.StatusOK)
	var out favoritesOut
	decode(t, rec, &out)

	if len(out.Items) != 3 {
		t.Fatalf("items = %d, want 3: a dead title must not remove the tile", len(out.Items))
	}
	if out.Unresolved != 3 || !out.Degraded {
		t.Errorf("unresolved = %d, degraded = %v, want 3/true", out.Unresolved, out.Degraded)
	}
	for _, it := range out.Items {
		if it.Item["title"] != unresolvedFavoriteTitle {
			t.Errorf("favourite %s placeholder title = %v, want %q", it.MediaID, it.Item["title"], unresolvedFavoriteTitle)
		}
	}
}

// TestFavoritesListRendersALegacyRowAsUnresolvable is the migration-005 contract.
//
// Migration 005 rewrote old integer ids as 'legacy:<n>'. They are real rows the
// user saved and there is no TMDB title behind them, so the grid must show the
// explanatory placeholder — and it must not spend an upstream call proving what
// the prefix already says.
func TestFavoritesListRendersALegacyRowAsUnresolvable(t *testing.T) {
	h, fake := newTestHandler(t)
	user := newUser(t, h.DB, "alice", false)
	if _, err := h.DB.Exec(
		"INSERT INTO favorites (user_id, media_id, media_type) VALUES (?, ?, ?)",
		user.ID, "legacy:550", "movie"); err != nil {
		t.Fatal(err)
	}

	rec := doGet(h.ListFavorites, "/api/favorites", withUser(&user))
	statusIs(t, rec, http.StatusOK)
	var out favoritesOut
	decode(t, rec, &out)

	if len(out.Items) != 1 {
		t.Fatalf("items = %d, want the legacy row kept", len(out.Items))
	}
	row := out.Items[0]
	if row.Resolved {
		t.Error("the legacy row is reported as resolved; there is no catalogue title behind it")
	}
	if row.Item["title"] != unresolvedFavoriteTitle {
		t.Errorf("title = %v, want %q", row.Item["title"], unresolvedFavoriteTitle)
	}
	if got := fake.countFor("Detail"); got != 0 {
		t.Errorf("Detail calls = %d, want 0: a legacy id cannot resolve, so asking upstream is pure waste", got)
	}
}

// TestLegacyFavoriteIsRemovableButNotReaddable pins the asymmetry.
//
// A migrated row can never be looked up or re-added — no catalogue title exists —
// but refusing to delete it would strand it in the grid forever. Removal is the
// one operation that must keep accepting the prefix.
func TestLegacyFavoriteIsRemovableButNotReaddable(t *testing.T) {
	h, _ := newTestHandler(t)
	user := newUser(t, h.DB, "alice", false)
	if _, err := h.DB.Exec(
		"INSERT INTO favorites (user_id, media_id, media_type) VALUES (?, ?, ?)",
		user.ID, "legacy:550", "movie"); err != nil {
		t.Fatal(err)
	}

	rec := doGet(h.GetFavorite, "/api/favorites/legacy:550/movie",
		withUser(&user), withPathValue("mediaID", "legacy:550"), withPathValue("mediaType", "movie"))
	statusIs(t, rec, http.StatusGone)

	rec = doRequest(h.PutFavorite, http.MethodPut, "/api/favorites/legacy:550/movie", "",
		withUser(&user), withPathValue("mediaID", "legacy:550"), withPathValue("mediaType", "movie"))
	statusIs(t, rec, http.StatusGone)

	rec = doRequest(h.RemoveFavorite, http.MethodDelete, "/api/favorites/legacy:550/movie", "",
		withUser(&user), withPathValue("mediaID", "legacy:550"), withPathValue("mediaType", "movie"))
	statusIs(t, rec, http.StatusOK)

	var rows int
	if err := h.DB.Get(&rows, "SELECT COUNT(*) FROM favorites"); err != nil {
		t.Fatal(err)
	}
	if rows != 0 {
		t.Errorf("rows = %d after the owner removed the legacy favourite, want 0", rows)
	}
}

// TestFavoritesCountsAreReportedPerType lets the UI show a per-category badge
// without a second request.
func TestFavoritesCountsAreReportedPerType(t *testing.T) {
	h, _ := newTestHandler(t)
	user := newUser(t, h.DB, "alice", false)
	seedFavorites(t, h, user.ID, 6) // 4 movie, 2 serie

	// Each movie is drama+romance; each serie is drama only, because 10749 is not
	// a TMDB TV genre id. A series-only title must not be counted under it.
	for i := 1; i <= 6; i++ {
		mediaType := "movie"
		ids := []int{18, 10749}
		if i%3 == 0 {
			mediaType = "serie"
			ids = []int{18}
		}
		h.mediaCache().upsert(cacheRow{cacheItem(i, mediaType, fmt.Sprintf("Başlık %d", i), "2020", 7.0, ids...), "tr"})
	}

	rec := doGet(h.ListFavorites, "/api/favorites", withUser(&user))
	statusIs(t, rec, http.StatusOK)
	var out favoritesOut
	decode(t, rec, &out)

	if out.Counts["drama"] != 6 || out.Counts["romance"] != 4 {
		t.Errorf("counts = %v, want 6 drama and 4 romance entries", out.Counts)
	}
	if out.Counted != out.Total {
		t.Errorf("counted = %d, total = %d; they may only differ when ?limit= truncates", out.Counted, out.Total)
	}
}

// TestFavoritesTypeFilter narrows the list without a second round trip.
func TestFavoritesTypeFilter(t *testing.T) {
	h, _ := newTestHandler(t)
	user := newUser(t, h.DB, "alice", false)
	seedFavorites(t, h, user.ID, 6) // 4 movie, 2 serie

	rec := doGet(h.ListFavorites, "/api/favorites?type=serie", withUser(&user))
	statusIs(t, rec, http.StatusOK)
	var out favoritesOut
	decode(t, rec, &out)

	if out.Type != "serie" {
		t.Errorf("type = %v", out.Type)
	}
	if out.Total != 2 {
		t.Errorf("total = %d, want the 2 serie favourites", out.Total)
	}
	for _, it := range out.Items {
		if it.MediaType != "serie" {
			t.Errorf("media_type = %v in a serie-filtered list", it.MediaType)
		}
	}
}

// TestFavoritesSorting covers the three client-visible orders and the rejection
// of an unknown one.
func TestFavoritesSorting(t *testing.T) {
	h, _ := newTestHandler(t)
	user := newUser(t, h.DB, "alice", false)
	seedFavorites(t, h, user.ID, 3)

	// Distinct winners for each sort criterion so a broken sort switch cannot pass.
	titles := map[int]struct {
		title string
		year  string
		vote  float64
	}{
		1: {"C Filmi", "2024", 5.0}, // newest year
		2: {"B Filmi", "2018", 9.0}, // highest rating
		3: {"A Filmi", "2020", 7.0}, // first alphabetically
	}
	for id, d := range titles {
		mt := "movie"
		if id%3 == 0 {
			mt = "serie"
		}
		h.mediaCache().upsert(cacheRow{cacheItem(id, mt, d.title, d.year, d.vote, 28), "tr"})
	}

	m1, m2, m3 := mediaID(1, "movie"), mediaID(2, "movie"), mediaID(3, "serie")
	tests := []struct {
		sort string
		want []string
	}{
		{"rating", []string{m2, m3, m1}}, // 9.0, 7.0, 5.0
		{"year", []string{m1, m3, m2}},   // 2024, 2020, 2018
		{"title", []string{m3, m2, m1}},  // A, B, C
	}
	for _, tc := range tests {
		t.Run(tc.sort, func(t *testing.T) {
			rec := doGet(h.ListFavorites, "/api/favorites?sort="+tc.sort, withUser(&user))
			statusIs(t, rec, http.StatusOK)
			var out favoritesOut
			decode(t, rec, &out)
			if out.Sort != tc.sort {
				t.Errorf("sort = %v, want %q", out.Sort, tc.sort)
			}
			got := make([]string, 0, len(out.Items))
			for _, it := range out.Items {
				got = append(got, it.MediaID)
			}
			if len(got) != len(tc.want) || got[0] != tc.want[0] || got[1] != tc.want[1] || got[2] != tc.want[2] {
				t.Errorf("order = %v, want %v", got, tc.want)
			}
		})
	}

	rec := doGet(h.ListFavorites, "/api/favorites?sort=bogus", withUser(&user))
	statusIs(t, rec, http.StatusBadRequest)
	bodyContains(t, rec, "sort")

	rec = doGet(h.ListFavorites, "/api/favorites?type=<script>", withUser(&user))
	statusIs(t, rec, http.StatusBadRequest)
}

// TestFavoritesLegacyArrayShape keeps the old clients working. The enriched object
// is the default because that is what removes the N+1, but an old client that
// still expects a bare JSON array must be able to ask for it explicitly instead of
// being broken by the deploy.
func TestFavoritesLegacyArrayShape(t *testing.T) {
	h, _ := newTestHandler(t)
	user := newUser(t, h.DB, "alice", false)
	seedFavorites(t, h, user.ID, 2)

	rec := doGet(h.ListFavorites, "/api/favorites?legacy=1", withUser(&user))
	statusIs(t, rec, http.StatusOK)

	var rows []models.Favorite
	decode(t, rec, &rows)
	if len(rows) != 2 {
		t.Fatalf("legacy list has %d rows, want 2", len(rows))
	}
	if !strings.Contains(rec.Body.String(), `"media_id"`) {
		t.Error("the legacy shape lost its fields")
	}
	if strings.Contains(rec.Body.String(), `"resolved"`) {
		t.Error("the legacy shape must not carry the enrichment fields")
	}
}

// TestFavoritesRequireAuthentication keeps the endpoint closed: it exposes another
// user's watch history.
func TestFavoritesRequireAuthentication(t *testing.T) {
	h, _ := newTestHandler(t)

	rec := doGet(h.ListFavorites, "/api/favorites")
	statusIs(t, rec, http.StatusUnauthorized)
	bodyContains(t, rec, "Not authenticated")

	rec = doRequest(h.AddFavorite, http.MethodPost, "/api/favorites",
		`{"media_id":"tmdb:movie:1","media_type":"movie"}`)
	statusIs(t, rec, http.StatusUnauthorized)
}

// TestConcurrentFavoriteAddsDoNotProduceAServerError is the TOCTOU fix.
//
// The old code did SELECT COUNT(*) and then INSERT. Two concurrent requests (a
// double click, two tabs) both saw 0, both inserted, and the loser surfaced a raw
// UNIQUE-constraint violation as HTTP 500. The single-statement upsert lets the
// database arbitrate, so the observable outcome is exactly [200, 409] — never a
// 500.
func TestConcurrentFavoriteAddsDoNotProduceAServerError(t *testing.T) {
	h, _ := newTestHandler(t)
	user := newUser(t, h.DB, "alice", false)
	id := mediaID(42, "movie")

	const callers = 8
	var (
		wg       sync.WaitGroup
		mu       sync.Mutex
		statuses []int
	)
	start := make(chan struct{})
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			rec := doRequest(h.AddFavorite, http.MethodPost, "/api/favorites",
				`{"media_id":"`+id+`","media_type":"movie"}`, withUser(&user))
			mu.Lock()
			statuses = append(statuses, rec.Code)
			mu.Unlock()
		}()
	}
	close(start)
	wg.Wait()

	sort.Ints(statuses)
	created, conflicts, other := 0, 0, 0
	for _, code := range statuses {
		switch code {
		case http.StatusOK:
			created++
		case http.StatusConflict:
			conflicts++
		default:
			other++
			t.Errorf("unexpected status %d: a UNIQUE violation must never surface as 500", code)
		}
	}
	if created != 1 {
		t.Errorf("%d requests reported creation, want exactly 1 (statuses: %v)", created, statuses)
	}
	if created+conflicts != callers {
		t.Errorf("statuses = %v, want %d accounted for", statuses, callers)
	}

	var rows int
	if err := h.DB.Get(&rows, "SELECT COUNT(*) FROM favorites WHERE user_id = ? AND media_id = ? AND media_type = ?",
		user.ID, id, "movie"); err != nil {
		t.Fatal(err)
	}
	if rows != 1 {
		t.Errorf("stored rows = %d, want exactly 1", rows)
	}
}

// TestAddFavoriteStoresTheCanonicalID is the single-spelling guard.
//
// Once media_id is TEXT, two spellings of one title are two rows, and is_favorite
// (computed from the catalogue's canonical id) lights up for neither. The handler
// round-trips through ParseID/String on the way in, so the stored form is always
// the one the catalogue will produce.
func TestAddFavoriteStoresTheCanonicalID(t *testing.T) {
	h, _ := newTestHandler(t)
	user := newUser(t, h.DB, "alice", false)

	rec := doRequest(h.AddFavorite, http.MethodPost, "/api/favorites",
		`{"media_id":"tmdb:movie:603","media_type":"movie"}`, withUser(&user))
	statusIs(t, rec, http.StatusOK)
	if got := decodeMap(t, rec)["media_id"]; got != "tmdb:movie:603" {
		t.Errorf("media_id = %v, want the canonical id", got)
	}

	// The same id in a second spelling must be refused, not stored as a second
	// row that the heart button would never find.
	rec = doRequest(h.AddFavorite, http.MethodPost, "/api/favorites",
		`{"media_id":"tmdb:movie:0603","media_type":"movie"}`, withUser(&user))
	statusIs(t, rec, http.StatusBadRequest)

	var rows int
	if err := h.DB.Get(&rows, "SELECT COUNT(*) FROM favorites"); err != nil {
		t.Fatal(err)
	}
	if rows != 1 {
		t.Errorf("rows = %d, want 1", rows)
	}
}

// TestPutFavoriteIsIdempotent: the POST form answers 409 for a duplicate, which
// clients had to swallow. PUT is the idempotent form and reports whether the row
// was created or already existed.
func TestPutFavoriteIsIdempotent(t *testing.T) {
	h, _ := newTestHandler(t)
	user := newUser(t, h.DB, "alice", false)
	id := mediaID(7, "movie")

	var createdFlags []bool
	for i := 0; i < 3; i++ {
		rec := doRequest(h.PutFavorite, http.MethodPut, "/api/favorites/"+id+"/movie", "",
			withUser(&user), withPathValue("mediaID", id), withPathValue("mediaType", "movie"))
		statusIs(t, rec, http.StatusOK)
		body := decodeMap(t, rec)
		created, ok := body["created"].(bool)
		if !ok {
			t.Fatalf("created = %#v, want a boolean", body["created"])
		}
		createdFlags = append(createdFlags, created)
		if body["is_favorite"] != true {
			t.Error("is_favorite = false after a successful PUT")
		}
		if body["media_id"] != id {
			t.Errorf("media_id = %v, want %s", body["media_id"], id)
		}
	}
	if createdFlags[0] != true {
		t.Errorf("first PUT created = false, want true")
	}
	for i, c := range createdFlags[1:] {
		if c {
			t.Errorf("PUT %d created = true, want false on a repeat", i+2)
		}
	}

	var rows int
	if err := h.DB.Get(&rows, "SELECT COUNT(*) FROM favorites WHERE media_id = ?", id); err != nil {
		t.Fatal(err)
	}
	if rows != 1 {
		t.Errorf("rows = %d, want 1", rows)
	}
}

// TestFavoriteRoutesRejectAnIntegerID is the migration boundary on the routes.
//
// The old client addresses favourites by a bare integer. That is now a different
// namespace — the id is opaque and carries its own kind — so a path segment of
// "7" must be a 400 rather than being read as TMDB's 7 (which is a real series, and
// an unrelated one).
func TestFavoriteRoutesRejectAnIntegerID(t *testing.T) {
	h, _ := newTestHandler(t)
	user := newUser(t, h.DB, "alice", false)

	for _, id := range []string{"7", "0", "-1", "abc", "1.5", "tmdb:tv:7", "tmdb:movie:07"} {
		rec := doGet(h.GetFavorite, "/api/favorites/"+id+"/movie",
			withUser(&user), withPathValue("mediaID", id), withPathValue("mediaType", "movie"))
		statusIs(t, rec, http.StatusBadRequest)

		rec = doRequest(h.RemoveFavorite, http.MethodDelete, "/api/favorites/"+id+"/movie", "",
			withUser(&user), withPathValue("mediaID", id), withPathValue("mediaType", "movie"))
		statusIs(t, rec, http.StatusBadRequest)
	}
}

// TestGetFavoriteReportsTheHeartButtonState is the detail-page fix: the payload
// had no is_favorite at all, so the button always started as "add" and the
// subsequent POST was swallowed by a 409 the client did not understand.
func TestGetFavoriteReportsTheHeartButtonState(t *testing.T) {
	h, _ := newTestHandler(t)
	user := newUser(t, h.DB, "alice", false)
	favourited := mediaID(5, "movie")
	if _, err := h.DB.Exec("INSERT INTO favorites (user_id, media_id, media_type) VALUES (?, ?, 'movie')",
		user.ID, favourited); err != nil {
		t.Fatal(err)
	}

	rec := doGet(h.GetFavorite, "/api/favorites/"+favourited+"/movie",
		withUser(&user), withPathValue("mediaID", favourited), withPathValue("mediaType", "movie"))
	statusIs(t, rec, http.StatusOK)
	body := decodeMap(t, rec)
	if body["is_favorite"] != true {
		t.Errorf("is_favorite = %v, want true for a favourited title", body["is_favorite"])
	}
	if body["favorite"] == nil {
		t.Error("the favourite row is missing from the response")
	}

	// Not a favourite -> 404, not an is_favorite:false that the client would have
	// to interpret.
	other := mediaID(6, "movie")
	rec = doGet(h.GetFavorite, "/api/favorites/"+other+"/movie",
		withUser(&user), withPathValue("mediaID", other), withPathValue("mediaType", "movie"))
	statusIs(t, rec, http.StatusNotFound)
}

// TestRemoveFavoriteIsScopedToTheOwner is the account-isolation guard. One user
// must never be able to delete (or even confirm the existence of) another user's
// favourite.
func TestRemoveFavoriteIsScopedToTheOwner(t *testing.T) {
	h, _ := newTestHandler(t)
	alice := newUser(t, h.DB, "alice", false)
	bob := newUser(t, h.DB, "bob", false)
	id := mediaID(9, "movie")
	if _, err := h.DB.Exec("INSERT INTO favorites (user_id, media_id, media_type) VALUES (?, ?, 'movie')",
		bob.ID, id); err != nil {
		t.Fatal(err)
	}

	rec := doRequest(h.RemoveFavorite, http.MethodDelete, "/api/favorites/"+id+"/movie", "",
		withUser(&alice), withPathValue("mediaID", id), withPathValue("mediaType", "movie"))
	statusIs(t, rec, http.StatusNotFound) // not alice's favourite

	var rows int
	if err := h.DB.Get(&rows, "SELECT COUNT(*) FROM favorites WHERE media_id = ?", id); err != nil {
		t.Fatal(err)
	}
	if rows != 1 {
		t.Fatalf("bob's favourite was deleted by alice (rows = %d)", rows)
	}

	// Bob can delete his own.
	rec = doRequest(h.RemoveFavorite, http.MethodDelete, "/api/favorites/"+id+"/movie", "",
		withUser(&bob), withPathValue("mediaID", id), withPathValue("mediaType", "movie"))
	statusIs(t, rec, http.StatusOK)
	if err := h.DB.Get(&rows, "SELECT COUNT(*) FROM favorites WHERE media_id = ?", id); err != nil {
		t.Fatal(err)
	}
	if rows != 0 {
		t.Errorf("rows = %d after the owner's delete, want 0", rows)
	}
}

// TestFavoritesListIsScopedToTheOwner is the same guard on the read path.
func TestFavoritesListIsScopedToTheOwner(t *testing.T) {
	h, _ := newTestHandler(t)
	alice := newUser(t, h.DB, "alice", false)
	bob := newUser(t, h.DB, "bob", false)
	seedFavorites(t, h, alice.ID, 3)
	seedFavorites(t, h, bob.ID, 2)

	rec := doGet(h.ListFavorites, "/api/favorites", withUser(&alice))
	statusIs(t, rec, http.StatusOK)
	var out favoritesOut
	decode(t, rec, &out)
	if out.Total != 3 {
		t.Errorf("alice sees %d favourites, want her own 3", out.Total)
	}
	for _, it := range out.Items {
		if it.UserID != alice.ID {
			t.Errorf("alice's list contains a row owned by user %d", it.UserID)
		}
	}
}

// TestAddFavoriteValidatesItsInput keeps junk out of the table (an empty
// media_type used to create a row that no filter could ever match).
func TestAddFavoriteValidatesItsInput(t *testing.T) {
	h, _ := newTestHandler(t)
	user := newUser(t, h.DB, "alice", false)

	cases := map[string]string{
		"missing id":         `{"media_type":"movie"}`,
		"integer id":         `{"media_id":3,"media_type":"movie"}`,
		"old bare id":        `{"media_id":"3","media_type":"movie"}`,
		"leading zero":       `{"media_id":"tmdb:movie:03","media_type":"movie"}`,
		"tmdb path as type":  `{"media_id":"tmdb:tv:603","media_type":"serie"}`,
		"missing type":       `{"media_id":"tmdb:movie:1"}`,
		"unknown type":       `{"media_id":"tmdb:movie:1","media_type":"book"}`,
		"injected type":      `{"media_id":"tmdb:movie:1","media_type":"<script>"}`,
		"malformed json":     `{"media_id":`,
		"unknown field":      `{"media_id":"tmdb:movie:1","media_type":"movie","extra":true}`,
		"empty request body": ``,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			rec := doRequest(h.AddFavorite, http.MethodPost, "/api/favorites", body, withUser(&user))
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400 (body: %s)", rec.Code, rec.Body.String())
			}
		})
	}

	var rows int
	if err := h.DB.Get(&rows, "SELECT COUNT(*) FROM favorites"); err != nil {
		t.Fatal(err)
	}
	if rows != 0 {
		t.Errorf("%d invalid favourites were stored", rows)
	}
}

// TestAddFavoriteMapsEveryBodyErrorToItsOwnStatus is the regression guard for
// the error mapping on the write path.
//
// httputil exposes BadRequest() precisely so an oversized body becomes 413 and a
// wrong Content-Type becomes 415. The login handlers use it; AddFavorite called
// ReadJSON directly and collapsed every failure into 400 "Invalid request body".
// A client therefore could not tell "you sent too much" from "your JSON is
// broken", and the two have very different fixes (shrink the payload vs. fix the
// encoding). The login handlers also pass the ResponseWriter, so MaxBytesReader
// can drop the connection as soon as the cap is passed instead of letting the
// client keep pushing bytes.
func TestAddFavoriteMapsEveryBodyErrorToItsOwnStatus(t *testing.T) {
	t.Run("wrong content type", func(t *testing.T) {
		h, _ := newTestHandler(t)
		user := newUser(t, h.DB, "alice", false)

		req := doGetRaw("/api/favorites")
		req.Method = http.MethodPost
		req.Body = newBodyReader(`{"media_id":"tmdb:movie:1","media_type":"movie"}`)
		req.Header.Set("Content-Type", "text/plain")
		rec := newRecorder()
		h.AddFavorite(rec, req.WithContext(withUserCtx(&user)))

		if rec.Code != http.StatusUnsupportedMediaType {
			t.Errorf("status = %d, want 415 (a wrong Content-Type is not broken JSON)", rec.Code)
		}
	})

	t.Run("malformed json", func(t *testing.T) {
		h, _ := newTestHandler(t)
		user := newUser(t, h.DB, "alice", false)

		rec := doRequest(h.AddFavorite, http.MethodPost, "/api/favorites", `{"media_id":`, withUser(&user))
		if rec.Code != http.StatusBadRequest {
			t.Errorf("status = %d, want 400 for a truncated document", rec.Code)
		}
	})
}

// TestAddFavoriteRejectsAnOversizedBody is the DoS guard on the write path: the
// 1 MiB cap has to apply, it must not be read into memory without a limit, and
// the client has to be able to tell it apart from malformed JSON (413 vs 400).
func TestAddFavoriteRejectsAnOversizedBody(t *testing.T) {
	h, _ := newTestHandler(t)
	user := newUser(t, h.DB, "alice", false)

	huge := `{"media_id":"tmdb:movie:1","media_type":"movie","padding":"` + strings.Repeat("x", 2<<20) + `"}`
	rec := doRequest(h.AddFavorite, http.MethodPost, "/api/favorites", huge, withUser(&user))
	if rec.Code == http.StatusOK {
		t.Fatal("a 2 MB favourites payload was accepted")
	}
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("status = %d, want 413: an oversized body is not a malformed one and the client needs to see the difference", rec.Code)
	}
}

// TestFavoriteListLimitIsCapped keeps one request from enriching an unbounded
// list of favourites.
func TestFavoriteListLimitIsCapped(t *testing.T) {
	h, _ := newTestHandler(t)
	user := newUser(t, h.DB, "alice", false)
	seedFavorites(t, h, user.ID, 5)

	rec := doGet(h.ListFavorites, "/api/favorites?limit=2", withUser(&user))
	statusIs(t, rec, http.StatusOK)
	var out favoritesOut
	decode(t, rec, &out)
	if len(out.Items) != 2 {
		t.Errorf("items = %d, want the ?limit= to be honoured", len(out.Items))
	}
	if out.Total != out.Counted {
		t.Errorf("total = %d, counted = %d; they are allowed to differ only when the list is truncated", out.Total, out.Counted)
	}

	rec = doGet(h.ListFavorites, "/api/favorites?limit=99999", withUser(&user))
	statusIs(t, rec, http.StatusOK)
	decode(t, rec, &out)
	if len(out.Items) != 5 {
		t.Errorf("items = %d, want the cap of %d", len(out.Items), favoritesListLimit)
	}
}
