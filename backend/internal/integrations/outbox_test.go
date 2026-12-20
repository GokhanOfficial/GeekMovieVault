package integrations

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/time/rate"
)

func queueMovie(t *testing.T, s *Service, u int) {
	t.Helper()
	if _, err := s.Store.UpsertProgress(t.Context(), ProgressItem{UserID: u, MediaID: "tmdb:movie:603", MediaType: "movie", PositionSeconds: 95, DurationSeconds: 100}); err != nil {
		t.Fatal(err)
	}
}
func runBatch(t *testing.T, s *Service) {
	t.Helper()
	ok, err := s.processOutbox(t.Context(), map[string]*rate.Limiter{"trakt": rate.NewLimiter(rate.Inf, 1), "simkl": rate.NewLimiter(rate.Inf, 1)})
	if err != nil || !ok {
		t.Fatalf("processed=%v err=%v", ok, err)
	}
}

func TestOutboxCoalescingRestart(t *testing.T) {
	for _, p := range []string{"trakt", "simkl"} {
		t.Run(p, func(t *testing.T) {
			var calls atomic.Int32
			s, u := pullServer(t, p, func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				var body pushPayload
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil || r.URL.Path != "/sync/history" || r.Method != "POST" || len(body.Shows) != 1 || len(body.Movies) != 1 {
					t.Errorf("%v %+v", err, body)
					return
				}
				show := body.Shows[0]
				if show.TMDBSeasons != (p == "simkl") || show.IDs["tmdb"] != 12 || len(show.Seasons) != 1 || show.Seasons[0].Number != 5 || len(show.Seasons[0].Episodes) != 2 || show.Seasons[0].Episodes[1].Number != 6 || show.Seasons[0].Episodes[0].WatchedAt == "" || body.Movies[0].WatchedAt == "" {
					t.Errorf("%+v", show)
				}
				fmt.Fprint(w, `{"not_found":{"movies":[{"ids":{"tmdb":603}}]}}`)
			})
			now := time.Now()
			s.Store.now = func() time.Time { return now }
			queueMovie(t, s, u)
			for _, n := range []int{5, 6} {
				if err := s.Store.UpsertWatched(t.Context(), u, "tmdb:anime:12", WatchedItem{EpisodeKey{5, n}, now.UTC().Format(time.RFC3339), WatchLocal}); err != nil {
					t.Fatal(err)
				}
			}
			if worked, err := s.processOutbox(t.Context(), pushLimits()); worked || err != nil {
				t.Fatal(worked, err)
			}
			restarted := NewService(s.Store.db)
			restarted.Trakt = s.Trakt
			restarted.Simkl = s.Simkl
			restarted.Store.now = func() time.Time { return now.Add(6 * time.Second) }
			runBatch(t, restarted)
			var count int
			if err := s.Store.db.Get(&count, "SELECT count(*) FROM sync_unmatched"); err != nil || count != 1 || calls.Load() != 1 {
				t.Fatal(count, err, calls.Load())
			}
			if c, err := s.Store.OutboxCounts(t.Context(), u, p); err != nil || c != (OutboxCounts{}) {
				t.Fatal(c, err)
			}
		})
	}
}

func TestOutboxLimits(t *testing.T) {
	now := time.Now()
	for _, l := range pushLimits() {
		if !l.AllowN(now, 1) || l.AllowN(now.Add(999*time.Millisecond), 1) || !l.AllowN(now.Add(time.Second), 1) {
			t.Fatal("expected 1 POST/s")
		}
	}
}

func TestOutboxRetries(t *testing.T) {
	for _, code := range []int{401, 409, 420, 429, 503} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			var calls, refresh atomic.Int32
			s, u := pullServer(t, "trakt", func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/oauth/token" {
					refresh.Add(1)
					fmt.Fprint(w, `{"access_token":"new","refresh_token":"rotated","expires_in":86400}`)
					return
				}
				calls.Add(1)
				if code == 401 && r.Header.Get("Authorization") == "Bearer new" {
					fmt.Fprint(w, "{}")
					return
				}
				w.Header().Set("Retry-After", "82")
				w.WriteHeader(code)
			})
			ctx := t.Context()
			if _, err := s.Store.SaveIntegration(ctx, u, "trakt", IntegrationSaveInput{APISecret: "secret", RefreshToken: "refresh"}); err != nil {
				t.Fatal(err)
			}
			now := time.Now().UTC()
			s.Store.now = func() time.Time { return now }
			queueMovie(t, s, u)
			now = now.Add(6 * time.Second)
			attempts := 1
			if code == 503 {
				attempts = 10
			}
			for n := 1; n <= attempts; n++ {
				runBatch(t, s)
				if code == 503 || code == 429 {
					var due string
					delay := min(time.Hour, 30*time.Second<<(n-1))
					if code == 429 {
						delay = 82 * time.Second
					}
					now = now.Add(delay)
					if err := s.Store.db.Get(&due, "SELECT next_attempt_at FROM sync_outbox"); err != nil || due != now.Format(queueTime) {
						t.Fatal(n, due, now, err)
					}
				}
			}
			c, err := s.Store.OutboxCounts(ctx, u, "trakt")
			if err != nil {
				t.Fatal(err)
			}
			switch code {
			case 420, 503:
				if c.Dead != 1 || calls.Load() != int32(attempts) {
					t.Fatal(c, calls.Load())
				}
				if _, err = s.Store.RetryDead(ctx, u, "trakt"); err != nil {
					t.Fatal(err)
				}
				var n int
				if err = s.Store.db.Get(&n, "SELECT attempts FROM sync_outbox WHERE state='pending'"); err != nil || n != 0 {
					t.Fatal(n, err)
				}
			case 429:
				var retries int
				if err = s.Store.db.Get(&retries, "SELECT attempts FROM sync_outbox"); err != nil || retries != 0 {
					t.Fatal(retries, err)
				}
				if c.Pending != 1 {
					t.Fatal(c)
				}
			default:
				if c != (OutboxCounts{}) || code == 401 && (calls.Load() != 2 || refresh.Load() != 1) {
					t.Fatal(c, calls.Load(), refresh.Load())
				}
			}
		})
	}
}

func TestOutboxImportAndUnmark(t *testing.T) {
	ctx := t.Context()
	db, u := openIntegrationTestDB(t)
	s := NewStore(db)
	for _, p := range []string{"trakt", "simkl", "mdblist"} {
		if _, err := s.SaveIntegration(ctx, u, p, IntegrationSaveInput{APIKey: "id", AccessToken: "access"}); err != nil {
			t.Fatal(err)
		}
	}
	list, _, err := s.EnsureDefaultLists(ctx, u)
	if err != nil {
		t.Fatal(err)
	}
	i := ListItem{MediaID: "tmdb:movie:603", MediaType: "movie"}
	if err = s.UpsertListItem(WithWatchImport(ctx, "trakt"), list.ID, i); err != nil {
		t.Fatal(err)
	}
	if err = s.Unwatch(ctx, u, i.MediaID, EpisodeKey{}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.RemoveListItem(ctx, list.ID, i.MediaID); err != nil {
		t.Fatal(err)
	}
	if err = s.UpsertListItem(ctx, list.ID, i); err != nil {
		t.Fatal(err)
	}
	if err = s.UpsertListItem(ctx, list.ID, i); err != nil {
		t.Fatal(err)
	}
	var ops []string
	if err = db.Select(&ops, "SELECT op FROM sync_outbox ORDER BY provider,id"); err != nil || fmt.Sprint(ops) != "[history_remove watchlist_remove watchlist_add history_remove watchlist_remove watchlist_add]" {
		t.Fatal(ops, err)
	}
	for _, op := range []string{"watchlist_add", "watchlist_remove", "history_remove"} {
		path, b := pushRequest("simkl", op, []pushItem{{MediaID: i.MediaID, TMDB: 603}})
		if op == "watchlist_add" && (path != "/sync/add-to-list" || b.Movies[0].To != "plantowatch") || op != "watchlist_add" && (path != "/sync/history/remove" || b.Movies[0].To != "") {
			t.Fatal(op, path, b)
		}
	}
	if err = s.DeleteIntegration(ctx, u, "trakt"); err != nil {
		t.Fatal(err)
	}
	if c, err := s.OutboxCounts(ctx, u, "trakt"); err != nil || c != (OutboxCounts{}) {
		t.Fatal(c, err)
	}
}

func TestOutboxInitialMergeOnce(t *testing.T) {
	s, u := pullServer(t, "trakt", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Pagination-Page-Count", "1")
		switch r.URL.Path {
		case "/oauth/device/token":
			fmt.Fprint(w, `{"access_token":"access","refresh_token":"refresh"}`)
		case "/sync/last_activities":
			fmt.Fprint(w, `{"all":"1"}`)
		case "/users/settings":
			fmt.Fprint(w, "{}")
		case "/sync/watched/movies", "/sync/watchlist":
			w.Header().Set("X-Pagination-Item-Count", "1")
			fmt.Fprint(w, `[{"type":"movie","movie":{"ids":{"tmdb":1},"title":"Both"},"last_watched_at":"2020-01-01T00:00:00Z"}]`)
		default:
			fmt.Fprint(w, "[]")
		}
	})
	ctx := t.Context()
	if err := s.Store.DeleteIntegration(ctx, u, "trakt"); err != nil {
		t.Fatal(err)
	}
	list, _, err := s.Store.EnsureDefaultLists(ctx, u)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"tmdb:movie:1", "tmdb:movie:2"} {
		if err = s.Store.UpsertListItem(ctx, list.ID, ListItem{MediaID: id, MediaType: "movie"}); err != nil {
			t.Fatal(err)
		}
		if err = s.Store.UpsertWatched(ctx, u, id, WatchedItem{EpisodeKey{}, "2021-01-01T00:00:00Z", WatchLocal}); err != nil {
			t.Fatal(err)
		}
	}
	s.SyncBase = ctx
	if _, _, err = s.PollDeviceAuth(ctx, u, "trakt", "code", "id", "secret"); err != nil {
		t.Fatal(err)
	}
	for limit := time.Now().Add(4 * time.Second); ; {
		c, err := s.Store.OutboxCounts(ctx, u, "trakt")
		if c.Pending > 0 {
			break
		}
		if err != nil || time.Now().After(limit) {
			t.Fatal(err, c)
		}
		time.Sleep(time.Millisecond * 10)
	}
	if _, _, err = s.SyncProvider(ctx, u, "trakt"); err != nil {
		t.Fatal(err)
	}
	var data []string
	if err = s.Store.db.Select(&data, "SELECT payload_json FROM sync_outbox"); err != nil || len(data) != 2 {
		t.Fatal(data, err)
	}
	for _, raw := range data {
		var items []pushItem
		if err = json.Unmarshal([]byte(raw), &items); err != nil || len(items) != 1 || items[0].TMDB != 2 {
			t.Fatal(data, err)
		}
	}
	var pushed int
	if err = s.Store.db.Get(&pushed, "SELECT json_extract(last_result_json,'$.pushed') FROM integration_sync_state"); err != nil || pushed != 2 {
		t.Fatal(pushed, err)
	}
}

func TestOutboxAtomicRollbackAndOrder(t *testing.T) {
	var calls atomic.Int32
	s, u := pullServer(t, "trakt", func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		if n == 2 && r.URL.Path != "/sync/history/remove" || n != 2 && r.URL.Path != "/sync/history" {
			t.Errorf("request %d %s", n, r.URL.Path)
		}
		fmt.Fprint(w, "{}")
	})
	db, ctx := s.Store.db, t.Context()
	if _, err := db.Exec(`CREATE TRIGGER reject_outbox BEFORE INSERT ON sync_outbox BEGIN SELECT RAISE(ABORT,'outbox failure'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Store.UpsertProgress(ctx, ProgressItem{UserID: u, MediaID: "tmdb:movie:603", MediaType: "movie", Completed: true, PositionSeconds: 98, DurationSeconds: 100}); err == nil {
		t.Fatal("expected queue failure")
	}
	var n int
	if err := db.Get(&n, `SELECT (SELECT count(*) FROM watched_items)+(SELECT count(*) FROM watch_progress)+(SELECT count(*) FROM user_list_items)`); err != nil || n != 0 {
		t.Fatal(n, err)
	}
	if _, err := db.Exec("DROP TRIGGER reject_outbox"); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	s.Store.now = func() time.Time { return now }
	queueMovie(t, s, u)
	if err := s.Store.Unwatch(ctx, u, "tmdb:movie:603", EpisodeKey{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Store.UpsertProgress(ctx, ProgressItem{UserID: u, MediaID: "tmdb:movie:603", MediaType: "movie", PositionSeconds: 10, DurationSeconds: 100}); err != nil {
		t.Fatal(err)
	}
	queueMovie(t, s, u)
	now = now.Add(6 * time.Second)
	key := pullAccount{db, u, "trakt"}
	initialPulls.Store(key, true)
	runBatch(t, s)
	initialPulls.Delete(key)
	if calls.Load() != 0 {
		t.Fatal("early push during bootstrap")
	}
	now = now.Add(6 * time.Second)
	for range 3 {
		runBatch(t, s)
	}
	if calls.Load() != 3 {
		t.Fatal(calls.Load())
	}
}

func TestSimklWatchlistRemovalGuard(t *testing.T) {
	for _, state := range []string{"never", "live", "tombstone", "watching", "completed", "after enqueue"} {
		t.Run(state, func(t *testing.T) {
			var posts atomic.Int32
			s, u := pullServer(t, "simkl", func(w http.ResponseWriter, r *http.Request) {
				posts.Add(1)
				var body pushPayload
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil || r.URL.Path != "/sync/history/remove" || len(body.Shows) != 1 || body.Shows[0].IDs["tmdb"] != 12 || len(body.Shows[0].Seasons) != 0 {
					t.Errorf("%v %+v", err, body)
				}
				fmt.Fprint(w, "{}")
			})
			ctx := t.Context()
			now := time.Now()
			s.Store.now = func() time.Time { return now }
			db := s.Store.db
			list, _, err := s.Store.EnsureDefaultLists(ctx, u)
			if err != nil {
				t.Fatal(err)
			}
			db.MustExec("INSERT INTO integration_sync_state(user_id,provider,last_full_sync_at) VALUES(?,'simkl','2026')", u)
			i := ListItem{MediaID: "tmdb:serie:12", MediaType: "serie", Title: "The Expanse"}
			addHistory := func() {
				if err = s.Store.UpsertWatched(ctx, u, i.MediaID, WatchedItem{EpisodeKey{1, 1}, "2021-01-01T00:00:00Z", WatchSimkl}); err != nil {
					t.Fatal(err)
				}
			}
			switch state {
			case "live", "tombstone":
				addHistory()
				if state == "tombstone" {
					db.MustExec("UPDATE watched_items SET deleted_at='2024'")
				} else {
					db.MustExec("UPDATE watched_items SET sources=1")
				}
			case "watching", "completed":
				b := pullBatch{changes: map[remoteKey]*ListItem{}}
				m := &pullMedia{Title: "Show"}
				m.IDs.TMDB = 12
				m.IDs.Simkl = 123
				b.simklEntry(pullEntry{Show: m, Status: state}, "shows", "", false, 0)
				if err = s.Store.applyPull(ctx, IntegrationConfig{UserID: u, Provider: "simkl"}, list.ID, b, json.RawMessage(`{"all":"1"}`), false, &SyncSummary{SyncedAt: now}); err != nil {
					t.Fatal(err)
				}
			}
			if err = s.Store.UpsertListItem(WithWatchImport(ctx, "simkl"), list.ID, i); err != nil {
				t.Fatal(err)
			}
			if _, err = s.Store.RemoveListItem(ctx, list.ID, i.MediaID); err != nil {
				t.Fatal(err)
			}
			if state == "after enqueue" {
				addHistory()
			}
			now = now.Add(6 * time.Second)
			if _, err = s.processOutbox(ctx, pushLimits()); err != nil {
				t.Fatal(err)
			}
			if state == "never" {
				if posts.Load() != 1 {
					t.Fatal(posts.Load())
				}
			} else {
				var reason string
				if err = db.Get(&reason, "SELECT reason FROM sync_unmatched WHERE provider='simkl' AND title='The Expanse'"); err != nil || reason != simklRemovalReason || posts.Load() != 0 {
					t.Fatal(reason, err, posts.Load())
				}
			}
		})
	}
}

func TestShowUnmarkPostsEpisodes(t *testing.T) {
	for _, p := range []string{"trakt", "simkl"} {
		t.Run(p, func(t *testing.T) {
			s, u := pullServer(t, p, func(w http.ResponseWriter, r *http.Request) {
				var b pushPayload
				if err := json.NewDecoder(r.Body).Decode(&b); err != nil || r.URL.Path != "/sync/history/remove" || len(b.Shows) != 1 || len(b.Shows[0].Seasons) != 2 || len(b.Shows[0].Seasons[0].Episodes) != 2 || len(b.Shows[0].Seasons[1].Episodes) != 1 {
					t.Errorf("%+v %v", b, err)
				}
				fmt.Fprint(w, "{}")
			})
			now := time.Now()
			s.Store.now = func() time.Time { return now }
			keys := []EpisodeKey{{1, 1}, {1, 2}, {2, 1}}
			if _, err := s.Store.ChangeWatched(t.Context(), u, ListItem{MediaID: "tmdb:serie:12", MediaType: "serie"}, keys, keys, "unmark"); err != nil {
				t.Fatal(err)
			}
			now = now.Add(6 * time.Second)
			runBatch(t, s)
		})
	}
}

func TestOutboxReconnectAndManualMerge(t *testing.T) {
	ctx := t.Context()
	s, u := pullServer(t, "trakt", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Pagination-Page-Count", "1")
		switch r.URL.Path {
		case "/sync/last_activities":
			fmt.Fprint(w, `{"all":"1"}`)
		case "/users/settings":
			fmt.Fprint(w, "{}")
		default:
			fmt.Fprint(w, "[]")
		}
	})
	db := s.Store.db
	queueMovie(t, s, u)
	if err := s.Store.UpsertWatched(ctx, u, "tmdb:movie:603", WatchedItem{EpisodeKey{}, "2021-01-01T00:00:00Z", WatchTrakt}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.SyncProvider(ctx, u, "trakt"); err != nil {
		t.Fatal(err)
	}
	if err := s.Store.DeleteIntegration(ctx, u, "trakt"); err != nil {
		t.Fatal(err)
	}
	var ok bool
	if err := db.Get(&ok, `SELECT (SELECT sources FROM watched_items)=1 AND NOT EXISTS(SELECT 1 FROM sync_outbox) AND NOT EXISTS(SELECT 1 FROM integration_sync_state)`); err != nil || !ok {
		t.Fatal(ok, err)
	}
	if _, err := s.Store.SaveIntegration(ctx, u, "trakt", IntegrationSaveInput{APIKey: "id", AccessToken: "new"}); err != nil {
		t.Fatal(err)
	}
	// An old dead letter must not suppress the new initial merge.
	db.MustExec(`INSERT INTO sync_outbox(user_id,provider,op,payload_json,next_attempt_at,created_at,state)
 VALUES(?,'trakt','history_add','[{"media_id":"tmdb:movie:603","tmdb_id":603}]','2026','2026','dead')`, u)
	if _, _, err := s.SyncProvider(ctx, u, "trakt"); err != nil {
		t.Fatal(err)
	}
	if err := db.Get(&ok, `SELECT count(*)=1 FROM sync_outbox WHERE state='pending' AND op='history_add' AND json_extract(payload_json,'$[0].tmdb_id')=603`); err != nil || !ok {
		t.Fatal(ok, err)
	}
}

func TestInitialMergeIncludesDisconnectedAndOtherProviderHistory(t *testing.T) {
	s, u := pullServer(t, "trakt", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Pagination-Page-Count", "1")
		switch r.URL.Path {
		case "/sync/last_activities":
			fmt.Fprint(w, `{"all":"same"}`)
		case "/users/settings":
			fmt.Fprint(w, "{}")
		default:
			fmt.Fprint(w, "[]")
		}
	})
	ctx := t.Context()
	const stamp = "2021-01-01T00:00:00Z"
	for id, source := range map[string]int{"tmdb:movie:1": WatchTrakt, "tmdb:movie:2": WatchSimkl, "tmdb:movie:3": WatchTrakt} {
		if err := s.Store.UpsertWatched(ctx, u, id, WatchedItem{EpisodeKey{}, stamp, source}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Store.DeleteIntegration(ctx, u, "trakt"); err != nil {
		t.Fatal(err)
	}
	if err := s.Store.Unwatch(ctx, u, "tmdb:movie:3", EpisodeKey{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Store.SaveIntegration(ctx, u, "trakt", IntegrationSaveInput{APIKey: "id", AccessToken: "new"}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, _, err := s.SyncProvider(ctx, u, "trakt"); err != nil {
			t.Fatal(err)
		}
	}
	var ids []int
	if err := s.Store.db.Select(&ids, `SELECT json_extract(value,'$.tmdb_id') FROM sync_outbox,json_each(payload_json) WHERE op='history_add' ORDER BY 1`); err != nil || fmt.Sprint(ids) != "[1 2]" {
		t.Fatal(ids, err)
	}
}

func TestOutboxSleepsUntilCommittedRetry(t *testing.T) {
	sent := make(chan struct{}, 1)
	s, u := pullServer(t, "trakt", func(w http.ResponseWriter, r *http.Request) { sent <- struct{}{}; fmt.Fprint(w, "{}") })
	queueMovie(t, s, u)
	if _, err := s.Store.db.Exec("UPDATE sync_outbox SET state='dead'"); err != nil {
		t.Fatal(err)
	}
	var reads atomic.Int32
	s.Store.now = func() time.Time { reads.Add(1); return time.Now() }
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); s.RunOutbox(ctx) }()
	defer func() { cancel(); <-done }()
	time.Sleep(100 * time.Millisecond)
	before := reads.Load()
	time.Sleep(1100 * time.Millisecond)
	if reads.Load() != before {
		t.Error("outbox polls every second while idle")
	}
	if n, err := s.Store.RetryDead(ctx, u, "trakt"); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	select {
	case <-sent:
	case <-time.After(time.Second):
		t.Fatal("retry did not wake outbox")
	}
}
