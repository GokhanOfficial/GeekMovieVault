package handler

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"geekmovievault/internal/catalog"
	"geekmovievault/internal/config"
	"geekmovievault/internal/integrations"
	"geekmovievault/internal/manifests"
)

func viewing(lang string) reqOpt {
	return func(r *http.Request) { *r = *r.WithContext(catalog.WithLanguage(r.Context(), lang)) }
}

type translatedCatalog struct{ catalog.Catalog }

func (c translatedCatalog) Latest(ctx context.Context, mt catalog.MediaType, page int) (catalog.Page, error) {
	return catalog.Page{Items: []catalog.MediaItem{{ID: mediaID(7, string(mt)), Type: mt, Title: catalog.LanguageOf(ctx), Poster: "poster-" + catalog.LanguageOf(ctx), Backdrop: "banner-" + catalog.LanguageOf(ctx), VoteAverage: 10, VoteCount: 500}}}, nil
}

func (c translatedCatalog) Genres(ctx context.Context) ([]catalog.Genre, error) {
	return []catalog.Genre{{Key: "extra", LabelTR: catalog.LanguageOf(ctx), MovieID: 999}}, nil
}

type translatedAddons struct{}

func (translatedAddons) Fetch(ctx context.Context, _ manifests.CatalogQuery) ([]manifests.CatalogCard, error) {
	return []manifests.CatalogCard{{ID: "tmdb:7", Title: catalog.LanguageOf(ctx), Type: "movie"}}, nil
}

func TestHomeAndSavedLanguages(t *testing.T) {
	h, f, _, store := addonHandler(t)
	setCatalogRow(t, store, "1", bundleRow("1", "top", "movie", "provider-a"))
	h.Catalog = translatedCatalog{f}
	h.CatalogClient = translatedAddons{}
	user := newUser(t, h.DB, "viewer", false)
	svc := h.TrackingService()
	wl, _, err := svc.Store.EnsureDefaultLists(t.Context(), user.ID)
	if err != nil {
		t.Fatal(err)
	}
	const id = "tmdb:movie:7"
	if err := svc.Store.UpsertListItem(t.Context(), wl.ID, integrations.ListItem{MediaID: id, MediaType: "movie", Title: "Stored", Poster: "saved", Year: "2000", VoteAverage: 8}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Store.UpsertProgress(t.Context(), integrations.ProgressItem{UserID: user.ID, MediaID: id, MediaType: "movie", Title: "Stored", Poster: "saved", Backdrop: "old", PositionSeconds: 5, DurationSeconds: 100}); err != nil {
		t.Fatal(err)
	}
	h.DB.MustExec("INSERT INTO favorites(user_id,media_id,media_type) VALUES(?,?,'movie')", user.ID, id)
	parallel := func(check func(string)) {
		var wg sync.WaitGroup
		for _, lang := range []string{"fr", "de"} {
			wg.Go(func() { check(lang) })
		}
		wg.Wait()
	}
	parallel(func(lang string) {
		for range 2 {
			rec := doGet(h.Home, "/api/media/home", viewing(lang))
			var home struct {
				Shelves []Shelf `json:"shelves"`
				Genres  []struct {
					Key   string
					Label string `json:"label_tr"`
				} `json:"genres"`
				Addons []AddonShelf `json:"addon_shelves"`
			}
			decode(t, rec, &home)
			var movies []catalog.MediaItem
			for _, shelf := range home.Shelves {
				if shelf.Key == "new_releases" {
					movies = shelf.Items
				}
			}
			if len(movies) != 1 || movies[0].Title != lang || len(home.Addons) != 1 || len(home.Addons[0].Items) != 1 || home.Addons[0].Items[0].Title != lang {
				t.Errorf("%s home=%+v", lang, home)
			}
			if len(home.Genres) == 0 || home.Genres[len(home.Genres)-1].Label != lang {
				t.Errorf("%s genres=%+v", lang, home.Genres)
			}
		}
	})
	drainCacheWrites(t, h)
	parallel(func(lang string) {
		for _, handler := range []http.HandlerFunc{h.GetUserListItems, h.GetContinueWatching, h.GetMediaProgress, h.GetMediaTrackingStatus, h.ListFavorites, h.GetFavorite} {
			rec := doGet(handler, "/", withUser(&user), viewing(lang), withPathValue("mediaID", id), withPathValue("mediaType", "movie"), withPathValue("listID", "watchlist"))
			if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"title":"`+lang+`"`) || strings.Contains(rec.Body.String(), "Stored") || !strings.Contains(rec.Body.String(), "poster-"+lang) {
				t.Errorf("%s saved: %s", lang, rec.Body.String())
			}
		}
	})
	if f.countFor("Detail") != 0 {
		t.Errorf("warm saved rows made %d lookups", f.countFor("Detail"))
	}
	var original string
	if err := h.DB.Get(&original, "SELECT title FROM watch_progress WHERE media_id=?", id); err != nil || original != "Stored" {
		t.Errorf("saved progress=%q err=%v", original, err)
	}
	for _, provider := range []string{"trakt", "simkl"} {
		h.DB.MustExec("INSERT INTO user_integrations(user_id,provider,api_key,access_token) VALUES(?,?,'fixture','fixture')", user.ID, provider)
	}
	if removed, err := svc.Store.RemoveListItem(t.Context(), wl.ID, id); err != nil || !removed {
		t.Fatal(err)
	}
	var count int
	if err := h.DB.Get(&count, `SELECT COUNT(*) FROM sync_outbox WHERE op='watchlist_remove' AND json_extract(payload_json,'$[0].title')='Stored'`); err != nil || count != 2 {
		t.Errorf("unchanged tracker payloads=%d, err=%v", count, err)
	}
}

func TestSavedLookupBoundAndFallback(t *testing.T) {
	for _, mode := range []string{"ok", "error", "slow"} {
		t.Run(mode, func(t *testing.T) {
			h, f := newTestHandler(t)
			user := newUser(t, h.DB, "viewer", false)
			svc := h.TrackingService()
			list, err := svc.Store.UpsertExternalList(t.Context(), user.ID, integrations.SourceMDBList, integrations.KindCollection, "1", "collection", "Collection")
			if err != nil {
				t.Fatal(err)
			}
			const id = "tmdb:movie:7"
			if err := svc.Store.UpsertListItem(t.Context(), list.ID, integrations.ListItem{MediaID: id, MediaType: "movie", Title: "Stored", Poster: "saved", VoteAverage: 8, Year: "2000"}); err != nil {
				t.Fatal(err)
			}
			f.detailFn = func(ctx context.Context, id catalog.ID) (catalog.Detail, error) {
				if mode == "error" {
					return catalog.Detail{}, errors.New("offline")
				}
				if mode == "slow" {
					<-ctx.Done()
					return catalog.Detail{}, ctx.Err()
				}
				return catalog.Detail{MediaItem: catalog.MediaItem{ID: id.String(), Type: id.Type, Title: catalog.LanguageOf(ctx), Poster: "new"}}, nil
			}
			start := time.Now()
			rec := doGet(h.GetUserListItems, "/", withUser(&user), viewing("it"), withPathValue("listID", strconv.Itoa(list.ID)))
			if elapsed := time.Since(start); elapsed > time.Second {
				t.Errorf("list took %v", elapsed)
			}
			want, poster := "Stored", "saved"
			if mode == "ok" {
				want, poster = "it", "new"
			}
			var out struct{ Items []integrations.ListItem }
			decode(t, rec, &out)
			if rec.Code != 200 || len(out.Items) != 1 || out.Items[0].Title != want || out.Items[0].Poster != poster || f.countFor("Detail") != 1 {
				t.Errorf("items=%+v calls=%d", out.Items, f.countFor("Detail"))
			}
			dbRows, err := svc.Store.ListItems(t.Context(), list.ID)
			if err != nil || len(dbRows) != 1 || dbRows[0].Title != "Stored" || dbRows[0].Poster != "saved" {
				t.Errorf("stored=%+v err=%v", dbRows, err)
			}
		})
	}
}

func TestBannerUsesViewerScriptAndOneEnglishDocument(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != "/movie/7" || r.URL.Query().Get("language") != "en-US" {
			t.Errorf("unexpected request %s", r.URL)
		}
		_, _ = w.Write([]byte(`{"id":7,"title":"Movie","overview":"Synopsis"}`))
	}))
	defer srv.Close()
	client, err := catalog.NewClient(&config.Config{TMDBAPIKey: "fixture"}, catalog.WithBaseURL(srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	h := &Handler{Catalog: client}
	sections := map[string][]catalog.MediaItem{secLatestMovies: {
		{ID: "tmdb:movie:7", Title: "Кино", Backdrop: "one", VoteAverage: 9, VoteCount: 100},
		{ID: "tmdb:movie:8", Title: "Film", Backdrop: "two", VoteAverage: 6, VoteCount: 100},
	}}
	for range 2 {
		hero := h.deriveHero(catalog.WithLanguage(t.Context(), "ru"), sections).(HeroOut)
		if hero.Item.Title != "Кино" || hero.Item.Overview != "Synopsis" {
			t.Errorf("hero=%+v", hero)
		}
	}
	hero := h.deriveHero(catalog.WithLanguage(t.Context(), "en"), sections).(HeroOut)
	if hero.Item.Title != "Film" || hero.Item.Overview != "" || calls.Load() != 1 || sections[secLatestMovies][0].Overview != "" {
		t.Errorf("hero=%+v calls=%d", hero, calls.Load())
	}
}

func TestDetachedCatalogueRefreshKeepsItsLanguage(t *testing.T) {
	h, f := newTestHandler(t)
	h.Catalog = translatedCatalog{f}
	ctx := catalog.WithLanguage(t.Context(), "es")
	defs := homeSectionDefs(h)
	h.loadHome(ctx, defs)
	hc := h.home(ctx)
	hc.mu.Lock()
	hc.sections[secLatestMovies].fetchedAt = time.Time{}
	hc.sections[secLatestMovies].items = nil
	hc.mu.Unlock()
	h.loadHome(ctx, defs)
	waitFor(t, func() bool {
		rows := hc.current()[secLatestMovies]
		return len(rows) == 1 && rows[0].Title == "es"
	})
	f.detailFn = func(ctx context.Context, id catalog.ID) (catalog.Detail, error) {
		return catalog.Detail{MediaItem: catalog.MediaItem{ID: id.String(), Type: id.Type, Title: catalog.LanguageOf(ctx)}}, nil
	}
	parent, cancel := context.WithCancel(ctx)
	h.warmFavoriteItem(parent, "tmdb:movie:99", "movie")
	cancel()
	waitFor(t, func() bool {
		item, ok := h.cachedMedia(ctx, "tmdb:movie:99", "movie")
		return ok && item.Title == "es"
	})
}

func TestFavoriteOtherLanguageOnlyAfterLookupFailure(t *testing.T) {
	h, f := newTestHandler(t)
	const id = "tmdb:movie:23"
	h.DB.MustExec("INSERT INTO media_cache(media_id,media_type,title) VALUES(?,'movie','Stored')", id)
	f.detailFn = func(ctx context.Context, id catalog.ID) (catalog.Detail, error) {
		if catalog.LanguageOf(ctx) == "it" {
			return catalog.Detail{}, errors.New("offline")
		}
		return catalog.Detail{MediaItem: catalog.MediaItem{Title: "Movie"}}, nil
	}
	for lang, want := range map[string]string{"it": "Stored", "en": "Movie"} {
		got := h.resolveFavoriteItem(catalog.WithLanguage(t.Context(), lang), id, "movie")
		if got.Title != want {
			t.Errorf("%s title=%q", lang, got.Title)
		}
	}
}

func TestProgressReusesEpisodeLookup(t *testing.T) {
	h, f := newTestHandler(t)
	user := newUser(t, h.DB, "viewer", false)
	const id = "tmdb:serie:7"
	seedProgress(t, h, user.ID, id, "serie", 1, 1, true, 1)
	seedProgress(t, h, user.ID, id, "serie", 1, 2, true, 0)
	f.detailFn = func(ctx context.Context, id catalog.ID) (catalog.Detail, error) {
		d, err := twoSeasons(ctx, id)
		d.Title = catalog.LanguageOf(ctx)
		return d, err
	}
	for _, handler := range []http.HandlerFunc{h.GetContinueWatching, h.GetMediaProgress, h.GetMediaTrackingStatus} {
		before := f.countFor("Detail")
		rec := doGet(handler, "/", withUser(&user), viewing("it"), withPathValue("mediaID", id))
		if got := f.countFor("Detail") - before; got != 1 || !strings.Contains(rec.Body.String(), `"title":"it"`) {
			t.Errorf("Detail calls=%d, body=%s", got, rec.Body.String())
		}
	}
}

func TestSavedLookupLimit(t *testing.T) {
	h, f := newTestHandler(t)
	keys := make([]savedKey, 50)
	for i := range keys {
		keys[i] = savedKey{mediaID(i+1, "movie"), "movie"}
	}
	var running, peak atomic.Int32
	f.detailFn = func(ctx context.Context, id catalog.ID) (catalog.Detail, error) {
		current := running.Add(1)
		defer running.Add(-1)
		for high := peak.Load(); current > high && !peak.CompareAndSwap(high, current); high = peak.Load() {
		}
		<-ctx.Done()
		return catalog.Detail{}, ctx.Err()
	}
	_, calls := h.savedMedia(t.Context(), keys, savedOptions{})
	if got := f.countFor("Detail"); got != calls || got > 4 || peak.Load() > 4 {
		t.Errorf("started=%d reported=%d peak=%d", got, calls, peak.Load())
	}
}

// A favourite has no stored title, so one known in no language must be looked up
// however many there are, and even when the catalogue needs longer than the
// display budget.
func TestFavouritesUnknownInEveryLanguageAreAllResolved(t *testing.T) {
	h, f := newTestHandler(t)
	keys := make([]savedKey, savedLookups+4)
	for i := range keys {
		keys[i] = savedKey{mediaID(i+1, "movie"), "movie"}
	}
	var slow atomic.Bool
	slow.Store(true)
	f.detailFn = func(ctx context.Context, id catalog.ID) (catalog.Detail, error) {
		if slow.CompareAndSwap(true, false) {
			select {
			case <-time.After(savedBudget + 100*time.Millisecond):
			case <-ctx.Done():
				return catalog.Detail{}, ctx.Err()
			}
		}
		return catalog.Detail{MediaItem: catalog.MediaItem{Title: "Film"}}, nil
	}
	items, calls := h.savedMedia(catalog.WithLanguage(t.Context(), "de"), keys, savedOptions{favorites: true})
	if len(items) != len(keys) || calls != len(keys) {
		t.Errorf("resolved %d of %d with %d calls", len(items), len(keys), calls)
	}
}
