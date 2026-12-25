package handler

import (
	"net/http"
	"strconv"

	"geekmovievault/internal/httputil"
)

// episodeParams reads which episode a query names. A film, or a whole title, has
// neither number (0, 0). An episode has both: a season of 0 or more, where 0 is
// the specials, and an episode of 1 or more. A number that is missing or not a
// number is never read as 0. code is "" when the pair is usable.
func episodeParams(r *http.Request) (season, episode int, code, message string) {
	q := r.URL.Query()
	rawSeason, rawEpisode := q.Get("season"), q.Get("episode")
	if rawSeason == "" && rawEpisode == "" {
		return 0, 0, "", ""
	}
	pair := func() (int, int, string, string) {
		return 0, 0, httputil.CodeEpisodePairRequired, "season ve episode birlikte verilmelidir"
	}
	if rawSeason == "" || rawEpisode == "" {
		return pair()
	}
	season, seasonErr := strconv.Atoi(rawSeason)
	episode, episodeErr := strconv.Atoi(rawEpisode)
	if seasonErr != nil || episodeErr != nil || season < 0 || episode < 0 {
		return 0, 0, httputil.CodeInvalidSeasonOrEpisode, "Geçersiz sezon veya bölüm"
	}
	if episode == 0 && season > 0 {
		return pair()
	}
	return season, episode, "", ""
}
