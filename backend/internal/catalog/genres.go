// This file is the genre dictionary: the one table that maps TMDB's two genre id
// spaces onto the project's flat genre keys, and the Genres method that refreshes
// it from TMDB.
//
// Two id spaces exist because TMDB numbers movie and TV genres separately. Action
// is 28 for films but 10759 for series; comedy happens to be 35 in both. A single
// id field would therefore be wrong for one side of every filtered browse, which
// is why Genre carries MovieID and TVID and why every lookup here is by
// (space, id) rather than by id alone.
package catalog

import (
	"context"
	"fmt"
	"net/url"
	"sort"
)

// animeGenreID is TMDB's Animation genre id. It is 16 in both spaces, which is
// the only reason an anime filter can be written as a bare genre id.
const animeGenreID = 16

// genreDef is one project genre and where it lives in TMDB's two lists.
//
// SortOrder mirrors migration 003's seed (10, 20, ... 200) so the catalogue's
// genre list renders in the order the UI and the seeded table already expect. It
// is declared here rather than fetched because TMDB has no concept of our display
// order. The `korean` seed (140) is deliberately absent: 10769 is not a TMDB
// genre id at all, which is why the plan deletes that row rather than mapping it.
//
// LabelTR is TMDB's Turkish label for the movie space and TVLabelTR for the TV
// space, taken from the verified live lists (task 1, 2026-10-26). They are needed
// for list items, which carry bare genre ids and cannot wait for a genres fetch;
// Genres() prefers the live labels and falls back to these.
type genreDef struct {
	Key       string
	MovieID   int
	TVID      int
	SortOrder int
	LabelTR   string
	TVLabelTR string
}

// genreDefs is ordered by SortOrder. Every key the project filters on appears
// exactly once, and every id that has no project key (Çocuklar, Haber,
// Gerçeklik, Talk, Pembe Dizi, Savaş & Politik) is absent — a genre the project
// cannot filter on must not be advertised as one.
var genreDefs = []genreDef{
	{Key: "action", MovieID: 28, TVID: 10759, SortOrder: 10, LabelTR: "Aksiyon", TVLabelTR: "Aksiyon & Macera"},
	{Key: "comedy", MovieID: 35, TVID: 35, SortOrder: 20, LabelTR: "Komedi", TVLabelTR: "Komedi"},
	{Key: "drama", MovieID: 18, TVID: 18, SortOrder: 30, LabelTR: "Dram", TVLabelTR: "Dram"},
	{Key: "scifi", MovieID: 878, TVID: 10765, SortOrder: 40, LabelTR: "Bilim-Kurgu", TVLabelTR: "Bilim Kurgu & Fantazi"},
	{Key: "crime", MovieID: 80, TVID: 80, SortOrder: 50, LabelTR: "Suç", TVLabelTR: "Suç"},
	{Key: "mystery", MovieID: 9648, TVID: 9648, SortOrder: 60, LabelTR: "Gizem", TVLabelTR: "Gizem"},
	{Key: "thriller", MovieID: 53, TVID: 0, SortOrder: 70, LabelTR: "Gerilim"},
	{Key: "horror", MovieID: 27, TVID: 0, SortOrder: 80, LabelTR: "Korku"},
	{Key: "romance", MovieID: 10749, TVID: 0, SortOrder: 90, LabelTR: "Romantik"},
	{Key: "animation", MovieID: 16, TVID: 16, SortOrder: 100, LabelTR: "Animasyon", TVLabelTR: "Animasyon"},
	{Key: "adventure", MovieID: 12, TVID: 0, SortOrder: 110, LabelTR: "Macera"},
	{Key: "fantasy", MovieID: 14, TVID: 0, SortOrder: 120, LabelTR: "Fantastik"},
	{Key: "family", MovieID: 10751, TVID: 10751, SortOrder: 130, LabelTR: "Aile", TVLabelTR: "Aile"},
	{Key: "documentary", MovieID: 99, TVID: 99, SortOrder: 150, LabelTR: "Belgesel", TVLabelTR: "Belgesel"},
	{Key: "history", MovieID: 36, TVID: 0, SortOrder: 160, LabelTR: "Tarih"},
	{Key: "war", MovieID: 10752, TVID: 0, SortOrder: 170, LabelTR: "Savaş"},
	{Key: "music", MovieID: 10402, TVID: 0, SortOrder: 180, LabelTR: "Müzik"},
	{Key: "western", MovieID: 37, TVID: 37, SortOrder: 190, LabelTR: "Vahşi Batı", TVLabelTR: "Vahşi Batı"},
	{Key: "tv_movie", MovieID: 10770, TVID: 0, SortOrder: 200, LabelTR: "TV film"},
}

var (
	genreDefsByMovieID = make(map[int]genreDef, len(genreDefs))
	genreDefsByTVID    = make(map[int]genreDef, len(genreDefs))
)

func init() {
	for _, g := range genreDefs {
		if g.MovieID != 0 {
			genreDefsByMovieID[g.MovieID] = g
		}
		if g.TVID != 0 {
			genreDefsByTVID[g.TVID] = g
		}
	}
}

// genreDefFor returns the project genre for a TMDB id in the space this kind
// lives in.
//
// The space is chosen by TMDBPath, not by a second switch on MediaType: this file
// must not become the second place that knows serie/anime are TV (see
// MediaType.TMDBPath). A movie id looked up in the TV space simply misses, which
// is correct — 28 is not a TV genre and must not resolve to action there.
func genreDefFor(id int, t MediaType) (genreDef, bool) {
	if t.TMDBPath() == "tv" {
		g, ok := genreDefsByTVID[id]
		return g, ok
	}
	g, ok := genreDefsByMovieID[id]
	return g, ok
}

// genreRef maps one TMDB genre to the project's display pair.
//
// liveLabel is the label the response carried (detail documents include genre
// names; list documents do not). It is preferred when present so a TMDB label
// change reaches the UI without a code change; the static table is the fallback
// for list rows and for a response whose label is empty.
func genreRef(id int, liveLabel string, t MediaType) GenreRef {
	def, ok := genreDefFor(id, t)
	if !ok {
		// A TMDB genre with no project key: not an error, just not something the
		// project can filter on. Emitting it would put a key in the UI that every
		// browse request then ignores.
		return GenreRef{}
	}
	label := liveLabel
	if label == "" {
		if t.TMDBPath() == "tv" && def.TVLabelTR != "" {
			label = def.TVLabelTR
		} else {
			label = def.LabelTR
		}
	}
	return GenreRef{Key: def.Key, LabelTR: label}
}

// genreRefsForIDs maps a list row's genre_ids, dropping any that have no project
// key. The result is non-nil so the JSON is [] and not null.
func genreRefsForIDs(ids []int, t MediaType) []GenreRef {
	out := make([]GenreRef, 0, len(ids))
	for _, id := range ids {
		if ref := genreRef(id, "", t); ref.Key != "" {
			out = append(out, ref)
		}
	}
	return out
}

// Genres returns the catalogue's genre dictionary, built from TMDB's two live
// lists and merged into the project's keys.
//
// It is cached for 24 hours: TMDB changes its genre list roughly never, and the
// call is two extra requests on a cold detail page otherwise. The two lists are
// fetched sequentially — it is once a day, and a third goroutine for one pair of
// calls is complexity with no reader.
//
// A key is included only when at least one of its ids is actually present in the
// corresponding live list. A key with MovieID and TVID both missing is dropped,
// which is the "genre keys with no TMDB counterpart must not appear" rule: if
// TMDB ever retires an id, the key leaves the menu instead of filtering to an
// empty page forever.
func (c *Client) Genres(ctx context.Context) ([]Genre, error) {
	params := url.Values{}
	params.Set("language", langTR)

	return c.genres.get(ctx, "genres:"+langTR, ttlGenres, func(fctx context.Context) ([]Genre, error) {
		var movieList, tvList tmdbGenreList
		if err := c.do(fctx, "/genre/movie/list", params, &movieList); err != nil {
			return nil, err
		}
		if err := c.do(fctx, "/genre/tv/list", params, &tvList); err != nil {
			return nil, fmt.Errorf("genre tv list: %w", err)
		}

		movieLabels := make(map[int]string, len(movieList.Genres))
		for _, g := range movieList.Genres {
			movieLabels[g.ID] = g.Name
		}
		tvLabels := make(map[int]string, len(tvList.Genres))
		for _, g := range tvList.Genres {
			tvLabels[g.ID] = g.Name
		}

		out := make([]Genre, 0, len(genreDefs))
		for _, def := range genreDefs {
			movieID := 0
			if _, ok := movieLabels[def.MovieID]; ok && def.MovieID != 0 {
				movieID = def.MovieID
			}
			tvID := 0
			if _, ok := tvLabels[def.TVID]; ok && def.TVID != 0 {
				tvID = def.TVID
			}
			if movieID == 0 && tvID == 0 {
				continue
			}

			// The movie label wins when the key exists in both spaces: it is the
			// shorter, more familiar form ("Aksiyon", not "Aksiyon & Macera") and
			// matches what the seeded genres table already shows. scifi is the one
			// key where the two spaces' labels disagree substantively, and the movie
			// label ("Bilim-Kurgu") is the one the browse menu has always used.
			label := movieLabels[movieID]
			if label == "" {
				label = tvLabels[tvID]
			}
			out = append(out, Genre{Key: def.Key, LabelTR: label, MovieID: movieID, TVID: tvID})
		}

		sort.SliceStable(out, func(i, j int) bool {
			return sortOrderOf(out[i].Key) < sortOrderOf(out[j].Key)
		})
		return out, nil
	})
}

// sortOrderOf returns a key's seed order. Unknown keys sort last; they cannot
// occur today, and a stable fallback is safer than a panic in a comparator.
func sortOrderOf(key string) int {
	for _, def := range genreDefs {
		if def.Key == key {
			return def.SortOrder
		}
	}
	return 1 << 30
}

// tmdbGenreList is the body of /genre/movie/list and /genre/tv/list.
type tmdbGenreList struct {
	Genres []tmdbGenre `json:"genres"`
}
