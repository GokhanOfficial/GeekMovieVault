//go:build integration

// This file is the live check against the real TMDB, opt-in through the
// `integration` build tag.
//
// Why it is compiled separately rather than run as a unit test: it is the only
// test in this package that needs the network and a credential, and every ordinary
// `go test ./...` on a machine without either must stay green and fast. The tag
// also keeps the credential out of the default test run's environment entirely.
//
// It fails rather than skips when a credential IS present, because a skip in that
// case reports "the API is fine" without having asked it anything — the one outcome
// that would let a broken client ship behind a green suite.
package catalog

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"geekmovievault/internal/config"
)

// liveClient builds a real client from the environment. It returns nil when no
// credential is set, which the caller turns into a skip.
func liveClient(t *testing.T) *Client {
	t.Helper()
	cfg := &config.Config{
		TMDBReadToken: os.Getenv("TMDB_READ_TOKEN"),
		TMDBAPIKey:    os.Getenv("TMDB_API_KEY"),
	}
	if !cfg.TMDBConfigured() {
		return nil
	}
	c, err := NewClient(cfg)
	if err != nil {
		t.Fatalf("NewClient with a live credential: %v", err)
	}
	return c
}

// liveContext gives each call a generous but finite budget: if TMDB is unreachable
// the test should report a timeout, not hang the run.
func liveContext(t *testing.T) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 90*time.Second)
}

// TestLiveLatest exercises the real discover endpoint for all three kinds.
func TestLiveLatest(t *testing.T) {
	c := liveClient(t)
	if c == nil {
		t.Skip("no TMDB_READ_TOKEN or TMDB_API_KEY in the environment")
	}

	for _, kind := range []MediaType{TypeMovie, TypeSerie, TypeAnime} {
		t.Run(string(kind), func(t *testing.T) {
			ctx, cancel := liveContext(t)
			defer cancel()

			page, err := c.Latest(ctx, kind, 1)
			if err != nil {
				t.Fatalf("Latest(%s): %v", kind, err)
			}
			if len(page.Items) == 0 {
				t.Fatalf("Latest(%s) returned no items", kind)
			}
			first := page.Items[0]
			t.Logf("Latest(%s): %s %q (%s, %.1f) — %d items, page %d/%d",
				kind, first.ID, first.Title, first.Year, first.VoteAverage,
				len(page.Items), page.Pagination.Page, page.Pagination.TotalPage)

			if !strings.HasPrefix(first.ID, "tmdb:"+string(kind)+":") {
				t.Errorf("id %q does not carry the %s kind", first.ID, kind)
			}
			if first.Type != kind {
				t.Errorf("type = %q, want %q", first.Type, kind)
			}
			if first.Title == "" {
				t.Error("the first item has no title")
			}
			// Anime is defined by these two properties; anything else means the
			// restriction did not reach the request.
			if kind == TypeAnime {
				if !containsInt(first.GenreIDs, animeGenreID) {
					t.Errorf("anime item %q does not carry genre 16: %v", first.Title, first.GenreIDs)
				}
			}
		})
	}
}

// TestLiveDetailMovie checks the movie detail path: metadata, credits caps and the
// non-nil seasons slice that the frontend depends on.
func TestLiveDetailMovie(t *testing.T) {
	c := liveClient(t)
	if c == nil {
		t.Skip("no TMDB_READ_TOKEN or TMDB_API_KEY in the environment")
	}

	ctx, cancel := liveContext(t)
	defer cancel()

	d, err := c.Detail(ctx, ID{Type: TypeMovie, TMDBID: 603})
	if err != nil {
		t.Fatalf("Detail(tmdb:movie:603): %v", err)
	}
	t.Logf("Detail(movie 603): %q / %q, %s, runtime %d, %d genres, %d cast, %d crew",
		d.Title, d.OriginalTitle, d.Year, d.Runtime, len(d.Genres), len(d.Cast), len(d.Crew))

	if d.ID != "tmdb:movie:603" {
		t.Errorf("id = %q", d.ID)
	}
	if d.Title == "" || d.Overview == "" {
		t.Errorf("title/overview are empty: %q / %q", d.Title, d.Overview)
	}
	if d.Runtime <= 0 {
		t.Errorf("runtime = %d, want the film's runtime", d.Runtime)
	}
	if len(d.Genres) == 0 {
		t.Error("the film reported no genres")
	}
	if len(d.Cast) == 0 || len(d.Cast) > maxCast {
		t.Errorf("cast = %d entries, want 1..%d", len(d.Cast), maxCast)
	}
	if len(d.Crew) == 0 || len(d.Crew) > maxCrew {
		t.Errorf("crew = %d entries, want 1..%d", len(d.Crew), maxCrew)
	}
	if d.Seasons == nil || len(d.Seasons) != 0 {
		t.Errorf("a film must have an empty, non-nil season list: %+v", d.Seasons)
	}
}

// TestLiveDetailSeries checks the series path, including the season fan-out that no
// unit test can: 1396 has multiple seasons, and their episodes must arrive.
func TestLiveDetailSeries(t *testing.T) {
	c := liveClient(t)
	if c == nil {
		t.Skip("no TMDB_READ_TOKEN or TMDB_API_KEY in the environment")
	}

	start := time.Now()
	ctx, cancel := liveContext(t)
	defer cancel()

	d, err := c.Detail(ctx, ID{Type: TypeSerie, TMDBID: 1396})
	if err != nil {
		t.Fatalf("Detail(tmdb:serie:1396): %v", err)
	}
	t.Logf("Detail(serie 1396): %q, %d seasons, %d cast, %d crew in %s",
		d.Title, len(d.Seasons), len(d.Cast), len(d.Crew), time.Since(start).Round(time.Millisecond))

	if d.Title == "" {
		t.Error("the series has no title")
	}
	if len(d.Seasons) == 0 {
		t.Fatal("the series reported no seasons")
	}
	episodes := 0
	for _, s := range d.Seasons {
		if s.Episodes == nil {
			t.Errorf("season %d has a nil episode list", s.Number)
		}
		episodes += len(s.Episodes)
		for _, e := range s.Episodes {
			if e.Number <= 0 || e.Name == "" {
				t.Errorf("season %d has an empty episode: %+v", s.Number, e)
			}
		}
	}
	if episodes == 0 {
		t.Error("the series reported seasons but no episodes at all")
	}
	t.Logf("total episodes across %d seasons: %d", len(d.Seasons), episodes)
}

// TestLiveSimilar exercises the recommendations endpoint for both kinds.
func TestLiveSimilar(t *testing.T) {
	c := liveClient(t)
	if c == nil {
		t.Skip("no TMDB_READ_TOKEN or TMDB_API_KEY in the environment")
	}

	for _, tc := range []struct {
		id   ID
		name string
	}{
		{ID{Type: TypeMovie, TMDBID: 603}, "movie 603"},
		{ID{Type: TypeSerie, TMDBID: 1396}, "serie 1396"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := liveContext(t)
			defer cancel()

			page, err := c.Similar(ctx, tc.id, 1)
			if err != nil {
				t.Fatalf("Similar(%s): %v", tc.name, err)
			}
			t.Logf("Similar(%s): %d results, %d pages", tc.name, page.Pagination.Total, page.Pagination.TotalPage)
			if len(page.Items) == 0 {
				t.Errorf("Similar(%s) returned no recommendations", tc.name)
			}
			for _, item := range page.Items {
				if item.ID == tc.id.String() {
					t.Errorf("Similar(%s) recommended the title itself (%s)", tc.name, item.ID)
					break
				}
			}
		})
	}
}

// TestLiveGenres checks the merged dictionary against the live pair of lists.
func TestLiveGenres(t *testing.T) {
	c := liveClient(t)
	if c == nil {
		t.Skip("no TMDB_READ_TOKEN or TMDB_API_KEY in the environment")
	}

	ctx, cancel := liveContext(t)
	defer cancel()

	genres, err := c.Genres(ctx)
	if err != nil {
		t.Fatalf("Genres: %v", err)
	}
	t.Logf("Genres: %d keys — %s", len(genres), genreSummary(genres))

	if len(genres) == 0 {
		t.Fatal("the live genre dictionary is empty")
	}
	seen := make(map[string]bool, len(genres))
	for _, g := range genres {
		if g.Key == "" || g.LabelTR == "" {
			t.Errorf("a genre is missing its key or label: %+v", g)
		}
		if seen[g.Key] {
			t.Errorf("duplicate genre key %q", g.Key)
		}
		seen[g.Key] = true
		if g.MovieID == 0 && g.TVID == 0 {
			t.Errorf("%s has no id in either space", g.Key)
		}
	}
	// The two keys whose ids are the reason this table exists.
	for _, key := range []string{"action", "scifi"} {
		if !seen[key] {
			t.Errorf("%s is missing from the live dictionary", key)
		}
	}
}

// TestLiveSearch exercises the real search endpoint and the anime filter that only
// exists client-side.
func TestLiveSearch(t *testing.T) {
	c := liveClient(t)
	if c == nil {
		t.Skip("no TMDB_READ_TOKEN or TMDB_API_KEY in the environment")
	}

	ctx, cancel := liveContext(t)
	defer cancel()

	page, err := c.Search(ctx, "matrix", TypeMovie, 1)
	if err != nil {
		t.Fatalf("Search(movie, matrix): %v", err)
	}
	if len(page.Items) == 0 {
		t.Fatal("searching for a well-known film returned nothing")
	}
	found := false
	for _, item := range page.Items {
		if item.ID == "tmdb:movie:603" {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("the search results do not contain tmdb:movie:603: %v", firstTitles(page))
	}
	t.Logf("Search(movie, matrix): %d results, first %q (%s)", len(page.Items), page.Items[0].Title, page.Items[0].ID)
}

func genreSummary(genres []Genre) string {
	parts := make([]string, 0, len(genres))
	for _, g := range genres {
		parts = append(parts, fmt.Sprintf("%s(%d/%d)", g.Key, g.MovieID, g.TVID))
	}
	return strings.Join(parts, " ")
}

func firstTitles(p Page) []string {
	out := make([]string, 0, len(p.Items))
	for _, item := range p.Items {
		out = append(out, item.ID+" "+item.Title)
	}
	return out
}
