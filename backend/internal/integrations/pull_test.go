package integrations

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"geekmovievault/internal/catalog"
)

func pullServer(t *testing.T, provider string, h http.HandlerFunc) (*Service, int) {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	db, u := openIntegrationTestDB(t)
	s := NewService(db)
	s.Trakt.BaseURL = srv.URL
	s.Simkl.BaseURL = srv.URL
	_, err := s.Store.SaveIntegration(t.Context(), u, provider, IntegrationSaveInput{APIKey: "id", AccessToken: "access"})
	if err != nil {
		t.Fatal(err)
	}
	return s, u
}

func fixture(t *testing.T, name string) string {
	t.Helper()
	raw, err := os.ReadFile("testdata/" + name + ".json")
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func checkExpanse(t *testing.T, s *Service, u, bit int) {
	t.Helper()
	rows, err := s.Store.ListWatched(t.Context(), u, "tmdb:serie:63639")
	if err != nil || len(rows) != 51 || rows[0].Sources != bit {
		t.Fatalf("rows %d err %v", len(rows), err)
	}
	var eps []catalog.Episode
	for n := 1; n <= 6; n++ {
		eps = append(eps, catalog.Episode{Number: n, AirDate: "2020-01-01"})
	}
	next := ResolveNextUp([]catalog.Season{{Number: 5, Episodes: eps}}, rows, nil, false, time.Now())
	if next.Season != 5 || next.Episode != 6 || next.Reason != "next" {
		t.Fatal(next)
	}
	var count int
	if err = s.Store.db.Get(&count, "SELECT COUNT(*) FROM watch_progress"); err != nil || count != 0 {
		t.Fatal(count, err)
	}
}

func TestSimklEpisodePull(t *testing.T) {
	shows, anime := fixture(t, "simkl_expanse"), fixture(t, "simkl_anime")
	var stage, calls, settings atomic.Int32
	svc, u := pullServer(t, ProviderSimkl, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		q := r.URL.Query()
		phase := stage.Load()
		if strings.HasPrefix(r.URL.Path, "/sync/all-items/") && q.Get("extended") != "simkl_ids_only" {
			if q.Get("include_all_episodes") != "yes" || q.Get("episode_watched_at") != "yes" || !strings.Contains(q.Get("extended"), "full") {
				t.Error(r.URL)
			}
			if phase > 0 && q.Get("date_from") != "2025-01-01T00:00:00Z" {
				t.Error(r.URL)
			}
		}
		switch r.URL.Path {
		case "/sync/activities":
			w.Header().Set("X-RateLimit-Limit", "500")
			w.Header().Set("X-RateLimit-Remaining", "499")
			if phase == 0 {
				fmt.Fprint(w, `{"all":"2025-01-01T00:00:00Z","tv_shows":{"watching":"a"},"extra":123}`)
			} else {
				fmt.Fprint(w, `{"all":"2025-02-01T00:00:00Z","tv_shows":{"watching":"b","removed_from_list":"b"}}`)
			}
		case "/users/settings":
			settings.Add(1)
			fmt.Fprint(w, `{"account":{"type":"vip"},"user":{"name":"alice"}}`)
		case "/sync/all-items/shows":
			if phase == 0 {
				fmt.Fprint(w, shows)
			} else if q.Get("extended") == "simkl_ids_only" {
				if q.Has("date_from") {
					t.Error(r.URL)
				}
				if phase == 1 {
					http.Error(w, "oops", 503)
					return
				}
				fmt.Fprint(w, `{}`)
			} else {
				fmt.Fprint(w, `{"shows":[]}`)
			}
		case "/sync/all-items/anime":
			if phase > 0 || !strings.Contains(q.Get("extended"), "full_seasons_tmdb") {
				t.Error(r.URL)
			}
			fmt.Fprint(w, anime)
		case "/sync/all-items/movies":
			if phase > 0 {
				t.Error(r.URL)
			}
			fmt.Fprint(w, `{"movies":[{"status":"completed","movie":{"ids":{"simkl":88}}},{"status":"completed","movie":{"ids":{"simkl":89,"tmdb":"603","imdb":123}}}]}`)
		default:
			t.Error(r.URL)
			w.WriteHeader(404)
		}
	})
	ctx := t.Context()
	run := func() error { _, _, err := svc.SyncProvider(ctx, u, ProviderSimkl); return err }
	if err := run(); err != nil {
		t.Fatal(err)
	}
	checkExpanse(t, svc, u, 4)
	for id, key := range map[string]EpisodeKey{"tmdb:anime:37854": {2, 2}, "tmdb:anime:1429": {2, 1}, "tmdb:movie:603": {}} {
		rows, err := svc.Store.ListWatched(ctx, u, id)
		if err != nil || len(rows) != 1 || rows[0].EpisodeKey != key {
			t.Fatal(id, rows, err)
		}
	}
	db := svc.Store.db
	var n int
	if err := db.Get(&n, `SELECT count(*) FROM sync_unmatched WHERE remote_key IN ('simkl:501:s1e45','simkl:88')`); err != nil || n != 2 {
		t.Fatal(n, err)
	}
	var quota struct {
		Tier      string
		Remaining int
		Reset     string
		Result    string
	}
	if err := db.Get(&quota, `SELECT account_tier tier,quota_remaining remaining,quota_reset_at AS "reset", last_result_json result FROM integration_sync_state`); err != nil || quota.Tier != "vip" || quota.Remaining != 499 || quota.Reset == "" {
		t.Fatal(quota, err)
	}
	var result map[string]int
	if err := json.Unmarshal([]byte(quota.Result), &result); err != nil || result["pulled_episodes"] != 53 || result["pulled_movies"] != 1 || result["watchlist_added"] != 1 || result["unmatched"] != 2 {
		t.Fatal(result, err)
	}
	before := calls.Load()
	if err := run(); err != nil || calls.Load() != before+1 {
		t.Fatal(calls.Load(), err)
	}
	var previous string
	if err := db.Get(&previous, "SELECT last_result_json FROM integration_sync_state"); err != nil || previous != quota.Result {
		t.Fatal(previous, err)
	}
	stage.Store(1)
	if err := run(); err == nil {
		t.Fatal("expected failure")
	}
	var snap string
	if err := db.Get(&snap, "SELECT activities_json FROM integration_sync_state"); err != nil || !strings.Contains(snap, "extra") {
		t.Fatal(snap, err)
	}
	if in, _, _, err := svc.Store.GetMediaListMembership(ctx, u, "tmdb:serie:70523"); err != nil || !in {
		t.Fatal(in, err)
	}
	stage.Store(2)
	if err := run(); err != nil {
		t.Fatal(err)
	}
	if in, _, _, err := svc.Store.GetMediaListMembership(ctx, u, "tmdb:serie:70523"); err != nil || in || settings.Load() != 1 {
		t.Fatal(in, err, settings.Load())
	}
	checkExpanse(t, svc, u, 4)
}

func TestTraktEpisodePullAndPagination(t *testing.T) {
	shows := fixture(t, "trakt_expanse")
	var calls, stage, pages atomic.Int32
	svc, u := pullServer(t, ProviderTrakt, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if !strings.HasPrefix(r.UserAgent(), "GeekMovieVault/") {
			t.Error(r.UserAgent())
		}
		switch r.URL.Path {
		case "/sync/last_activities":
			w.Header().Set("X-Ratelimit", `{"limit":1000,"remaining":912,"until":"2027-01-01T00:00:00Z"}`)
			fmt.Fprintf(w, `{"all":"%d","watchlist":{"updated_at":"%d"}}`, stage.Load(), stage.Load())
		case "/sync/watched/shows":
			w.Header().Set("X-Pagination-Page-Count", "1")
			if r.URL.Query().Get("extended") != "progress" {
				fmt.Fprint(w, `[{"show":{"ids":{"tmdb":63639}}}]`)
				return
			}
			fmt.Fprint(w, shows)
		case "/sync/watched/movies":
			w.Header().Set("X-Pagination-Page-Count", "1")
			if r.URL.Query().Get("page") != "1" || r.URL.Query().Get("limit") != "100" {
				t.Error(r.URL)
			}
			fmt.Fprint(w, `[{"movie":{"ids":{"tmdb":603}},"last_watched_at":"2022-01-01T00:00:00Z"}]`)
		case "/sync/watchlist":
			w.Header().Set("X-Pagination-Page-Count", "1")
			w.Header().Set("X-Pagination-Item-Count", "3")
			if stage.Load() > 0 {
				w.Header().Set("X-Pagination-Item-Count", "0")
				fmt.Fprint(w, "[]")
				return
			}
			page := r.URL.Query().Get("page")
			if page == "" || r.URL.Query().Get("limit") == "" {
				t.Error(r.URL)
				w.WriteHeader(400)
				return
			}
			pages.Add(1)
			w.Header().Set("X-Pagination-Page-Count", "3")
			fmt.Fprintf(w, `[{"type":"movie","movie":{"ids":{"tmdb":%s}}}]`, page)
		case "/users/settings":
			fmt.Fprint(w, `{"user":{"vip":true},"limits":{"watchlist":{"item_count":100}}}`)
		default:
			t.Error(r.URL)
			w.WriteHeader(404)
		}
	})
	ctx := t.Context()
	run := func() {
		t.Helper()
		if _, _, err := svc.SyncProvider(ctx, u, ProviderTrakt); err != nil {
			t.Fatal(err)
		}
	}
	run()
	checkExpanse(t, svc, u, 2)
	if pages.Load() != 3 {
		t.Fatal(pages.Load())
	}
	var count int
	if err := svc.Store.db.Get(&count, `SELECT COUNT(*) FROM integration_sync_state WHERE quota_limit=1000 AND quota_remaining=912 AND account_tier='vip' AND json_extract(limits_json,'$.watchlist.item_count')=100 AND json_extract(last_result_json,'$.watchlist_added')=3`); err != nil || count != 1 {
		t.Fatal(count, err)
	}
	before := calls.Load()
	run()
	if calls.Load() != before+1 {
		t.Fatal(calls.Load())
	}
	stage.Store(1)
	run()
	if in, _, _, err := svc.Store.GetMediaListMembership(ctx, u, "tmdb:movie:3"); err != nil || in {
		t.Fatal(in, err)
	}
}

func TestSyncSingleFlight(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	svc, u := pullServer(t, ProviderTrakt, func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			close(entered)
			<-release
		}
		w.WriteHeader(503)
	})
	done := make(chan struct{})
	go func() { defer close(done); _, _, _ = svc.SyncProvider(t.Context(), u, ProviderTrakt) }()
	<-entered
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	_, _, _ = newServiceWithTrakt(svc).SyncProvider(ctx, u, ProviderTrakt)
	close(release)
	<-done
	if calls.Load() != 1 {
		t.Fatal(calls.Load())
	}
}

func newServiceWithTrakt(s *Service) *Service {
	other := NewService(s.Store.db)
	other.Trakt.BaseURL = s.Trakt.BaseURL
	return other
}

func TestSimklMaxItemsAndDailySettings(t *testing.T) {
	var settings, phase, splits atomic.Int32
	svc, u := pullServer(t, ProviderSimkl, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/sync/activities":
			fmt.Fprintf(w, `{"all":"%d","movies":{"all":"%d"}}`, phase.Load(), phase.Load())
		case "/sync/all-items/movies":
			http.Error(w, `{"error":"max_items"}`, 400)
		case "/sync/all-items/shows":
			fmt.Fprint(w, `{"shows":[]}`)
		case "/sync/all-items/anime":
			fmt.Fprint(w, `{"anime":[]}`)
		case "/sync/all-items/movies/completed":
			splits.Add(1)
			fmt.Fprint(w, `{"movies":[{"movie":{"ids":{"simkl":123,"tmdb":"603"}}}]}`)
		case "/sync/all-items/movies/dropped", "/sync/all-items/movies/plantowatch":
			splits.Add(1)
			fmt.Fprint(w, `{"movies":[]}`)
		case "/users/settings":
			settings.Add(1)
			fmt.Fprint(w, `{"account":{"type":"pro"}}`)
		default:
			t.Error(r.URL)
			w.WriteHeader(404)
		}
	})
	now := time.Now().UTC()
	svc.Store.now = func() time.Time { return now }
	for i := range 3 {
		phase.Store(int32(i))
		if i == 2 {
			now = now.Add(25 * time.Hour)
		}
		if _, sum, err := svc.SyncProvider(t.Context(), u, ProviderSimkl); err != nil || sum.Watched != max(0, 1-i) {
			t.Fatal(sum, err)
		}
	}
	if settings.Load() != 2 || splits.Load() != 9 {
		t.Fatal(settings.Load(), splits.Load())
	}
}

func TestSimklQuotaClock(t *testing.T) {
	for stamp, want := range map[string]string{
		"2026-03-08T06:00:00Z": "2026-03-09T04:00:00Z",
		"2026-11-01T05:30:00Z": "2026-11-02T05:00:00Z",
	} {
		at, _ := time.Parse(time.RFC3339, stamp)
		if got := simklReset(at); got != want {
			t.Errorf("%s: %s", stamp, got)
		}
	}
}

func TestImportMergeAndWatchlistDelta(t *testing.T) {
	var phase atomic.Int32
	svc, u := pullServer(t, ProviderSimkl, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/sync/activities":
			fmt.Fprintf(w, `{"all":"%d","movies":{"completed":"%d"}}`, phase.Load(), phase.Load())
		case "/sync/all-items/shows", "/sync/all-items/anime", "/users/settings":
			fmt.Fprint(w, "{}")
		case "/sync/all-items/movies":
			if phase.Load() == 0 {
				fmt.Fprint(w, `{"movies":[{"status":"plantowatch","movie":{"ids":{"simkl":1,"tmdb":1}}},{"status":"plantowatch","movie":{"ids":{"simkl":2,"tmdb":2}}}]}`)
			} else {
				fmt.Fprint(w, `{"movies":[{"status":"completed","last_watched_at":"2020-01-01T00:00:00Z","movie":{"ids":{"simkl":1,"tmdb":1}}},{"status":"completed","movie":{"ids":{"simkl":3,"tmdb":3}}}]}`)
			}
		default:
			t.Error(r.URL)
			w.WriteHeader(404)
		}
	})
	store, ctx := svc.Store, t.Context()
	if err := store.UpsertWatched(ctx, u, "tmdb:movie:1", WatchedItem{WatchedAt: "2022-01-01T00:00:00Z", Sources: 1}); err != nil {
		t.Fatal(err)
	}
	if err := store.Unwatch(ctx, u, "tmdb:movie:3", EpisodeKey{}); err != nil {
		t.Fatal(err)
	}
	store.WatchChangeSink = func(_ int, _ string, _ []EpisodeKey, _ string) { t.Error("remote change notified local sink") }
	for i := range 2 {
		phase.Store(int32(i))
		if _, _, err := svc.SyncProvider(ctx, u, ProviderSimkl); err != nil {
			t.Fatal(err)
		}
	}
	if rows, err := store.ListWatched(ctx, u, "tmdb:movie:1"); err != nil || len(rows) != 1 || rows[0].Sources != 5 || rows[0].WatchedAt != "2020-01-01T00:00:00Z" {
		t.Fatal(rows, err)
	}
	if rows, err := store.ListWatched(ctx, u, "tmdb:movie:3"); err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
	for id, want := range map[string]bool{"tmdb:movie:1": false, "tmdb:movie:2": true} {
		if in, _, _, err := store.GetMediaListMembership(ctx, u, id); err != nil || in != want {
			t.Fatal(id, in, err)
		}
	}
}

func TestSettingsFailureKeepsPullAndAllowsRetry(t *testing.T) {
	var calls atomic.Int32
	svc, u := pullServer(t, ProviderSimkl, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/sync/activities":
			fmt.Fprintf(w, `{"all":"%d"}`, calls.Load())
		case "/users/settings":
			if calls.Add(1) == 1 {
				w.WriteHeader(429)
				return
			}
			fmt.Fprint(w, `{"account":{"type":"vip"}}`)
		case "/sync/all-items/movies":
			fmt.Fprint(w, `{"movies":[{"status":"completed","movie":{"ids":{"tmdb":3}}}]}`)
		default:
			fmt.Fprint(w, "{}")
		}
	})
	db := svc.Store.db
	db.MustExec(`INSERT INTO integration_sync_state(user_id,provider,account_tier,limits_json) VALUES(?,'simkl','free','{}')`, u)
	ctx := t.Context()
	if _, sum, err := svc.SyncProvider(ctx, u, ProviderSimkl); err != nil || sum.Watched != 1 {
		t.Fatal(sum, err)
	}
	var kept bool
	if err := db.Get(&kept, `SELECT activities_json IS NOT NULL AND settings_checked_at IS NULL AND account_tier='free' AND limits_json='{}' FROM integration_sync_state`); err != nil || !kept {
		t.Fatal(kept, err)
	}
	if _, _, err := svc.SyncProvider(ctx, u, ProviderSimkl); err != nil || calls.Load() != 2 {
		t.Fatal(err, calls.Load())
	}
}

func TestUnmatchedWithoutProviderID(t *testing.T) {
	svc, u := pullServer(t, ProviderTrakt, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/sync/last_activities":
			fmt.Fprint(w, `{"all":"1"}`)
		case "/sync/watched/movies":
			w.Header().Set("X-Pagination-Page-Count", "1")
			fmt.Fprint(w, `[{"movie":{"title":"No id"}},{"movie":{"title":"Other","ids":{"tmdb":"44"}}}]`)
		case "/users/settings":
			fmt.Fprint(w, "{}")
		default:
			fmt.Fprint(w, "[]")
		}
	})
	if _, sum, err := svc.SyncProvider(t.Context(), u, ProviderTrakt); err != nil || sum.Watched != 1 {
		t.Fatal(sum, err)
	}
	var title string
	if err := svc.Store.db.Get(&title, "SELECT title FROM sync_unmatched"); err != nil || title != "No id" {
		t.Fatal(title, err)
	}
}

func TestTraktLargeLibraryAndAtomicRetry(t *testing.T) {
	var phase atomic.Int32
	svc, u := pullServer(t, ProviderTrakt, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/sync/last_activities":
			fmt.Fprintf(w, `{"all":"%d","movies":{"watched_at":"%d"}}`, phase.Load(), phase.Load())
		case "/sync/watched/shows":
			w.Header().Set("X-Pagination-Page-Count", "1")
			fmt.Fprint(w, "[]")
		case "/sync/watched/movies":
			w.Header().Set("X-Pagination-Page-Count", "3")
			if phase.Load() != 0 {
				fmt.Fprint(w, "[]")
				return
			}
			page, _ := strconv.Atoi(r.URL.Query().Get("page"))
			first := (page-1)*100 + 1
			fmt.Fprint(w, "[")
			for n := first; n <= min(first+99, 211); n++ {
				if n != first {
					fmt.Fprint(w, ",")
				}
				fmt.Fprintf(w, `{"movie":{"ids":{"tmdb":%d}},"last_watched_at":"2020-05-01T10:00:00Z"}`, n)
			}
			fmt.Fprint(w, "]")
		case "/sync/watchlist":
			w.Header().Set("X-Pagination-Page-Count", "1")
			fmt.Fprint(w, "[]")
		case "/users/settings":
			fmt.Fprint(w, "{}")
		default:
			t.Error(r.URL)
			w.WriteHeader(404)
		}
	})
	db := svc.Store.db
	db.MustExec(`CREATE TRIGGER reject_watch BEFORE INSERT ON watched_items WHEN NEW.media_id='tmdb:movie:210'
 BEGIN SELECT RAISE(ABORT,'watch rejected'); END;`)
	ctx := t.Context()
	if _, _, err := svc.SyncProvider(ctx, u, ProviderTrakt); err == nil {
		t.Fatal("expected write error")
	}
	var rolledBack bool
	if err := db.Get(&rolledBack, `SELECT activities_json IS NULL AND last_full_sync_at IS NULL
 AND NOT EXISTS(SELECT 1 FROM watched_items) AND NOT EXISTS(SELECT 1 FROM user_list_items)
 FROM integration_sync_state`); err != nil || !rolledBack {
		t.Fatal(rolledBack, err)
	}
	db.MustExec("DROP TRIGGER reject_watch")
	if _, sum, err := svc.SyncProvider(ctx, u, ProviderTrakt); err != nil || sum.Watched != 211 {
		t.Fatal(sum, err)
	}
	phase.Store(1)
	if _, sum, err := svc.SyncProvider(ctx, u, ProviderTrakt); err != nil || sum.Watched != 0 {
		t.Fatal(sum, err)
	}
	var kept int
	if err := db.Get(&kept, "SELECT COUNT(*) FROM watched_items WHERE deleted_at IS NULL"); err != nil || kept != 211 {
		t.Fatal(kept, err)
	}
	if err := svc.Store.DeleteIntegration(ctx, u, ProviderTrakt); err != nil {
		t.Fatal(err)
	}
	var states int
	if err := db.Get(&states, "SELECT COUNT(*) FROM integration_sync_state"); err != nil || states != 0 {
		t.Fatal(states, err)
	}
}

// Medium's two-part "Four Dreams" is one TMDB episode. SIMKL 3x2 has no
// equivalent and 3x3 maps to 3x2. Distinct dates expose accidental collisions.
func TestSimklMediumEpisodeMapping(t *testing.T) {
	s, u := pullServer(t, ProviderSimkl, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/sync/activities":
			fmt.Fprint(w, `{"all":"2026-01-01T00:00:00Z"}`)
		case "/sync/all-items/shows":
			if r.URL.Query().Get("extended") != "full,full_seasons_tmdb" {
				t.Error(r.URL)
			}
			fmt.Fprint(w, `{"shows":[{"status":"completed","show":{"title":"Medium","ids":{"simkl":2779,"tmdb":"36"}},"seasons":[{"number":3,"episodes":[
 {"number":1,"tmdb":{"season":3,"episode":1}},
 {"number":2,"watched_at":"2025-01-02T00:00:00Z"},
 {"number":3,"tmdb":{"season":3,"episode":2},"watched_at":"2025-01-03T00:00:00Z"},
 {"number":4,"tmdb":{"season":3,"episode":3}}
 ]}]}]}`)
		default:
			fmt.Fprint(w, "{}")
		}
	})
	ctx := t.Context()
	if _, _, err := s.SyncProvider(ctx, u, ProviderSimkl); err != nil {
		t.Fatal(err)
	}
	const id = "tmdb:serie:36"
	rows, err := s.Store.ListWatched(ctx, u, id)
	if err != nil || len(rows) != 3 || rows[1].EpisodeKey != (EpisodeKey{3, 2}) || rows[1].WatchedAt != "2025-01-03T00:00:00Z" || rows[2].Episode != 3 {
		t.Fatal(rows, err)
	}
	missing, err := s.Store.Unmatched(ctx, u, ProviderSimkl)
	if err != nil || len(missing) != 1 || missing[0].Key != "simkl:2779:s3e2" || missing[0].Reason == nil || *missing[0].Reason != "missing TMDB episode mapping" {
		t.Fatal(missing, err)
	}
	for _, op := range []string{"history_add", "history_remove"} {
		_, body := pushRequest(ProviderSimkl, op, []pushItem{{MediaID: id, TMDB: 36, EpisodeKey: rows[1].EpisodeKey}})
		if len(body.Shows) != 1 || !body.Shows[0].TMDBSeasons || body.Shows[0].Seasons[0].Episodes[0].Number != 2 {
			t.Fatal(op, body)
		}
	}
}

func TestSimklRegularShowFallback(t *testing.T) {
	shows := fixture(t, "simkl_unmapped_show")
	var calls atomic.Int32
	s, u := pullServer(t, "simkl", func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		switch r.URL.Path {
		case "/sync/activities":
			fmt.Fprint(w, `{"all":"same"}`)
		case "/sync/all-items/shows":
			fmt.Fprint(w, shows)
		case "/sync/all-items/anime":
			fmt.Fprint(w, strings.Replace(shows, `"shows"`, `"anime"`, 1))
		default:
			fmt.Fprint(w, "{}")
		}
	})
	ctx := t.Context()
	if _, _, err := s.SyncProvider(ctx, u, "simkl"); err != nil {
		t.Fatal(err)
	}
	rows, err := s.Store.ListWatched(ctx, u, "tmdb:serie:123")
	if err != nil || len(rows) != 2 || rows[0].EpisodeKey != (EpisodeKey{2, 4}) || rows[1].EpisodeKey != (EpisodeKey{2, 5}) {
		t.Fatal(rows, err)
	}
	if anime, err := s.Store.ListWatched(ctx, u, "tmdb:anime:123"); err != nil || len(anime) != 0 {
		t.Fatal(anime, err)
	}
	views, err := s.Views(ctx, u)
	if err != nil {
		t.Fatal(err)
	}
	var result pullResult
	for _, v := range views {
		if v.Provider == "simkl" {
			if err = json.Unmarshal(v.Sync.Result, &result); err != nil {
				t.Fatal(err)
			}
		}
	}
	if fmt.Sprint(result.Warnings) != "[2 bölüm SIMKL numarasıyla eşlendi]" || result.Unmatched != 2 {
		t.Fatal(result)
	}
	before := calls.Load()
	if _, _, err = s.SyncProvider(ctx, u, "simkl"); err != nil || calls.Load() != before+1 {
		t.Fatal(calls.Load(), before, err)
	}
}

func TestPullCountersExcludeExistingWatches(t *testing.T) {
	db, u := openIntegrationTestDB(t)
	s := NewStore(db)
	ctx := t.Context()
	list, _, err := s.EnsureDefaultLists(ctx, u)
	if err != nil {
		t.Fatal(err)
	}
	batch := pullBatch{}
	for _, kind := range []string{"movie", "serie"} {
		for n := 1; n <= 3; n++ {
			item := ListItem{MediaID: fmt.Sprintf("tmdb:%s:%d", kind, n), MediaType: kind, TMDBID: n}
			key := EpisodeKey{}
			if kind == "serie" {
				key = EpisodeKey{1, 1}
			}
			switch n {
			case 1:
				if err = s.UpsertWatched(ctx, u, item.MediaID, WatchedItem{key, "2023-01-01T00:00:00Z", WatchLocal}); err != nil {
					t.Fatal(err)
				}
			case 2:
				if err = s.Unwatch(ctx, u, item.MediaID, key); err != nil {
					t.Fatal(err)
				}
			}
			batch.add(&item, key, "2099-01-01T00:00:00Z", WatchTrakt)
		}
	}
	cfg := IntegrationConfig{UserID: u, Provider: ProviderTrakt}
	for _, expected := range []int{2, 0} {
		sum := SyncSummary{SyncedAt: time.Now()}
		if err = s.applyPull(ctx, cfg, list.ID, batch, []byte(`{"all":"1"}`), false, &sum); err != nil {
			t.Fatal(err)
		}
		var raw string
		if err = db.Get(&raw, "SELECT last_result_json FROM integration_sync_state"); err != nil {
			t.Fatal(err)
		}
		var result pullResult
		if err = json.Unmarshal([]byte(raw), &result); err != nil || result.Episodes != expected || result.Movies != expected || sum.Watched != 2*expected {
			t.Fatal(raw, err)
		}
	}
	var count int
	if err = db.Get(&count, "SELECT count(*) FROM watched_items WHERE deleted_at IS NULL AND (sources&2)!=0"); err != nil || count != 6 {
		t.Fatal(count, err)
	}
}
