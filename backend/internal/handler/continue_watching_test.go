package handler

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"
	"time"

	"geekmovievault/internal/catalog"
	"geekmovievault/internal/integrations"
)

// twoSeasons is the season list of every show in these tests: S1 and S2 have two
// episodes each, and S3 is announced with nothing in it.
func twoSeasons(_ context.Context, id catalog.ID) (catalog.Detail, error) {
	d := defaultDetail(id)
	d.Seasons = []catalog.Season{
		{Number: 1, Episodes: []catalog.Episode{{Number: 1}, {Number: 2}}},
		{Number: 2, Episodes: []catalog.Episode{{Number: 1}, {Number: 2}}},
		{Number: 3, Episodes: []catalog.Episode{}},
	}
	return d, nil
}

// seedProgress writes one row; age orders the shelf (0 is the newest).
func seedProgress(t *testing.T, h *Handler, userID int, mediaID, mediaType string, season, episode int, completed bool, age int) {
	t.Helper()
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).Add(-time.Duration(age) * time.Minute)
	if _, err := h.DB.Exec(`INSERT INTO watch_progress
		(user_id, media_id, media_type, season, episode, completed, title, poster, backdrop, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, 'T', 'p', 'b', ?)`,
		userID, mediaID, mediaType, season, episode, boolInt(completed), at.Format("2006-01-02 15:04:05")); err != nil {
		t.Fatal(err)
	}
}

func continueWatching(t *testing.T, h *Handler, limit int, opts ...reqOpt) []integrations.ProgressItem {
	t.Helper()
	rec := doGet(h.GetContinueWatching, fmt.Sprintf("/api/user/continue-watching?limit=%d", limit), opts...)
	statusIs(t, rec, http.StatusOK)
	var out struct {
		Items []integrations.ProgressItem `json:"items"`
	}
	decode(t, rec, &out)
	return out.Items
}

// TestContinueWatchingDropsFinishedTitles pins the rule: gone only when the catalogue
// lists the watched episode and nothing after it.
func TestContinueWatchingDropsFinishedTitles(t *testing.T) {
	cases := []struct {
		name            string
		mediaType       string
		season, episode int
		completed       bool
		shown           bool
		next            string
	}{
		{"last episode done", "serie", 2, 2, true, false, ""},
		{"last episode of an anime done", "anime", 2, 2, true, false, ""},
		{"completed film", "movie", 0, 0, true, false, ""},
		{"film in progress", "movie", 0, 0, false, true, ""},
		{"last episode in progress", "serie", 2, 2, false, true, ""},
		{"next in season", "serie", 2, 1, true, true, "2x2"},
		{"next season", "serie", 1, 2, true, true, "2x1"},
		{"episode the catalogue does not list", "serie", 2, 9, true, true, "2x10"},
		{"season the catalogue does not list", "serie", 7, 1, true, true, "7x2"},
		{"a special", "serie", 0, 4, true, true, ""},
	}
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h, fake := newTestHandler(t)
			fake.detailFn = twoSeasons
			user := newUser(t, h.DB, "alice", false)
			seedProgress(t, h, user.ID, mediaID(i+1, tc.mediaType), tc.mediaType, tc.season, tc.episode, tc.completed, 0)

			items := continueWatching(t, h, 20, withUser(&user))
			if (len(items) == 1) != tc.shown {
				t.Fatalf("items = %+v, want shown = %v", items, tc.shown)
			}
			if !tc.shown {
				return
			}
			next := ""
			if items[0].NextSeason != nil && items[0].NextEpisode != nil {
				next = fmt.Sprintf("%dx%d", *items[0].NextSeason, *items[0].NextEpisode)
			}
			if next != tc.next {
				t.Errorf("next = %q, want %q", next, tc.next)
			}
		})
	}
}

// A title must never be lost to a bad minute upstream, and a finished show must come
// back when a new episode is listed: nothing about being finished is stored.
func TestContinueWatchingKeepsUnknownAndBringsBackRenewedShows(t *testing.T) {
	h, fake := newTestHandler(t)
	user := newUser(t, h.DB, "alice", false)
	seedProgress(t, h, user.ID, "tmdb:serie:1", "serie", 2, 2, true, 0)

	fake.detailFn = func(context.Context, catalog.ID) (catalog.Detail, error) {
		return catalog.Detail{}, errors.New("upstream down")
	}
	if items := continueWatching(t, h, 20, withUser(&user)); len(items) != 1 {
		t.Fatalf("items = %+v: the show vanished because the catalogue was down", items)
	}

	// A season list that never arrived is as unknown as an error.
	fake.detailFn = func(_ context.Context, id catalog.ID) (catalog.Detail, error) {
		d := defaultDetail(id)
		d.Seasons = nil
		return d, nil
	}
	if items := continueWatching(t, h, 20, withUser(&user)); len(items) != 1 {
		t.Fatalf("items = %+v: no season list is not proof of a finished show", items)
	}

	fake.detailFn = twoSeasons
	if items := continueWatching(t, h, 20, withUser(&user)); len(items) != 0 {
		t.Fatalf("items = %+v, want the finished show dropped", items)
	}

	fake.detailFn = func(ctx context.Context, id catalog.ID) (catalog.Detail, error) {
		d, err := twoSeasons(ctx, id)
		d.Seasons[2].Episodes = []catalog.Episode{{Number: 1}}
		return d, err
	}
	items := continueWatching(t, h, 20, withUser(&user))
	if len(items) != 1 || items[0].NextSeason == nil || *items[0].NextSeason != 3 || *items[0].NextEpisode != 1 {
		t.Fatalf("items = %+v, want the renewed show with S3E1 next", items)
	}
}

// The limit counts what is shown. Twenty-five finished shows on top must not produce
// a short page while there are titles to continue underneath.
func TestContinueWatchingFillsThePageBehindFinishedTitles(t *testing.T) {
	h, fake := newTestHandler(t)
	fake.detailFn = twoSeasons
	user := newUser(t, h.DB, "alice", false)
	for i := 1; i <= 25; i++ {
		seedProgress(t, h, user.ID, mediaID(i, "serie"), "serie", 2, 2, true, i)
	}
	for i := 101; i <= 110; i++ {
		seedProgress(t, h, user.ID, mediaID(i, "serie"), "serie", 1, 1, true, i)
	}

	items := continueWatching(t, h, 4, withUser(&user))
	got := make([]string, 0, len(items))
	for _, it := range items {
		got = append(got, it.MediaID)
	}
	if fmt.Sprint(got) != "[tmdb:serie:101 tmdb:serie:102 tmdb:serie:103 tmdb:serie:104]" {
		t.Errorf("items = %v, want the four newest unfinished titles in order", got)
	}
	if all := continueWatching(t, h, 50, withUser(&user)); len(all) != 10 {
		t.Errorf("limit 50 returned %d items, want 10", len(all))
	}
}

// A hung catalogue costs one budget, not one per batch, and hides nothing.
func TestContinueWatchingIsBoundedWhenTheCatalogueHangs(t *testing.T) {
	h, fake := newTestHandler(t)
	fake.block = true
	user := newUser(t, h.DB, "alice", false)
	for i := 1; i <= 30; i++ {
		seedProgress(t, h, user.ID, mediaID(i, "serie"), "serie", 2, 2, true, i)
	}
	start := time.Now()
	items := continueWatching(t, h, 12, withUser(&user))
	if len(items) != 12 {
		t.Errorf("items = %d, want 12", len(items))
	}
	if took := time.Since(start); took > trackingNextEpisodeBudget+2*time.Second {
		t.Errorf("took %s, want about %s", took, trackingNextEpisodeBudget)
	}
}
