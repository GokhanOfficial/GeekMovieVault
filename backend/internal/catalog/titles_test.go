package catalog

import (
	"context"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

func TestFoldTitle(t *testing.T) {
	for in, want := range map[string]string{
		"BAŞLANGIÇ":      "baslangic",
		"İstanbul":       "istanbul",
		"IŞIK":           "isik",
		"ışık":           "isik",
		"Spider-Man":     "spider man",
		"Ocean’s  8":     "oceans 8",
		"Amélie":         "amelie",
		"Amélie":        "amelie",
		"The Matrix":     "matrix",
		"ドラゴンボール":        "ドラゴンボール",
		"!?":             "",
		"  The  Office!": "office",
	} {
		if got := foldTitle(in); got != want {
			t.Errorf("foldTitle(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestLacksLatin(t *testing.T) {
	for in, want := range map[string]bool{
		"今天是太阳雨":     true,
		"Эхлэл":      true,
		"Başlangıç":  false,
		"1917":       false,
		"":           false,
		"ドラゴンボールZ":   false,
		"Nātyārambh": false,
	} {
		if got := LacksLatin(in); got != want {
			t.Errorf("LacksLatin(%q) = %v, want %v", in, got, want)
		}
	}
}

// inceptionBody is the report's page: TMDB's own order, with the film itself
// second and under its Turkish title.
const inceptionBody = `{"page": 1, "total_pages": 3, "total_results": 47, "results": [
  {"id": 1, "title": "The Cruise", "original_title": "The Cruise", "poster_path": "/a.jpg", "vote_count": 2, "popularity": 1.1},
  {"id": 27205, "title": "Başlangıç", "original_title": "Inception", "poster_path": "/i.jpg", "vote_count": 36000, "popularity": 83.9},
  {"id": 2, "title": "Bikini Inception", "original_title": "Bikini Inception", "poster_path": "/b.jpg", "vote_count": 14, "popularity": 3.2},
  {"id": 3, "title": "Inception", "original_title": "Inception", "poster_path": null, "vote_count": 0, "popularity": 0.4},
  {"id": 4, "title": "Inception: The Cobol Job", "original_title": "Inception: The Cobol Job", "poster_path": "/c.jpg", "vote_count": 800, "popularity": 4.9},
  {"id": 5, "title": "Nātyārambham", "original_title": "Nātyārambham", "poster_path": null, "vote_count": 0, "popularity": 0.1},
  {"id": 6, "title": "Insha Allah", "original_title": "Insha Allah", "poster_path": null, "vote_count": 0, "popularity": 0.1}
]}`

func itemIDs(items []MediaItem) []int {
	out := make([]int, len(items))
	for i, it := range items {
		id, _ := ParseID(it.ID)
		out[i] = id.TMDBID
	}
	return out
}

// TestSearchRanksTheLocalisedExactMatchFirst is the report's case: "inception" has
// to find "Başlangıç". The rows are re-ordered and nothing else: none is dropped
// and the pagination stays TMDB's.
func TestSearchRanksTheLocalisedExactMatchFirst(t *testing.T) {
	fake := newFakeTMDB(t, func(w http.ResponseWriter, r *http.Request, req recordedRequest) bool {
		writeJSON(w, inceptionBody)
		return true
	})
	c := newTestClient(t, fake, nil)

	for _, query := range []string{"inception", "INCEPTION", "İnception", "baslangic", "başlangıç"} {
		page, err := c.Search(context.Background(), query, TypeMovie, 1)
		if err != nil {
			t.Fatalf("Search(%q): %v", query, err)
		}
		if got := itemIDs(page.Items); len(got) != 7 || got[0] != 27205 {
			t.Errorf("Search(%q) = %v, want all 7 rows with 27205 first", query, got)
		}
		if p := page.Pagination; p.Total != 47 || p.TotalPage != 3 || !p.Exact {
			t.Errorf("pagination = %+v, want TMDB's own", p)
		}
	}

	page, _ := c.Search(context.Background(), "inception", TypeMovie, 1)
	// Prefix before contained word before the rest; an unvoted, posterless namesake
	// is worth no more than a contained word. 5 and 6 are equal and keep TMDB's order.
	if got, want := itemIDs(page.Items), []int{27205, 4, 2, 3, 1, 5, 6}; !reflect.DeepEqual(got, want) {
		t.Errorf("order = %v, want %v", got, want)
	}
}

// TestSearchMultiRanksAcrossKinds: the film must not lead the "all" tab only
// because films are interleaved first, and no row may go missing.
func TestSearchMultiRanksAcrossKinds(t *testing.T) {
	fake := newFakeTMDB(t, func(w http.ResponseWriter, r *http.Request, req recordedRequest) bool {
		if req.Path == "/search/tv" {
			writeJSON(w, `{"page":1,"total_pages":1,"total_results":1,"results":[
			  {"id": 70523, "name": "Dark", "original_name": "Dark", "poster_path": "/d.jpg", "vote_count": 7000, "popularity": 90}]}`)
			return true
		}
		writeJSON(w, `{"page":1,"total_pages":1,"total_results":2,"results":[
		  {"id": 155, "title": "Kara Şövalye", "original_title": "The Dark Knight", "poster_path": "/k.jpg", "vote_count": 33000, "popularity": 120},
		  {"id": 7, "title": "Alone in the Dark", "original_title": "Alone in the Dark", "poster_path": "/l.jpg", "vote_count": 600, "popularity": 9}]}`)
		return true
	})
	c := newTestClient(t, fake, nil)
	page, err := c.SearchMulti(context.Background(), "dark", 1)
	if err != nil {
		t.Fatalf("SearchMulti: %v", err)
	}
	if got, want := itemIDs(page.Items), []int{70523, 155, 7}; !reflect.DeepEqual(got, want) {
		t.Errorf("order = %v, want %v", got, want)
	}
}

// --- English fallback ---

// untranslatedTMDB answers every list and detail route in both languages: two
// untranslated rows, one translated row. enStatus other than 200 breaks English.
func untranslatedTMDB(t *testing.T, enStatus int) *fakeTMDB {
	t.Helper()
	const tr = `{"id": %[1]d, "title": %[2]q, "name": %[2]q, "original_title": %[3]q, "original_name": %[3]q, "overview": %[4]q, "original_language": "ja", "genre_ids": [16]}`
	row := func(id int, title, original, overview string) string {
		return fmt.Sprintf(tr, id, title, original, overview)
	}
	return newFakeTMDB(t, func(w http.ResponseWriter, r *http.Request, req recordedRequest) bool {
		en := req.q("language") == "en-US"
		if en && enStatus != http.StatusOK {
			http.Error(w, `{}`, enStatus)
			return true
		}
		dragon := row(12971, "ドラゴンボール", "ドラゴンボール", "")
		sun := row(99, "今天是太阳雨", "今天是太阳雨", "Türkçe özet.")
		matrix := row(603, "Matrix", "The Matrix", "Neo.")
		if en {
			dragon = row(12971, "Dragon Ball", "ドラゴンボール", "Goku.")
			sun = row(99, "今天是太阳雨", "今天是太阳雨", "")
			matrix = row(603, "The Matrix", "The Matrix", "English.")
		}
		switch {
		case strings.HasSuffix(req.Path, "/credits"):
			writeJSON(w, `{}`)
		case req.Path == "/tv/12971" || req.Path == "/movie/12971":
			writeJSON(w, dragon)
		default:
			writeJSON(w, `{"page":1,"total_pages":1,"total_results":3,"results":[`+dragon+","+sun+","+matrix+`]}`)
		}
		return true
	})
}

// TestUntranslatedTitlesFallBackToEnglish covers every list endpoint: an
// untranslated row takes the English name (and overview, when it has none), and
// nothing else on the page changes.
func TestUntranslatedTitlesFallBackToEnglish(t *testing.T) {
	ctx := context.Background()
	for name, call := range map[string]func(c *Client) (Page, error){
		"latest":   func(c *Client) (Page, error) { return c.Latest(ctx, TypeSerie, 1) },
		"movies":   func(c *Client) (Page, error) { return c.Latest(ctx, TypeMovie, 1) },
		"discover": func(c *Client) (Page, error) { return c.Discover(ctx, DiscoverQuery{MediaType: TypeSerie}) },
		"anime":    func(c *Client) (Page, error) { return c.Search(ctx, "x", TypeAnime, 1) },
		"similar":  func(c *Client) (Page, error) { return c.Similar(ctx, ID{TypeSerie, 1}, 1) },
	} {
		t.Run(name, func(t *testing.T) {
			fake := untranslatedTMDB(t, http.StatusOK)
			page, err := call(newTestClient(t, fake, nil))
			if err != nil {
				t.Fatal(err)
			}
			byID := map[int]MediaItem{}
			for i, id := range itemIDs(page.Items) {
				byID[id] = page.Items[i]
			}
			if it := byID[12971]; it.Title != "Dragon Ball" || it.OriginalTitle != "ドラゴンボール" || it.Overview != "Goku." {
				t.Errorf("untranslated row = %q / %q / %q, want the English name and overview, original_title untouched", it.Title, it.OriginalTitle, it.Overview)
			}
			if it := byID[99]; it.Title != "今天是太阳雨" || it.Overview != "Türkçe özet." {
				t.Errorf("row without an English name = %q / %q, want it unchanged", it.Title, it.Overview)
			}
			if it := byID[603]; it.Title != "Matrix" || it.Overview != "Neo." {
				t.Errorf("translated row = %q / %q, want it unchanged", it.Title, it.Overview)
			}
			if n := fake.countRequests(); n != 2 {
				t.Errorf("%d requests, want 2 (the page and its English twin)", n)
			}
		})
	}
}

// TestEnglishFallbackCostsNothingWhenNotNeeded: no untranslated title, no request;
// and a name learned once is not asked for again by another page.
func TestEnglishFallbackCostsNothingWhenNotNeeded(t *testing.T) {
	plain := newFakeTMDB(t, func(w http.ResponseWriter, r *http.Request, req recordedRequest) bool {
		writeJSON(w, movieListBody)
		return true
	})
	if _, err := newTestClient(t, plain, nil).Latest(context.Background(), TypeMovie, 1); err != nil {
		t.Fatal(err)
	}
	if n := plain.countRequests(); n != 1 {
		t.Errorf("a fully Latin page cost %d requests, want 1", n)
	}

	fake := untranslatedTMDB(t, http.StatusOK)
	c := newTestClient(t, fake, nil)
	ctx, requests := CountUpstream(context.Background())
	for page := 1; page <= 3; page++ {
		p, err := c.Latest(ctx, TypeSerie, page)
		if err != nil {
			t.Fatal(err)
		}
		if p.Items[0].Title != "Dragon Ball" {
			t.Errorf("page %d: title = %q", page, p.Items[0].Title)
		}
	}
	if n := fake.countRequests(); n != 4 {
		t.Errorf("three pages of the same titles cost %d requests, want 4 (one English)", n)
	}
	if requests() != fake.countRequests() {
		t.Errorf("CountUpstream = %d, TMDB saw %d", requests(), fake.countRequests())
	}
}

// TestEnglishFallbackFailureKeepsTheOriginal: the fallback decorates a page that is
// already complete, so it may neither fail it nor retry.
func TestEnglishFallbackFailureKeepsTheOriginal(t *testing.T) {
	for _, status := range []int{http.StatusInternalServerError, http.StatusTooManyRequests, http.StatusNotFound} {
		fake := untranslatedTMDB(t, status)
		c := newTestClient(t, fake, nil)
		page, err := c.Latest(context.Background(), TypeSerie, 1)
		if err != nil {
			t.Fatalf("%d: %v", status, err)
		}
		if len(page.Items) != 3 || page.Items[0].Title != "ドラゴンボール" {
			t.Errorf("%d: items = %+v, want the originals", status, page.Items)
		}
		if n := fake.countRequests(); n != 2 {
			t.Errorf("%d: %d requests, want 2 (no retry)", status, n)
		}
		if _, err := c.Detail(context.Background(), ID{TypeMovie, 12971}); err != nil {
			t.Errorf("%d: Detail failed with its fallback: %v", status, err)
		}
	}
}

// TestDetailFallsBackToEnglish: same rule for the title page, and a name a list
// already learned is reused.
func TestDetailFallsBackToEnglish(t *testing.T) {
	fake := untranslatedTMDB(t, http.StatusOK)
	c := newTestClient(t, fake, nil)
	d, err := c.Detail(context.Background(), ID{TypeMovie, 12971})
	if err != nil {
		t.Fatal(err)
	}
	if d.Title != "Dragon Ball" || d.OriginalTitle != "ドラゴンボール" || d.Overview != "Goku." {
		t.Errorf("detail = %q / %q / %q", d.Title, d.OriginalTitle, d.Overview)
	}
	if n := fake.countRequests(); n != 3 {
		t.Errorf("%d requests, want 3 (detail, credits, English detail)", n)
	}

	if _, err := c.Latest(context.Background(), TypeSerie, 1); err != nil {
		t.Fatal(err)
	}
	before := fake.countRequests()
	d, err = c.Detail(context.Background(), ID{TypeSerie, 12971})
	if err != nil || d.Title != "Dragon Ball" {
		t.Fatalf("series detail = %q, %v", d.Title, err)
	}
	if n := fake.countRequests() - before; n != 2 {
		t.Errorf("%d requests, want 2: the list already learned the name", n)
	}
}

// TestLatestEpisodesFallsBackToEnglish: the episode shelf is built from the list
// rows, so they are translated before the fan-out.
func TestLatestEpisodesFallsBackToEnglish(t *testing.T) {
	fake := newFakeTMDB(t, func(w http.ResponseWriter, r *http.Request, req recordedRequest) bool {
		switch {
		case req.Path != "/tv/on_the_air":
			writeJSON(w, `{"id": 1, "name": "진격", "last_episode_to_air": {"episode_number": 2, "season_number": 1, "name": "B"}}`)
		case req.q("language") == "en-US":
			writeJSON(w, `{"results":[{"id": 1, "name": "The Show", "original_name": "진격"}]}`)
		default:
			writeJSON(w, `{"results":[{"id": 1, "name": "진격", "original_name": "진격"}]}`)
		}
		return true
	})
	items, err := newTestClient(t, fake, nil).LatestEpisodes(context.Background(), 12)
	if err != nil || len(items) != 1 {
		t.Fatalf("items = %+v, %v", items, err)
	}
	if items[0].Title != "The Show" || items[0].OriginalTitle != "진격" {
		t.Errorf("title = %q / %q", items[0].Title, items[0].OriginalTitle)
	}
}
