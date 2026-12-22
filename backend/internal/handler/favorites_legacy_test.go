package handler

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"geekmovievault/internal/catalog"
)

// seedLegacyFavorite writes what migration 005 leaves behind: the favourite and, when
// title is not empty, the re-keyed media_cache row.
func seedLegacyFavorite(t *testing.T, h *Handler, userID int, mediaID, title, year, poster string) {
	t.Helper()
	if _, err := h.DB.Exec("INSERT INTO favorites (user_id, media_id, media_type, created_at) VALUES (?, ?, 'movie', '2023-02-03 04:05:06')",
		userID, mediaID); err != nil {
		t.Fatal(err)
	}
	if title == "" {
		return
	}
	if _, err := h.DB.Exec("INSERT INTO media_cache (media_id, media_type, title, year, poster) VALUES (?, 'movie', ?, ?, ?)",
		mediaID, title, year, poster); err != nil {
		t.Fatal(err)
	}
}

func favoriteIDs(t *testing.T, h *Handler) []string {
	t.Helper()
	var ids []string
	if err := h.DB.Select(&ids, "SELECT media_id FROM favorites ORDER BY id"); err != nil {
		t.Fatal(err)
	}
	return ids
}

// waitBackground waits for every job submitted so far. Unlike drainCacheWrites it
// leaves the pool running, so a test can make a second request.
func waitBackground(t *testing.T, h *Handler) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		p := h.background()
		if len(p.jobs) == 0 && p.running.Load() == 0 {
			// A job is in neither place for an instant between the two; look again.
			time.Sleep(20 * time.Millisecond)
			if len(p.jobs) == 0 && p.running.Load() == 0 {
				return
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("background jobs did not finish")
}

func searchResult(items ...catalog.MediaItem) func(string, catalog.MediaType, int) (catalog.Page, error) {
	return func(_ string, _ catalog.MediaType, page int) (catalog.Page, error) {
		return catalog.Page{Items: items, Pagination: catalog.PaginationInfo{Page: page, TotalPage: 1}}, nil
	}
}

func film(id int, title, year, poster string) catalog.MediaItem {
	return catalog.MediaItem{ID: mediaID(id, "movie"), Type: catalog.TypeMovie, Title: title, Year: year, Poster: poster}
}

func TestLegacyFavoriteIsAdoptedOnlyOnAnUnambiguousMatch(t *testing.T) {
	const oldPoster = "http://image.tmdb.org/t/p/w500/matrix.jpg"
	samePoster := "https://image.tmdb.org/t/p/w342/matrix.jpg"
	cases := []struct {
		name   string
		search func(string, catalog.MediaType, int) (catalog.Page, error)
		poster string
		want   string
	}{
		{"one exact match", searchResult(film(603, "The MATRIX", "1999", ""), film(604, "The Matrix Reloaded", "2003", "")), "", "tmdb:movie:603"},
		{"original title", searchResult(catalog.MediaItem{ID: "tmdb:movie:603", Title: "Matriks", OriginalTitle: "The Matrix", Year: "1999"}), "", "tmdb:movie:603"},
		{"wrong year", searchResult(film(603, "The Matrix", "2000", "")), "", "legacy:113"},
		{"similar title", searchResult(film(603, "The Matrix Revisited", "1999", "")), "", "legacy:113"},
		{"wrong kind", searchResult(catalog.MediaItem{ID: "tmdb:serie:603", Title: "The Matrix", Year: "1999"}), "", "legacy:113"},
		{"two exact matches", searchResult(film(603, "The Matrix", "1999", ""), film(999, "The Matrix", "1999", "")), "", "legacy:113"},
		{"two matches, poster decides", searchResult(film(999, "The Matrix", "1999", "https://image.tmdb.org/t/p/w500/x.jpg"), film(603, "The Matrix", "1999", samePoster)), oldPoster, "tmdb:movie:603"},
		{"poster of another host decides nothing", searchResult(film(999, "The Matrix", "1999", ""), film(603, "The Matrix", "1999", samePoster)), "http://cdn.example/matrix.jpg", "legacy:113"},
		{"poster alone is not a match", searchResult(film(603, "Other", "1999", samePoster)), oldPoster, "legacy:113"},
		{"results left unread", func(_ string, _ catalog.MediaType, page int) (catalog.Page, error) {
			out := catalog.Page{Pagination: catalog.PaginationInfo{Page: page, TotalPage: 50}}
			if page == 1 {
				out.Items = []catalog.MediaItem{film(603, "The Matrix", "1999", "")}
			}
			return out, nil
		}, "", "legacy:113"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h, fake := newTestHandler(t)
			user := newUser(t, h.DB, "alice", false)
			seedLegacyFavorite(t, h, user.ID, "legacy:113", "The  Matrix", "1999", tc.poster)
			fake.searchFn = tc.search

			statusIs(t, doGet(h.ListFavorites, "/api/favorites", withUser(&user)), http.StatusOK)
			waitBackground(t, h)
			if got := favoriteIDs(t, h); len(got) != 1 || got[0] != tc.want {
				t.Fatalf("favourites = %v, want [%s]", got, tc.want)
			}
			var created string
			if err := h.DB.Get(&created, "SELECT strftime('%Y-%m-%d', created_at) FROM favorites"); err != nil || created != "2023-02-03" {
				t.Errorf("created_at = %q (%v), want the original save date", created, err)
			}
			// A second page view repeats nothing upstream, whichever way it went.
			searches := fake.countFor("Search")
			statusIs(t, doGet(h.ListFavorites, "/api/favorites", withUser(&user)), http.StatusOK)
			waitBackground(t, h)
			if got := fake.countFor("Search"); got != searches {
				t.Errorf("searches went from %d to %d on the second view", searches, got)
			}
		})
	}
}

// Nothing survives for a row without a media_cache entry, so nothing may be asked.
func TestLegacyFavoriteWithoutCachedMetadataIsLeftAlone(t *testing.T) {
	h, fake := newTestHandler(t)
	user := newUser(t, h.DB, "alice", false)
	seedLegacyFavorite(t, h, user.ID, "legacy:113", "", "", "")
	seedLegacyFavorite(t, h, user.ID, "legacy:114", "Yılsız", "", "")
	fake.searchFn = searchResult(film(603, "Yılsız", "1999", ""))

	statusIs(t, doGet(h.ListFavorites, "/api/favorites", withUser(&user)), http.StatusOK)
	waitBackground(t, h)
	if got := fmt.Sprint(favoriteIDs(t, h)); got != "[legacy:113 legacy:114]" {
		t.Errorf("favourites = %v, want both untouched", got)
	}
	if got := fake.countFor("Search"); got != 0 {
		t.Errorf("searches = %d, want 0", got)
	}
}

// The user may have saved the title again since. Merging would delete a row, so both
// stay and the legacy one is theirs to remove.
func TestLegacyFavoriteIsKeptBesideAnExistingOne(t *testing.T) {
	h, fake := newTestHandler(t)
	user := newUser(t, h.DB, "alice", false)
	seedLegacyFavorite(t, h, user.ID, "legacy:113", "The Matrix", "1999", "")
	if _, err := h.DB.Exec("INSERT INTO favorites (user_id, media_id, media_type) VALUES (?, 'tmdb:movie:603', 'movie')", user.ID); err != nil {
		t.Fatal(err)
	}
	fake.searchFn = searchResult(film(603, "The Matrix", "1999", ""))

	statusIs(t, doGet(h.ListFavorites, "/api/favorites", withUser(&user)), http.StatusOK)
	waitBackground(t, h)
	if got := fmt.Sprint(favoriteIDs(t, h)); got != "[legacy:113 tmdb:movie:603]" {
		t.Errorf("favourites = %v, want both rows", got)
	}
}

func TestLegacyFavoriteRetriesAfterAFailedSearch(t *testing.T) {
	h, fake := newTestHandler(t)
	user := newUser(t, h.DB, "alice", false)
	seedLegacyFavorite(t, h, user.ID, "legacy:113", "The Matrix", "1999", "")
	fake.searchFn = func(string, catalog.MediaType, int) (catalog.Page, error) {
		return catalog.Page{}, errors.New("upstream down")
	}
	statusIs(t, doGet(h.ListFavorites, "/api/favorites", withUser(&user)), http.StatusOK)
	waitBackground(t, h)

	fake.searchFn = searchResult(film(603, "The Matrix", "1999", ""))
	statusIs(t, doGet(h.ListFavorites, "/api/favorites", withUser(&user)), http.StatusOK)
	waitBackground(t, h)
	if got := fmt.Sprint(favoriteIDs(t, h)); got != "[tmdb:movie:603]" {
		t.Errorf("favourites = %v: a failed search was remembered as an answer", got)
	}
}

// TestStoredInsecureArtworkIsServedOverHTTPS covers the rows migration 014 has not
// seen, e.g. a database file restored from an older backup table by table.
func TestStoredInsecureArtworkIsServedOverHTTPS(t *testing.T) {
	const (
		insecure = "http://image.tmdb.org/t/p/w500/a.jpg"
		secure   = "https://image.tmdb.org/t/p/w500/a.jpg"
	)
	h, _ := newTestHandler(t)
	user := newUser(t, h.DB, "alice", false)
	for _, stmt := range []string{
		"INSERT INTO favorites (user_id, media_id, media_type) VALUES (1, 'tmdb:movie:1', 'movie')",
		"INSERT INTO media_cache (media_id, media_type, title, poster, backdrop) VALUES ('tmdb:movie:1', 'movie', 'A', '" + insecure + "', '" + insecure + "')",
		"INSERT INTO watch_progress (user_id, media_id, media_type, title, poster, backdrop) VALUES (1, 'tmdb:movie:2', 'movie', 'B', '" + insecure + "', '" + insecure + "')",
		"INSERT INTO watch_progress (user_id, media_id, media_type) VALUES (1, 'tmdb:movie:1', 'movie')",
	} {
		if _, err := h.DB.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	statusIs(t, doRequest(h.PutUserListItem, http.MethodPut, "/api/user/lists/watchlist/items",
		`{"media_id":"tmdb:movie:3","title":"C","year":"2000","vote_average":7,"poster":"`+insecure+`"}`,
		withUser(&user), withPathValue("listID", "watchlist")), http.StatusOK)
	var stored string
	if err := h.DB.Get(&stored, "SELECT poster FROM user_list_items"); err != nil || stored != secure {
		t.Errorf("stored list poster = %q (%v), want %q", stored, err, secure)
	}
	if _, err := h.DB.Exec("UPDATE user_list_items SET poster = ?", insecure); err != nil {
		t.Fatal(err)
	}

	// Exercise stored artwork even when the viewer cache misses.
	h.Catalog = nil
	for name, rec := range map[string]string{
		"favorites": doGet(h.ListFavorites, "/api/favorites", withUser(&user)).Body.String(),
		"continue":  doGet(h.GetContinueWatching, "/api/user/continue-watching", withUser(&user)).Body.String(),
		"progress": doGet(h.GetMediaProgress, "/api/user/progress/tmdb:movie:2", withUser(&user),
			withPathValue("mediaID", "tmdb:movie:2")).Body.String(),
		"list": doGet(h.GetUserListItems, "/api/user/lists/watchlist/items", withUser(&user),
			withPathValue("listID", "watchlist")).Body.String(),
	} {
		if !strings.Contains(rec, secure) || strings.Contains(rec, insecure) {
			t.Errorf("%s still serves insecure artwork: %s", name, rec)
		}
	}

	h.cacheMedia(t.Context(), catalog.MediaItem{ID: "tmdb:movie:9", Type: catalog.TypeMovie, Title: "D", Poster: insecure, Backdrop: "//image.tmdb.org/t/p/w500/a.jpg"})
	drainCacheWrites(t, h)
	var row struct{ Poster, Backdrop string }
	if err := h.DB.Get(&row, "SELECT poster, backdrop FROM media_cache WHERE media_id = 'tmdb:movie:9'"); err != nil {
		t.Fatal(err)
	}
	if row.Poster != secure || row.Backdrop != secure {
		t.Errorf("media_cache row = %+v, want https", row)
	}
}
