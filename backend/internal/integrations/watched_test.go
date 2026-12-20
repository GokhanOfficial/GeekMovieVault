package integrations

import (
	"testing"
	"time"

	"geekmovievault/internal/catalog"
)

func TestNextUp(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	seasons := []catalog.Season{{Number: 0, Episodes: []catalog.Episode{{Number: 1, AirDate: "2020-01-01"}}}, {Number: 5}}
	for i := 1; i <= 6; i++ {
		seasons[1].Episodes = append(seasons[1].Episodes, catalog.Episode{Number: i, AirDate: "2020-01-01"})
	}
	seasons[1].Episodes = append(seasons[1].Episodes, catalog.Episode{Number: 7}, catalog.Episode{Number: 8, AirDate: "2027-01-01"})
	w := func(e int, date string) WatchedItem {
		return WatchedItem{EpisodeKey: EpisodeKey{5, e}, WatchedAt: date}
	}
	const early = "2022-01-01T00:00:00Z"
	const late = "2024-01-01T00:00:00Z"
	const unknown = "1970-01-01T00:00:01Z"
	for _, tc := range []struct {
		name     string
		watched  []WatchedItem
		progress []ProgressItem
		ended    bool
		reason   string
		ep       int
	}{
		{"start", nil, nil, false, "start", 1},
		{"expanse", []WatchedItem{w(5, early)}, nil, false, "next", 6},
		{"nonlinear", []WatchedItem{w(1, early), w(5, early), w(2, late)}, nil, false, "next", 3},
		{"rewatch", []WatchedItem{w(1, early), w(2, early), w(3, early), w(5, late)}, []ProgressItem{{Season: 5, Episode: 2, Completed: true, UpdatedAt: now}}, false, "next", 4},
		{"ties", []WatchedItem{w(5, early), w(2, early)}, nil, false, "next", 6},
		{"unknown", []WatchedItem{w(5, unknown), w(2, unknown)}, nil, false, "next", 6},
		{"special", []WatchedItem{{EpisodeKey: EpisodeKey{0, 1}, WatchedAt: late}}, []ProgressItem{{Episode: 1, PositionSeconds: 10}}, false, "start", 1},
		{"future", []WatchedItem{w(6, late)}, nil, false, "upcoming", 8},
		{"ended", []WatchedItem{w(6, late)}, nil, true, "completed", 0},
		{"resume", []WatchedItem{w(5, early)}, []ProgressItem{{Season: 5, Episode: 1, PositionSeconds: 10}, {Season: 5, Episode: 3, PositionSeconds: 6, UpdatedAt: now}, {Season: 5, Episode: 5, PositionSeconds: 9, UpdatedAt: now}}, false, "resume", 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := ResolveNextUp(seasons, tc.watched, tc.progress, tc.ended, now)
			if got.Reason != tc.reason || got.Episode != tc.ep || tc.ep > 0 && got.Season != 5 || tc.reason == "upcoming" && got.AirDate != "2027-01-01" {
				t.Fatal(got)
			}
		})
	}
}

func TestWatchedUnionAndDeletion(t *testing.T) {
	db, u := openIntegrationTestDB(t)
	s := NewStore(db)
	ctx := t.Context()
	const id = "tmdb:serie:1"
	key := EpisodeKey{1, 1}
	apply := func(at string, source int) {
		t.Helper()
		if err := s.UpsertWatched(ctx, u, id, WatchedItem{EpisodeKey: key, WatchedAt: at, Sources: source}); err != nil {
			t.Fatal(err)
		}
	}
	check := func(date string, bits int) {
		t.Helper()
		rows, err := s.ListWatched(ctx, u, id)
		if err != nil {
			t.Fatal(err)
		}
		if date == "" {
			if len(rows) != 0 {
				t.Fatal(rows)
			}
			return
		}
		if len(rows) != 1 || rows[0].WatchedAt != date || rows[0].Sources != bits {
			t.Fatal(rows)
		}
	}
	apply("1970-01-01T00:00:01Z", WatchSimkl)
	apply("2021-01-01T00:00:00Z", 4)
	apply("2020-01-01T00:00:00Z", 2)
	apply("1970-01-01T00:00:01Z", 4)
	check("2020-01-01T00:00:00Z", 6)
	if err := s.Unwatch(ctx, u, id, key); err != nil {
		t.Fatal(err)
	}
	var deleted string
	if err := db.Get(&deleted, "SELECT deleted_at FROM watched_items"); err != nil {
		t.Fatal(err)
	}
	apply(deleted, 2)
	apply("2020-01-01T00:00:00Z", 4)
	check("", 0)
	apply("2099-01-01T00:00:00Z", 2)
	check("2099-01-01T00:00:00Z", 6)
}

func TestStickyProgress(t *testing.T) {
	db, u := openIntegrationTestDB(t)
	s := NewStore(db)
	ctx := t.Context()
	p := ProgressItem{UserID: u, MediaID: "tmdb:serie:2", MediaType: "serie", Season: 1, Episode: 2, DurationSeconds: 100}
	calls := 0
	s.WatchChangeSink = func(uid int, id string, items []EpisodeKey, action string) {
		calls++
		if uid != u || id != p.MediaID || len(items) != 1 || items[0] != (EpisodeKey{1, 2}) || action != "mark" {
			t.Error(items, action)
		}
	}
	for _, pos := range []float64{90, 95, 10} {
		p.PositionSeconds = pos
		got, err := s.UpsertProgress(ctx, p)
		if err != nil || got.Completed != (pos >= 90) {
			t.Fatal(got, err)
		}
	}
	rows, err := s.ListWatched(ctx, u, p.MediaID)
	if err != nil || len(rows) != 1 || rows[0].Sources != 1 || calls != 1 {
		t.Fatal(rows, err, calls)
	}
}

func TestWatchedMovieListStore(t *testing.T) {
	db, u := openIntegrationTestDB(t)
	s := NewStore(db)
	ctx := t.Context()
	_, list, err := s.EnsureDefaultLists(ctx, u)
	if err != nil {
		t.Fatal(err)
	}
	item := ListItem{MediaID: "tmdb:movie:42", MediaType: "movie"}
	var actions []string
	s.WatchChangeSink = func(_ int, _ string, _ []EpisodeKey, action string) { actions = append(actions, action) }
	if err = s.UpsertListItem(ctx, list.ID, item); err != nil {
		t.Fatal(err)
	}
	rows, err := s.ListWatched(ctx, u, item.MediaID)
	if err != nil || len(rows) != 1 {
		t.Fatal(rows, err)
	}
	if removed, err := s.RemoveListItem(ctx, list.ID, item.MediaID); err != nil || !removed {
		t.Fatal(removed, err)
	}
	rows, err = s.ListWatched(ctx, u, item.MediaID)
	if err != nil || len(rows) != 0 || len(actions) != 2 || actions[0] != "mark" || actions[1] != "unmark" {
		t.Fatal(rows, err, actions)
	}
}

func TestLegacyPullDoesNotResurrectMovie(t *testing.T) {
	db, u := openIntegrationTestDB(t)
	s := NewStore(db)
	ctx := WithWatchImport(t.Context(), ProviderTrakt)
	_, list, err := s.EnsureDefaultLists(ctx, u)
	if err != nil {
		t.Fatal(err)
	}
	item := ListItem{MediaID: "tmdb:movie:42", MediaType: "movie"}
	if err = s.Unwatch(t.Context(), u, item.MediaID, EpisodeKey{}); err != nil {
		t.Fatal(err)
	}
	s.WatchChangeSink = func(_ int, _ string, _ []EpisodeKey, _ string) { t.Error("pull generated local push") }
	if err = s.UpsertListItem(ctx, list.ID, item); err != nil {
		t.Fatal(err)
	}
	if _, err = s.UpsertProgress(ctx, ProgressItem{UserID: u, MediaID: item.MediaID, MediaType: item.MediaType, Completed: true}); err != nil {
		t.Fatal(err)
	}
	_, listed, _, err := s.GetMediaListMembership(ctx, u, item.MediaID)
	if err != nil || listed {
		t.Fatal(listed, err)
	}
}

func TestLocalRewatchKeepsFirstWatchAndMovesNextUp(t *testing.T) {
	db, u := openIntegrationTestDB(t)
	store := NewStore(db)
	p := ProgressItem{UserID: u, MediaID: "tmdb:serie:1", MediaType: "serie", Season: 1, Completed: true}
	ctx := t.Context()
	var episodes []catalog.Episode
	for n := 1; n <= 6; n++ {
		episodes = append(episodes, catalog.Episode{Number: n, AirDate: "2020-01-01"})
	}
	stamp := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	store.now = func() time.Time { return stamp }
	for _, n := range []int{1, 2, 3, 5, 2} {
		stamp = stamp.Add(time.Millisecond)
		p.Episode = n
		if _, err := store.UpsertProgress(ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	watched, err := store.ListWatched(ctx, u, p.MediaID)
	if err != nil {
		t.Fatal(err)
	}
	progress, err := store.GetMediaProgress(ctx, u, p.MediaID)
	if err != nil {
		t.Fatal(err)
	}
	next := ResolveNextUp([]catalog.Season{{Number: 1, Episodes: episodes}}, watched, progress, false, stamp)
	if len(watched) != 4 || watched[1].WatchedAt != "2026-01-01T00:00:00.002Z" || next.Episode != 4 {
		t.Fatal(watched, next)
	}
}

func TestFailedMembershipRollsBackProgressAndWatch(t *testing.T) {
	db, u := openIntegrationTestDB(t)
	db.MustExec(`CREATE TRIGGER reject_membership BEFORE INSERT ON user_list_items
 BEGIN SELECT RAISE(ABORT,'membership rejected'); END;`)
	s := NewStore(db)
	s.WatchChangeSink = func(_ int, _ string, _ []EpisodeKey, _ string) { t.Error("event before commit") }
	const id = "tmdb:movie:1"
	ctx := t.Context()
	if _, err := s.UpsertProgress(ctx, ProgressItem{UserID: u, MediaID: id, MediaType: "movie", Completed: true}); err == nil {
		t.Fatal("expected write failure")
	}
	if rows, err := s.ListWatched(ctx, u, id); err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
	if rows, err := s.GetMediaProgress(ctx, u, id); err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
}

func TestReplayAfterUnmark(t *testing.T) {
	for _, name := range []string{"normal", "stale completion"} {
		t.Run(name, func(t *testing.T) {
			db, u := openIntegrationTestDB(t)
			s := NewStore(db)
			ctx := t.Context()
			p := ProgressItem{UserID: u, MediaID: "tmdb:serie:1", MediaType: "serie", Season: 1, Episode: 1, PositionSeconds: 95, DurationSeconds: 100}
			if _, err := s.UpsertProgress(ctx, p); err != nil {
				t.Fatal(err)
			}
			if err := s.Unwatch(ctx, u, p.MediaID, EpisodeKey{1, 1}); err != nil {
				t.Fatal(err)
			}
			rows, err := s.GetMediaProgress(ctx, u, p.MediaID)
			if err != nil || len(rows) != 1 || rows[0].Completed {
				t.Errorf("completion after unmark: %v %v", rows, err)
			}
			replay := p
			replay.PositionSeconds = 12
			if _, err = s.UpsertProgress(ctx, replay); err != nil {
				t.Fatal(err)
			}
			if name == "stale completion" {
				db.MustExec("UPDATE watch_progress SET completed=1")
			}
			marks := 0
			s.WatchChangeSink = func(_ int, _ string, _ []EpisodeKey, action string) {
				if action == "mark" {
					marks++
				}
			}
			if _, err = s.UpsertProgress(ctx, p); err != nil {
				t.Fatal(err)
			}
			var live bool
			if err = db.Get(&live, "SELECT deleted_at IS NULL FROM watched_items"); err != nil || !live || marks != 1 {
				t.Fatal(live, marks, err)
			}
			watched, err := s.ListWatched(ctx, u, p.MediaID)
			if err != nil {
				t.Fatal(err)
			}
			rows, err = s.GetMediaProgress(ctx, u, p.MediaID)
			if err != nil {
				t.Fatal(err)
			}
			seasons := []catalog.Season{{Number: 1, Episodes: []catalog.Episode{{Number: 1, AirDate: "2020-01-01"}, {Number: 2, AirDate: "2020-01-02"}}}}
			next := ResolveNextUp(seasons, watched, rows, false, time.Now())
			if next.Reason != "next" || next.Episode != 2 {
				t.Fatal(next)
			}
		})
	}
}

func TestMovieImportIsNeverLocal(t *testing.T) {
	for _, provider := range []string{ProviderMDBList, "future-provider"} {
		t.Run(provider, func(t *testing.T) {
			db, u := openIntegrationTestDB(t)
			s := NewStore(db)
			ctx := WithWatchImport(t.Context(), provider)
			_, list, err := s.EnsureDefaultLists(ctx, u)
			if err != nil {
				t.Fatal(err)
			}
			item := ListItem{MediaID: "tmdb:movie:1", MediaType: "movie"}
			if err = s.Unwatch(t.Context(), u, item.MediaID, EpisodeKey{}); err != nil {
				t.Fatal(err)
			}
			s.WatchChangeSink = func(_ int, _ string, _ []EpisodeKey, _ string) { t.Error("import fired local sink") }
			if err = s.UpsertListItem(ctx, list.ID, item); err != nil {
				t.Fatal(err)
			}
			rows, err := s.ListWatched(ctx, u, item.MediaID)
			if err != nil || len(rows) != 0 {
				t.Fatal(rows, err)
			}
			item.MediaID = "tmdb:movie:2"
			if err = s.UpsertListItem(ctx, list.ID, item); err != nil {
				t.Fatal(err)
			}
			rows, err = s.ListWatched(ctx, u, item.MediaID)
			if err != nil || len(rows) != 1 || rows[0].Sources&WatchLocal != 0 || provider == ProviderMDBList && rows[0].Sources != 8 {
				t.Fatal(rows, err)
			}
		})
	}
}

func TestEndTicksAfterUnmark(t *testing.T) {
	db, u := openIntegrationTestDB(t)
	s, ctx := NewStore(db), t.Context()
	p := ProgressItem{UserID: u, MediaID: "tmdb:serie:1", MediaType: "serie", Season: 1, Episode: 1, PositionSeconds: 95, DurationSeconds: 100}
	if _, err := s.UpsertProgress(ctx, p); err != nil {
		t.Fatal(err)
	}
	if err := s.Unwatch(ctx, u, p.MediaID, EpisodeKey{1, 1}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		saved, err := s.UpsertProgress(ctx, p)
		if err != nil || saved.Completed {
			t.Fatal(saved, err)
		}
		if rows, err := s.ListWatched(ctx, u, p.MediaID); err != nil || len(rows) != 0 {
			t.Fatal(rows, err)
		}
	}
}
