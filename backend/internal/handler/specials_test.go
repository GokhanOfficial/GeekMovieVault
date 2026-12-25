package handler

import (
	"context"
	"net/http"
	"testing"

	"geekmovievault/internal/catalog"
)

// Season 0 is the specials: a season like any other on the way to a stream, and
// never what a missing or unreadable season is read as.
func TestPlayIdentityAcceptsSpecialsAndNothingThatOnlyLooksLikeThem(t *testing.T) {
	h, _ := newTestHandler(t)
	user := newUser(t, h.DB, "tester", false)
	for query, want := range map[string]int{
		"season=0&episode=3":  http.StatusOK,
		"season=2&episode=3":  http.StatusOK,
		"episode=3":           http.StatusBadRequest,
		"season=&episode=3":   http.StatusBadRequest,
		"season=x&episode=3":  http.StatusBadRequest,
		"season=-1&episode=3": http.StatusBadRequest,
		"season=0":            http.StatusBadRequest,
		"season=0&episode=x":  http.StatusBadRequest,
		"season=2&episode=0":  http.StatusBadRequest,
	} {
		rec := doGet(h.StreamToken, "/api/auth/stream-token?media=tmdb:serie:1&type=serie&"+query, withUser(&user))
		if rec.Code != want {
			t.Errorf("%s: status %d, want %d (%s)", query, rec.Code, want, rec.Body)
		}
	}
	statusIs(t, doGet(h.StreamToken, "/api/auth/stream-token?media=tmdb:movie:1&type=movie&season=0&episode=3", withUser(&user)), http.StatusBadRequest)
}

func TestProgressOfASpecial(t *testing.T) {
	h, fake := newTestHandler(t)
	user := newUser(t, h.DB, "tester", false)
	fake.detailFn = func(context.Context, catalog.ID) (catalog.Detail, error) {
		return catalog.Detail{}, nil
	}
	put := func(body string, want int) {
		t.Helper()
		statusIs(t, doRequest(h.UpsertProgress, "PUT", "/api/user/progress", body, withUser(&user)), want)
	}
	// Without a season this would be filed under the specials.
	put(`{"media_id":"tmdb:serie:1","episode":3,"position_seconds":60,"duration_seconds":100}`, http.StatusBadRequest)
	put(`{"media_id":"tmdb:serie:1","season":1,"episode":2,"position_seconds":60,"duration_seconds":100}`, http.StatusOK)
	put(`{"media_id":"tmdb:serie:1","season":0,"episode":3,"completed":true}`, http.StatusOK)

	// A finished special leaves the series where it was.
	rec := doGet(h.GetContinueWatching, "/api/user/continue-watching", withUser(&user))
	statusIs(t, rec, http.StatusOK)
	var got struct {
		Items []struct{ Season, Episode int } `json:"items"`
	}
	decode(t, rec, &got)
	if len(got.Items) != 1 || got.Items[0].Season != 1 || got.Items[0].Episode != 2 {
		t.Errorf("continue watching = %+v, want the half-watched S1E2", got.Items)
	}
}

func TestMarkingSpecials(t *testing.T) {
	h, fake := newTestHandler(t)
	user := newUser(t, h.DB, "tester", false)
	fake.detailFn = func(context.Context, catalog.ID) (catalog.Detail, error) {
		return catalog.Detail{Seasons: []catalog.Season{
			{Number: 0, Episodes: []catalog.Episode{{Number: 1, AirDate: "2020-01-01"}, {Number: 2, AirDate: "2020-02-01"}}},
			{Number: 1, Episodes: []catalog.Episode{{Number: 1, AirDate: "2020-03-01"}}},
		}}, nil
	}
	const id = "tmdb:serie:1"
	post := func(body string, want int) (out struct {
		Watched []struct{ Season, Episode int } `json:"watched_episodes"`
	}) {
		t.Helper()
		rec := doRequest(h.UpdateWatched, "POST", "/api/user/media/"+id+"/watched", body, withUser(&user), withPathValue("mediaID", id))
		statusIs(t, rec, want)
		if want == http.StatusOK {
			decode(t, rec, &out)
		}
		return out
	}
	listed := func() bool {
		t.Helper()
		rec := doGet(h.GetMediaTrackingStatus, "/", withUser(&user), withPathValue("mediaID", id))
		statusIs(t, rec, http.StatusOK)
		return decodeMap(t, rec)["is_watched"] == true
	}

	post(`{"action":"mark","scope":"episode","episode":1}`, http.StatusBadRequest)
	post(`{"action":"mark","scope":"through","season":0,"episode":1}`, http.StatusBadRequest)
	if got := post(`{"action":"mark","scope":"episode","season":0,"episode":1}`, http.StatusOK); len(got.Watched) != 1 || got.Watched[0].Season != 0 {
		t.Fatalf("watched = %+v, want the one special", got.Watched)
	}
	if got := post(`{"action":"mark","scope":"season","season":0}`, http.StatusOK); len(got.Watched) != 2 {
		t.Fatalf("watched = %+v, want both specials", got.Watched)
	}
	post(`{"action":"mark","scope":"show"}`, http.StatusOK)
	post(`{"action":"unmark","scope":"season","season":0}`, http.StatusOK)
	if !listed() {
		t.Error("unmarking the specials took the show off the watched list")
	}
}
