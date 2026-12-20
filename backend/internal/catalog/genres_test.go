package catalog

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
)

// tmdbMovieGenresBody is TMDB's Turkish movie genre list. The values are the ones
// recorded live from genre/movie/list?language=tr-TR on 2026-10-26; a fixture made
// up from memory would let a wrong id mapping pass its own test.
const tmdbMovieGenresBody = `{"genres": [
  {"id": 28, "name": "Aksiyon"}, {"id": 12, "name": "Macera"},
  {"id": 16, "name": "Animasyon"}, {"id": 35, "name": "Komedi"},
  {"id": 80, "name": "Suç"}, {"id": 99, "name": "Belgesel"},
  {"id": 18, "name": "Dram"}, {"id": 10751, "name": "Aile"},
  {"id": 14, "name": "Fantastik"}, {"id": 36, "name": "Tarih"},
  {"id": 27, "name": "Korku"}, {"id": 10402, "name": "Müzik"},
  {"id": 9648, "name": "Gizem"}, {"id": 10749, "name": "Romantik"},
  {"id": 878, "name": "Bilim-Kurgu"}, {"id": 10770, "name": "TV film"},
  {"id": 53, "name": "Gerilim"}, {"id": 10752, "name": "Savaş"},
  {"id": 37, "name": "Vahşi Batı"}
]}`

// tmdbTVGenresBody is TV's separate id space: action is 10759 here, not 28, and
// several TV genres (Çocuklar, Haber, ...) have no project key at all.
const tmdbTVGenresBody = `{"genres": [
  {"id": 10759, "name": "Aksiyon & Macera"}, {"id": 16, "name": "Animasyon"},
  {"id": 35, "name": "Komedi"}, {"id": 80, "name": "Suç"},
  {"id": 99, "name": "Belgesel"}, {"id": 18, "name": "Dram"},
  {"id": 10751, "name": "Aile"}, {"id": 10762, "name": "Çocuklar"},
  {"id": 9648, "name": "Gizem"}, {"id": 10763, "name": "Haber"},
  {"id": 10764, "name": "Gerçeklik"}, {"id": 10765, "name": "Bilim Kurgu & Fantazi"},
  {"id": 10766, "name": "Pembe Dizi"}, {"id": 10767, "name": "Talk"},
  {"id": 10768, "name": "Savaş & Politik"}, {"id": 37, "name": "Vahşi Batı"}
]}`

// genreHarness answers the two genre lists.
func genreHarness(t *testing.T, movieBody, tvBody string) *fakeTMDB {
	t.Helper()
	return newFakeTMDB(t, func(w http.ResponseWriter, r *http.Request, req recordedRequest) bool {
		switch req.Path {
		case "/genre/movie/list":
			writeJSON(w, movieBody)
			return true
		case "/genre/tv/list":
			writeJSON(w, tvBody)
			return true
		}
		return false
	})
}

// TestGenresMapsBothIDSpaceOntoProjectKeys is the core of the genre dictionary.
//
// TMDB numbers movie and TV genres separately: action is 28 for films and 10759 for
// series, scifi is 878 and 10765. A single id field would be wrong on one side of
// every filtered browse, so both ids are carried and the zero value means "not
// present in that space".
func TestGenresMapsBothIDSpaceOntoProjectKeys(t *testing.T) {
	fake := genreHarness(t, tmdbMovieGenresBody, tmdbTVGenresBody)
	c := newTestClient(t, fake, nil)

	genres, err := c.Genres(context.Background())
	if err != nil {
		t.Fatalf("Genres: %v", err)
	}
	byKey := make(map[string]Genre, len(genres))
	for _, g := range genres {
		byKey[g.Key] = g
	}

	both := []struct {
		key string
		mov int
		tv  int
	}{
		{"action", 28, 10759},
		{"comedy", 35, 35},
		{"drama", 18, 18},
		{"scifi", 878, 10765},
		{"crime", 80, 80},
		{"mystery", 9648, 9648},
		{"animation", 16, 16},
		{"family", 10751, 10751},
		{"documentary", 99, 99},
		{"western", 37, 37},
	}
	for _, tc := range both {
		g, ok := byKey[tc.key]
		if !ok {
			t.Errorf("%s is missing from the dictionary", tc.key)
			continue
		}
		if g.MovieID != tc.mov || g.TVID != tc.tv {
			t.Errorf("%s = movie %d / tv %d, want %d / %d", tc.key, g.MovieID, g.TVID, tc.mov, tc.tv)
		}
	}

	// Movie-only keys: the TV space has no counterpart, and the zero value is what
	// says so rather than a made-up id.
	movieOnly := map[string]int{
		"thriller": 53, "horror": 27, "romance": 10749, "adventure": 12,
		"fantasy": 14, "history": 36, "war": 10752, "music": 10402, "tv_movie": 10770,
	}
	for key, mov := range movieOnly {
		g, ok := byKey[key]
		if !ok {
			t.Errorf("%s is missing from the dictionary", key)
			continue
		}
		if g.MovieID != mov {
			t.Errorf("%s MovieID = %d, want %d", key, g.MovieID, mov)
		}
		if g.TVID != 0 {
			t.Errorf("%s TVID = %d, want 0: it has no TV counterpart", key, g.TVID)
		}
	}

	// A TV genre with no project key must not appear: the UI would offer a filter
	// that no browse request honours.
	for _, key := range []string{"children", "news", "reality", "talk", "soap", "korean"} {
		if _, ok := byKey[key]; ok {
			t.Errorf("%q appeared in the dictionary", key)
		}
	}
	// And nothing may claim the old pseudo-genre id.
	for _, g := range genres {
		if g.MovieID == 10769 || g.TVID == 10769 {
			t.Errorf("%s maps 10769, which is not a TMDB genre id", g.Key)
		}
	}
}

// TestGenresOrdersByTheSeedSequence pins the display order to migration 003's
// sort_order (10, 20, 30, ...). The catalogue is the source of the menu, and an
// unordered list would reorder the genre rail on every deploy.
func TestGenresOrdersByTheSeedSequence(t *testing.T) {
	fake := genreHarness(t, tmdbMovieGenresBody, tmdbTVGenresBody)
	c := newTestClient(t, fake, nil)

	genres, err := c.Genres(context.Background())
	if err != nil {
		t.Fatalf("Genres: %v", err)
	}
	want := []string{
		"action", "comedy", "drama", "scifi", "crime", "mystery", "thriller",
		"horror", "romance", "animation", "adventure", "fantasy", "family",
		"documentary", "history", "war", "music", "western", "tv_movie",
	}
	if len(genres) != len(want) {
		t.Fatalf("got %d genres, want %d: %v", len(genres), len(want), keysOf(genres))
	}
	for i, key := range want {
		if genres[i].Key != key {
			t.Errorf("position %d = %q, want %q (full order: %v)", i, genres[i].Key, key, keysOf(genres))
		}
	}
}

// TestGenresUsesTheMovieLabelWhenAKeyExistsInBothSpaces: the movie label is the
// shorter, familiar form ("Aksiyon" rather than "Aksiyon & Macera") and matches the
// seeded table, so it is what the menu shows. scifi is the case where the two
// labels differ substantively.
func TestGenresUsesTheMovieLabelWhenAKeyExistsInBothSpaces(t *testing.T) {
	fake := genreHarness(t, tmdbMovieGenresBody, tmdbTVGenresBody)
	c := newTestClient(t, fake, nil)

	genres, err := c.Genres(context.Background())
	if err != nil {
		t.Fatalf("Genres: %v", err)
	}
	byKey := make(map[string]string, len(genres))
	for _, g := range genres {
		byKey[g.Key] = g.LabelTR
	}
	for key, want := range map[string]string{
		"action": "Aksiyon",     // not "Aksiyon & Macera"
		"scifi":  "Bilim-Kurgu", // not "Bilim Kurgu & Fantazi"
		"horror": "Korku",
	} {
		if got := byKey[key]; got != want {
			t.Errorf("%s label = %q, want %q", key, got, want)
		}
	}
}

// TestGenresDropsAKeyTMDBNoLongerServes is the "no counterpart must not appear"
// rule in its live form: if TMDB retires an id, that key leaves the menu instead of
// staying as a filter that returns an empty page forever.
func TestGenresDropsAKeyTMDBNoLongerServes(t *testing.T) {
	// Remove 10765 from the TV list and both 878 and 10770 from the movie list, so
	// scifi has no space left and tv_movie loses its only id.
	drop := func(body string, ids ...string) string {
		for _, entry := range ids {
			body = strings.Replace(body, entry, "", 1)
		}
		return body
	}
	tvBody := drop(tmdbTVGenresBody, `{"id": 10765, "name": "Bilim Kurgu & Fantazi"},`)
	movieBody := drop(tmdbMovieGenresBody,
		`{"id": 10770, "name": "TV film"},`,
		`{"id": 878, "name": "Bilim-Kurgu"},`)

	if strings.Contains(tvBody, "10765") || strings.Contains(movieBody, "878") {
		t.Fatal("the fixture edit did not remove the ids; the test would pass for the wrong reason")
	}

	fake := genreHarness(t, movieBody, tvBody)
	c := newTestClient(t, fake, nil)

	genres, err := c.Genres(context.Background())
	if err != nil {
		t.Fatalf("Genres: %v", err)
	}
	byKey := make(map[string]Genre, len(genres))
	for _, g := range genres {
		byKey[g.Key] = g
	}
	if g, ok := byKey["scifi"]; ok {
		t.Errorf("scifi survived as %+v; it must be dropped when neither space serves it", g)
	}
	if g, ok := byKey["tv_movie"]; ok {
		t.Errorf("tv_movie survived as %+v although TMDB no longer serves 10770", g)
	}
}

// TestGenresIsCachedForItsTTL: the genre list changes about once a year, so two
// calls must not be two pairs of requests. A cold detail page otherwise pays for
// them every time.
func TestGenresIsCachedForItsTTL(t *testing.T) {
	fake := genreHarness(t, tmdbMovieGenresBody, tmdbTVGenresBody)
	c := newTestClient(t, fake, nil)

	if _, err := c.Genres(context.Background()); err != nil {
		t.Fatalf("first Genres: %v", err)
	}
	afterFirst := fake.countRequests()
	if _, err := c.Genres(context.Background()); err != nil {
		t.Fatalf("second Genres: %v", err)
	}
	if got := fake.countRequests(); got != afterFirst {
		t.Errorf("the second call made %d more requests; the genre list must be cached", got-afterFirst)
	}
	if afterFirst != 2 {
		t.Errorf("the first call made %d requests, want 2 (one per list)", afterFirst)
	}
}

// TestGenresFailureInEitherListFailsTheCall: a half-merged dictionary would show
// movie ids for keys whose TV half never arrived, and every series browse on those
// keys would then filter with a movie id — silently, because TMDB accepts any
// integer in with_genres and simply returns nothing.
func TestGenresFailureInEitherListFailsTheCall(t *testing.T) {
	for _, failing := range []string{"/genre/movie/list", "/genre/tv/list"} {
		var calls atomic.Int32
		fake := newFakeTMDB(t, func(w http.ResponseWriter, r *http.Request, req recordedRequest) bool {
			if req.Path == failing {
				calls.Add(1)
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = io.WriteString(w, `{"status_message":"boom"}`)
				return true
			}
			writeJSON(w, tmdbMovieGenresBody)
			return true
		})
		c := newTestClient(t, fake, nil)

		if _, err := c.Genres(context.Background()); err == nil {
			t.Errorf("%s failed but Genres returned a dictionary", failing)
		}
	}
}

// TestGenreRefForAListRowUsesTheStaticTable: list documents carry bare genre ids
// and no labels, so the label has to come from the declaration. A list row whose
// genres render as blank chips is what happens without this.
func TestGenreRefForAListRowUsesTheStaticTable(t *testing.T) {
	cases := []struct {
		id   int
		kind MediaType
		key  string
		// The label for a TV row comes from the TV column when the two id spaces have
		// different names for the same key.
		label string
	}{
		{28, TypeMovie, "action", "Aksiyon"},
		{10759, TypeSerie, "action", "Aksiyon & Macera"},
		{16, TypeAnime, "animation", "Animasyon"},
		{10765, TypeSerie, "scifi", "Bilim Kurgu & Fantazi"},
		{878, TypeMovie, "scifi", "Bilim-Kurgu"},
	}
	for _, tc := range cases {
		ref := genreRef(tc.id, "", tc.kind)
		if ref.Key != tc.key || ref.LabelTR != tc.label {
			t.Errorf("genreRef(%d, %s) = %+v, want %s / %q", tc.id, tc.kind, ref, tc.key, tc.label)
		}
	}
}

// TestGenreRefDropsIdsWithNoProjectKeyAndRespectsTheSpace is the two-part guard on
// genreRefForIDs: an id with no key must be dropped (it would be a chip that no
// browse honours), and an id must be looked up in its own space. 28 is a movie
// genre; passing it as TV must not resolve to action, or a series browse filtered
// by 28 would return nothing while the UI shows "Aksiyon" as applied.
func TestGenreRefDropsIdsWithNoProjectKeyAndRespectsTheSpace(t *testing.T) {
	if ref := genreRef(10762, "", TypeSerie); ref.Key != "" {
		t.Errorf("Çocuklar (10762) resolved to %+v; it has no project key", ref)
	}
	if ref := genreRef(28, "", TypeSerie); ref.Key != "" {
		t.Errorf("movie id 28 resolved to %q in the TV space", ref.Key)
	}
	if ref := genreRef(28, "", TypeMovie); ref.Key != "action" {
		t.Errorf("movie id 28 resolved to %q in the movie space, want action", ref.Key)
	}

	refs := genreRefsForIDs([]int{28, 10762, 878}, TypeMovie)
	if len(refs) != 2 || refs[0].Key != "action" || refs[1].Key != "scifi" {
		t.Errorf("genreRefsForIDs = %+v, want action then scifi with 10762 dropped", refs)
	}
	if got := genreRefsForIDs(nil, TypeMovie); got == nil {
		t.Error("genreRefsForIDs(nil) returned nil; the JSON must be [] and not null")
	}
}

// TestGenreRefPrefersTheLiveLabel: a detail document carries genre names, and a
// label TMDB changed should reach the UI without a code change. The static table is
// only the fallback.
func TestGenreRefPrefersTheLiveLabel(t *testing.T) {
	if ref := genreRef(18, "Drama (yeni)", TypeSerie); ref.LabelTR != "Drama (yeni)" {
		t.Errorf("label = %q, want the live label from the response", ref.LabelTR)
	}
	if ref := genreRef(18, "", TypeSerie); ref.LabelTR != "Dram" {
		t.Errorf("fallback label = %q, want the static Dram", ref.LabelTR)
	}
}

func keysOf(genres []Genre) []string {
	out := make([]string, len(genres))
	for i, g := range genres {
		out[i] = g.Key
	}
	return out
}
