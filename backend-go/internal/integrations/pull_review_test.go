package integrations

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"geekmovievault/internal/catalog"
)

func TestTraktShowsProgressPages(t *testing.T) {
	var calls atomic.Int32
	s, u := pullServer(t, ProviderTrakt, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/sync/last_activities":
			fmt.Fprint(w, `{"all":"1"}`)
		case "/sync/watched/shows":
			q := r.URL.Query()
			page, _ := strconv.Atoi(q.Get("page"))
			limit, _ := strconv.Atoi(q.Get("limit"))
			if page != int(calls.Add(1)) || limit != 100 || q.Get("extended") != "progress" {
				t.Error(r.URL)
				w.WriteHeader(400)
				return
			}
			w.Header().Set("X-Pagination-Page-Count", "3")
			w.Header().Set("X-Pagination-Item-Count", "205")
			fmt.Fprint(w, "[")
			for i := 0; i < limit; i++ {
				n := (page-1)*limit + i + 1
				if n > 205 {
					break
				}
				if i > 0 {
					fmt.Fprint(w, ",")
				}
				fmt.Fprintf(w, `{"show":{"ids":{"tmdb":%d}},"seasons":[{"number":1,"episodes":[{"number":1,"last_watched_at":"1988-01-01T00:00:00Z"}]}]}`, n)
			}
			fmt.Fprint(w, "]")
		case "/users/settings":
			fmt.Fprint(w, "{}")
		default:
			fmt.Fprint(w, "[]")
		}
	})
	if _, sum, err := s.SyncProvider(t.Context(), u, ProviderTrakt); err != nil || sum.Watched != 205 || calls.Load() != 3 {
		t.Fatal(sum, err, calls.Load())
	}
	var count int
	if err := s.Store.db.Get(&count, `SELECT COUNT(*) FROM watched_items WHERE watched_at='1988-01-01T00:00:00Z'`); err != nil || count != 205 {
		t.Fatal(count, err)
	}
}

func TestWatchlistDeletionProof(t *testing.T) {
	for _, mode := range []string{"missing", "failure", "mismatch"} {
		t.Run(mode, func(t *testing.T) {
			var stage atomic.Int32
			s, u := pullServer(t, ProviderTrakt, func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/sync/last_activities":
					fmt.Fprintf(w, `{"all":"%d","watchlist":{"updated_at":"%d"}}`, stage.Load(), stage.Load())
				case "/sync/watchlist":
					w.Header().Set("X-Pagination-Page-Count", "1")
					if stage.Load() == 0 {
						w.Header().Set("X-Pagination-Item-Count", "1")
						fmt.Fprint(w, `[{"movie":{"ids":{"tmdb":1}}}]`)
						return
					}
					if mode == "failure" {
						w.Header().Set("X-Pagination-Page-Count", "2")
						if r.URL.Query().Get("page") == "2" {
							w.WriteHeader(503)
							return
						}
					}
					if mode == "mismatch" {
						w.Header().Set("X-Pagination-Item-Count", "50")
					}
					fmt.Fprint(w, `[{"movie":{"ids":{"tmdb":2}}}]`)
				case "/users/settings":
					fmt.Fprint(w, "{}")
				default:
					fmt.Fprint(w, "[]")
				}
			})
			now := time.Now().UTC()
			s.Store.now = func() time.Time { return now }
			ctx := t.Context()
			if _, _, err := s.SyncProvider(ctx, u, ProviderTrakt); err != nil {
				t.Fatal(err)
			}
			now = now.Add(2 * time.Hour)
			stage.Store(1)
			_, _, err := s.SyncProvider(ctx, u, ProviderTrakt)
			if (err != nil) != (mode == "failure") {
				t.Fatal(err)
			}
			// Success: Trakt cadence 1h. Failure: failedRetryGap backs off 1h too.
			want := 3600
			if _, retry, err := s.Kick(ctx, u, ProviderTrakt, Scheduled); err != nil || retry != want {
				t.Fatal("warning cadence", retry, err)
			}
			for i := 1; i <= 2; i++ {
				if in, _, _, err := s.Store.GetMediaListMembership(ctx, u, fmt.Sprintf("tmdb:movie:%d", i)); err != nil || !in {
					t.Fatal(i, in, err)
				}
			}
			var result string
			if err = s.Store.db.Get(&result, `SELECT last_result_json FROM integration_sync_state`); err != nil || !strings.Contains(result, "warning") {
				t.Fatal(result, err)
			}
		})
	}
}

func TestSyncCallerCancellation(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	s, u := pullServer(t, ProviderTrakt, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/sync/last_activities":
			if calls.Add(1) == 1 {
				close(entered)
				select {
				case <-r.Context().Done():
					return
				case <-release:
				}
			}
			fmt.Fprint(w, `{"all":"1"}`)
		case "/users/settings":
			fmt.Fprint(w, "{}")
		default:
			fmt.Fprint(w, "[]")
		}
	})
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { _, _, err := s.SyncProvider(ctx, u, ProviderTrakt); done <- err }()
	<-entered
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
	waiter, stop := context.WithTimeout(t.Context(), 30*time.Millisecond)
	defer stop()
	_, _, err := s.SyncProvider(waiter, u, ProviderTrakt)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Error(err)
	}
	time.AfterFunc(50*time.Millisecond, func() { close(release) })
	if _, _, err = s.SyncProvider(t.Context(), u, ProviderTrakt); err != nil || calls.Load() != 1 {
		t.Fatal(err, calls.Load())
	}
}

func TestRateLimitedPull(t *testing.T) {
	var calls atomic.Int32
	s, u := pullServer(t, ProviderSimkl, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Retry-After", "90")
		w.Header().Set("X-RateLimit-Reset", "1893456000")
		w.WriteHeader(429)
	})
	status, _, err := s.SyncProvider(t.Context(), u, ProviderSimkl)
	if err == nil || !strings.Contains(status.LastError, "rate limited, retry after 90s") || calls.Load() != 1 {
		t.Fatal(status.LastError, err)
	}
	var reset string
	if err = s.Store.db.Get(&reset, "SELECT quota_reset_at FROM integration_sync_state"); err != nil || reset != "2030-01-01T00:00:00Z" {
		t.Fatal(reset, err)
	}
}

func TestHistoryChunks(t *testing.T) {
	db, u := openIntegrationTestDB(t)
	s := NewStore(db)
	b := pullBatch{}
	item := ListItem{MediaID: "tmdb:serie:42", MediaType: "serie"}
	for n := 1; n <= 20000; n++ {
		b.add(&item, EpisodeKey{1, n}, "2022-01-01T00:00:00Z", WatchTrakt)
	}
	db.MustExec(`CREATE TRIGGER stop_batch BEFORE INSERT ON watched_items WHEN NEW.episode=1501 BEGIN SELECT RAISE(ABORT,'stop'); END;`)
	cfg := IntegrationConfig{UserID: u, Provider: ProviderTrakt}
	run := func() (int, error) {
		sum := SyncSummary{SyncedAt: time.Now()}
		err := s.applyPull(t.Context(), cfg, 1, b, []byte(`{"all":"1"}`), true, &sum)
		return sum.Watched, err
	}
	if _, err := run(); err == nil {
		t.Fatal("expected second chunk failure")
	}
	var n int
	if err := db.Get(&n, "SELECT COUNT(*) FROM watched_items"); err != nil || n != 1000 {
		t.Fatal(n, err)
	}
	if err := db.Get(&n, "SELECT COUNT(*) FROM integration_sync_state WHERE activities_json IS NOT NULL"); err != nil || n != 0 {
		t.Fatal(n, err)
	}
	db.MustExec("DROP TRIGGER stop_batch")
	for _, want := range []int{19000, 0} {
		if got, err := run(); err != nil || got != want {
			t.Fatal(got, err)
		}
	}
}

func TestSyncShutdownAndGlobalLimit(t *testing.T) {
	base, cancel := context.WithCancel(t.Context())
	entered := make(chan struct{}, 3)
	done := make(chan error, 3)
	for range 3 {
		s, u := pullServer(t, ProviderTrakt, func(w http.ResponseWriter, r *http.Request) {
			entered <- struct{}{}
			select {
			case <-r.Context().Done():
			case <-base.Done():
			}
		})
		s.SyncBase = base
		go func() { _, _, err := s.SyncProvider(t.Context(), u, ProviderTrakt); done <- err }()
	}
	defer cancel()
	for range 2 {
		select {
		case <-entered:
		case <-time.After(5 * time.Second):
			t.Fatal("sync did not start")
		}
	}
	select {
	case <-entered:
		t.Error("more than two pulls")
	case <-time.After(50 * time.Millisecond):
	}
	cancel()
	for range 3 {
		select {
		case err := <-done:
			if err == nil {
				t.Error("expected shutdown")
			}
		case <-time.After(5 * time.Second):
			t.Fatal("sync outlived shutdown")
		}
	}
}

func TestSimklIncompleteIDs(t *testing.T) {
	var phase atomic.Int32
	s, u := pullServer(t, ProviderSimkl, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/sync/activities":
			fmt.Fprintf(w, `{"all":"%d","movies":{"removed_from_list":"%d"}}`, phase.Load(), phase.Load())
		case "/sync/all-items/movies":
			if phase.Load() == 0 {
				fmt.Fprint(w, `{"movies":[{"status":"plantowatch","movie":{"ids":{"simkl":1,"tmdb":1}}}]}`)
			} else {
				fmt.Fprint(w, `{"movies":[{"movie":{"ids":{}}}]}`)
			}
		default:
			fmt.Fprint(w, "{}")
		}
	})
	for n := range 2 {
		phase.Store(int32(n))
		if _, _, err := s.SyncProvider(t.Context(), u, ProviderSimkl); err != nil {
			t.Fatal(err)
		}
	}
	if in, _, _, err := s.Store.GetMediaListMembership(t.Context(), u, "tmdb:movie:1"); err != nil || !in {
		t.Fatal(in, err)
	}
	var summary string
	if err := s.Store.db.Get(&summary, "SELECT last_result_json FROM integration_sync_state"); err != nil || !strings.Contains(summary, "warnings") {
		t.Fatal(summary, err)
	}
}

func TestTraktFullPageThenEmpty(t *testing.T) {
	var phase atomic.Int32
	s, u := pullServer(t, ProviderTrakt, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/sync/last_activities":
			fmt.Fprintf(w, `{"all":"%d","watchlist":{"updated_at":"%d"}}`, phase.Load(), phase.Load())
		case "/sync/watchlist":
			if r.URL.Query().Get("page") != "1" {
				fmt.Fprint(w, "[]")
				return
			}
			if phase.Load() == 0 {
				fmt.Fprint(w, `[{"movie":{"ids":{"tmdb":999}}}]`)
				return
			}
			fmt.Fprint(w, "[")
			for n := 1; n <= 100; n++ {
				if n > 1 {
					fmt.Fprint(w, ",")
				}
				fmt.Fprintf(w, `{"movie":{"ids":{"tmdb":%d}}}`, n)
			}
			fmt.Fprint(w, "]")
		case "/users/settings":
			fmt.Fprint(w, "{}")
		default:
			fmt.Fprint(w, "[]")
		}
	})
	for n := range 2 {
		phase.Store(int32(n))
		if _, _, err := s.SyncProvider(t.Context(), u, ProviderTrakt); err != nil {
			t.Fatal(err)
		}
	}
	if in, _, _, err := s.Store.GetMediaListMembership(t.Context(), u, "tmdb:movie:999"); err != nil || in {
		t.Fatal(in, err)
	}
}

func TestProviderSpecificUnknownDate(t *testing.T) {
	db, u := openIntegrationTestDB(t)
	s := NewStore(db)
	ctx := t.Context()
	const id = "tmdb:serie:77"
	const early = "1970-01-01T00:00:01Z"
	for _, w := range []WatchedItem{
		{EpisodeKey{1, 1}, early, WatchTrakt},
		{EpisodeKey{1, 1}, "2021-01-01T00:00:00Z", WatchSimkl},
		{EpisodeKey{1, 3}, "1987-01-01T00:00:00Z", WatchSimkl},
	} {
		if err := s.UpsertWatched(ctx, u, id, w); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := s.ListWatched(ctx, u, id)
	if err != nil || len(rows) != 2 || rows[0].WatchedAt != early || rows[1].WatchedAt != early {
		t.Fatal(rows, err)
	}
	seasons := []catalog.Season{{Number: 1, Episodes: []catalog.Episode{{Number: 1, AirDate: "1965-01-01"}, {Number: 2, AirDate: "1965-01-02"}, {Number: 3, AirDate: "1965-01-03"}}}}
	if got := ResolveNextUp(seasons, rows, nil, true, time.Now()); got.Episode != 2 {
		t.Fatal(got)
	}
}

func TestSharedWatchlistRemoval(t *testing.T) {
	s, u := pullServer(t, "trakt", func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/sync/last_activities":
			fmt.Fprint(w, `{"all":"1"}`)
		case "/users/settings":
			fmt.Fprint(w, "{}")
		default:
			w.Header().Set("X-Pagination-Page-Count", "1")
			w.Header().Set("X-Pagination-Item-Count", "0")
			fmt.Fprint(w, "[]")
		}
	})
	ctx := t.Context()
	if _, err := s.Store.SaveIntegration(ctx, u, "simkl", IntegrationSaveInput{APIKey: "id", AccessToken: "access"}); err != nil {
		t.Fatal(err)
	}
	list, _, err := s.Store.EnsureDefaultLists(ctx, u)
	if err != nil {
		t.Fatal(err)
	}
	const id = "tmdb:movie:1"
	if err = s.Store.UpsertListItem(WithWatchImport(ctx, "trakt"), list.ID, ListItem{MediaID: id, MediaType: "movie"}); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"trakt", "simkl"} {
		s.Store.db.MustExec("INSERT INTO sync_watchlist VALUES(?,?,'watchlist','1',?)", u, p, id)
	}
	if _, _, err = s.SyncProvider(ctx, u, "trakt"); err != nil {
		t.Fatal(err)
	}
	var mirrors int
	if err = s.Store.db.Get(&mirrors, "SELECT count(*) FROM sync_watchlist WHERE provider='trakt'"); err != nil || mirrors != 0 {
		t.Fatal(mirrors, err)
	}
	if in, _, _, err := s.Store.GetMediaListMembership(ctx, u, id); err != nil || !in {
		t.Fatal("SIMKL still holds title", err)
	}
}

func TestSoleProviderWatchlistRemoval(t *testing.T) {
	s, u := pullServer(t, "trakt", func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/sync/last_activities":
			fmt.Fprint(w, `{"all":"1"}`)
		case "/users/settings":
			fmt.Fprint(w, "{}")
		default:
			w.Header().Set("X-Pagination-Page-Count", "1")
			w.Header().Set("X-Pagination-Item-Count", "0")
			fmt.Fprint(w, "[]")
		}
	})
	ctx := t.Context()
	list, _, err := s.Store.EnsureDefaultLists(ctx, u)
	if err != nil {
		t.Fatal(err)
	}
	const id = "tmdb:movie:1"
	if err = s.Store.UpsertListItem(WithWatchImport(ctx, "trakt"), list.ID, ListItem{MediaID: id, MediaType: "movie"}); err != nil {
		t.Fatal(err)
	}
	s.Store.db.MustExec("INSERT INTO sync_watchlist VALUES(?,?,'watchlist','1',?)", u, "trakt", id)
	if _, _, err = s.SyncProvider(ctx, u, "trakt"); err != nil {
		t.Fatal(err)
	}
	if in, _, _, err := s.Store.GetMediaListMembership(ctx, u, id); err != nil || in {
		t.Fatal("local row should be deleted", in, err)
	}
}
