package handler

import (
	"context"
	"testing"

	"geekmovievault/internal/catalog"
)

func TestWatchActionsAndStatus(t *testing.T) {
	h, fake := newTestHandler(t)
	u := newUser(t, h.DB, "bob", false)
	fake.detailFn = func(_ context.Context, id catalog.ID) (catalog.Detail, error) {
		return catalog.Detail{Seasons: []catalog.Season{
			{Number: 1, Episodes: []catalog.Episode{{Number: 1, AirDate: "2020-01-01"}}},
			{Number: 2, Episodes: []catalog.Episode{
				{Number: 1, AirDate: "2021-01-01"},
				{Number: 2, AirDate: "2021-02-01"},
				{Number: 3, AirDate: "2099-01-01"},
				{Number: 4},
			}},
		}}, nil
	}
	type response struct {
		Watched []struct {
			Season, Episode int
			At              string `json:"watched_at"`
		} `json:"watched_episodes"`
		Next *struct {
			Reason          string
			Season, Episode int
		} `json:"next_up"`
		Listed bool   `json:"is_watched"`
		ID     string `json:"media_id"`
	}
	id := "tmdb:serie:1"
	post := func(body string, code int) response {
		t.Helper()
		rec := doRequest(h.UpdateWatched, "POST", "/api/user/media/"+id+"/watched", body, withUser(&u), withPathValue("mediaID", id))
		statusIs(t, rec, code)
		var out response
		if code == 200 {
			decode(t, rec, &out)
		}
		return out
	}
	status := func() response {
		t.Helper()
		rec := doGet(h.GetMediaTrackingStatus, "/api/user/media/"+id+"/status", withUser(&u), withPathValue("mediaID", id))
		statusIs(t, rec, 200)
		var out response
		decode(t, rec, &out)
		return out
	}
	for _, bad := range []string{`{"action":"bad","scope":"show"}`, `{"action":"mark","scope":"other"}`, `{"action":"mark","scope":"episode","season":1}`, `{"action":"mark","scope":"season"}`, `{"action":"mark","scope":"through","episode":1}`} {
		post(bad, 400)
	}
	got := post(`{"action":"mark","scope":"through","season":2,"episode":1}`, 200)
	if len(got.Watched) != 2 || got.Watched[0].At == "" || got.Next == nil || got.Next.Episode != 2 || got.Next.Reason != "next" {
		t.Fatal(got)
	}
	if v := status(); v.ID != id || v.Listed || len(v.Watched) != 2 || v.Next == nil || v.Next.Season != 2 {
		t.Fatal(v)
	}
	got = post(`{"action":"mark","scope":"season","season":2}`, 200)
	if len(got.Watched) != 3 || got.Next == nil || got.Next.Reason != "upcoming" || !status().Listed {
		t.Fatal(got)
	}
	post(`{"action":"unmark","scope":"episode","season":1,"episode":1}`, 200)
	if status().Listed {
		t.Fatal("still listed")
	}
	h.DB.MustExec(`INSERT INTO user_integrations(user_id,provider,api_key,access_token,enabled) VALUES(?,'trakt','key','token',1),(?,'simkl','key','token',1)`, u.ID, u.ID)
	post(`{"action":"unmark","scope":"show"}`, 200)
	var queued int
	if err := h.DB.Get(&queued, `SELECT count(*) FROM sync_outbox WHERE op='history_remove' AND json_array_length(payload_json)=3 AND NOT EXISTS(SELECT 1 FROM json_each(payload_json) WHERE json_extract(value,'$.episode')<=0)`); err != nil || queued != 2 {
		t.Fatal(queued, err)
	}
	id = "tmdb:movie:1"
	post(`{"action":"mark","scope":"season","season":1}`, 400)
	got = post(`{"action":"mark","scope":"show"}`, 200)
	if len(got.Watched) != 1 || got.Next != nil || !status().Listed {
		t.Fatal(got)
	}
	rec := doRequest(h.RemoveUserListItem, "DELETE", "/api/user/lists/watched/items/"+id, "", withUser(&u), withPathValue("listID", "watched"), withPathValue("mediaID", id))
	statusIs(t, rec, 200)
	if len(status().Watched) != 0 {
		t.Fatal("list removal did not unwatch")
	}
	rec = doRequest(h.PutUserListItem, "PUT", "/api/user/lists/watched/items", `{"media_id":"tmdb:movie:1"}`, withUser(&u), withPathValue("listID", "watched"))
	statusIs(t, rec, 200)
	if len(status().Watched) != 1 {
		t.Fatal("list add did not mark")
	}
	post(`{"action":"unmark","scope":"show"}`, 200)
	if status().Listed {
		t.Fatal("movie still listed")
	}
}

func TestWatchedCompletionViaProgress(t *testing.T) {
	h, fake := newTestHandler(t)
	user := newUser(t, h.DB, "tester", false)
	const id = "tmdb:serie:42"
	fake.detailFn = func(context.Context, catalog.ID) (catalog.Detail, error) {
		return catalog.Detail{Status: "Ended", Seasons: []catalog.Season{
			{Number: 1, Episodes: []catalog.Episode{{Number: 1, AirDate: "2020-01-01"}, {Number: 2}}},
		}}, nil
	}
	statusIs(t, doRequest(h.UpdateWatched, "POST", "/api/user/media/"+id+"/watched", `{"action":"mark","scope":"show"}`, withPathValue("mediaID", id)), 401)
	for _, body := range []string{
		`{"media_id":"tmdb:serie:42","season":1,"episode":1,"completed":true}`,
		`{"media_id":"tmdb:serie:42","season":1,"episode":1,"position_seconds":10,"duration_seconds":100}`,
	} {
		statusIs(t, doRequest(h.UpsertProgress, "PUT", "/api/user/progress", body, withUser(&user)), 200)
	}
	rec := doGet(h.GetMediaTrackingStatus, "/api/user/media/"+id+"/status", withPathValue("mediaID", id), withUser(&user))
	statusIs(t, rec, 200)
	var got struct {
		Watched bool                      `json:"is_watched"`
		Next    struct{ Reason string }   `json:"next_up"`
		Latest  *struct{ Completed bool } `json:"latest_progress"`
	}
	decode(t, rec, &got)
	if !got.Watched || got.Next.Reason != "completed" || got.Latest == nil || got.Latest.Completed {
		t.Fatal(got)
	}
}

func TestEmptyWatchScope(t *testing.T) {
	h, fake := newTestHandler(t)
	user := newUser(t, h.DB, "tester", false)
	fake.detailFn = func(context.Context, catalog.ID) (catalog.Detail, error) {
		return catalog.Detail{Seasons: []catalog.Season{{Number: 1, Episodes: []catalog.Episode{{Number: 1, AirDate: "2099-01-01"}}}}}, nil
	}
	for _, scope := range []string{"episode", "season", "through"} {
		t.Run(scope, func(t *testing.T) {
			body := `{"action":"mark","scope":"` + scope + `","season":1,"episode":1}`
			rec := doRequest(h.UpdateWatched, "POST", "/api/user/media/tmdb:serie:1/watched", body, withUser(&user), withPathValue("mediaID", "tmdb:serie:1"))
			statusIs(t, rec, 404)
			var result map[string]string
			decode(t, rec, &result)
			if len(result) != 2 || result["code"] != "episode_unavailable" || result["error"] != "episode not found or not aired" {
				t.Fatal(result)
			}
		})
	}
}
