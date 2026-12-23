package integrations

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jmoiron/sqlx"
	_ "github.com/mattn/go-sqlite3"

	"geekmovievault/internal/catalog"
	"geekmovievault/internal/database"
)

func openIntegrationTestDB(t *testing.T) (*sqlx.DB, int) {
	t.Helper()
	dsn := "file:" + filepath.Join(t.TempDir(), "integrations.db") +
		"?_journal_mode=WAL&_busy_timeout=5000&_foreign_keys=ON"
	db, err := sqlx.Open("sqlite3", dsn)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	db.SetMaxOpenConns(4)
	if err := database.Migrate(db); err != nil {
		_ = db.Close()
		t.Fatalf("migrate: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	res, err := db.Exec("INSERT INTO users (username, password_hash, is_admin) VALUES ('alice', 'hash', 0)")
	if err != nil {
		t.Fatalf("insert user: %v", err)
	}
	uid, err := res.LastInsertId()
	if err != nil {
		t.Fatalf("last insert id: %v", err)
	}
	return db, int(uid)
}

func TestIntegrationSecretMaskingAndSanitize(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"", ""},
		{"abc", "****"},
		{"abcd", "****"},
		{"12345678", "1****8"},
		{"super-secret-token-9876", "su******9876"},
	}
	for _, tc := range cases {
		if got := MaskSecret(tc.in); got != tc.want {
			t.Errorf("MaskSecret(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	rawSecret := "my-ultra-secret-mdblist-key-12345"
	err := errors.New("GET https://api.mdblist.com/user?apikey=" + rawSecret + ": connection refused")
	sanitized := SanitizeError(err, rawSecret)
	if strings.Contains(sanitized, rawSecret) {
		t.Fatalf("SanitizeError leaked raw secret: %s", sanitized)
	}
	if !strings.Contains(sanitized, "[REDACTED]") {
		t.Fatalf("SanitizeError did not redact secret: %s", sanitized)
	}

	// Ensure IntegrationConfig never serializes secrets even if directly marshaled.
	cfg := IntegrationConfig{
		Provider:     ProviderTrakt,
		APIKey:       "client-id-secret-1111",
		APISecret:    "client-secret-2222",
		AccessToken:  "access-token-3333",
		RefreshToken: "refresh-token-4444",
		Username:     "alice",
		Enabled:      true,
	}
	rawJSON, err := json.Marshal(cfg)
	if err != nil {
		t.Fatalf("marshal cfg: %v", err)
	}
	for _, leak := range []string{cfg.APIKey, cfg.APISecret, cfg.AccessToken, cfg.RefreshToken} {
		if strings.Contains(string(rawJSON), leak) {
			t.Fatalf("IntegrationConfig JSON leaked %q: %s", leak, string(rawJSON))
		}
	}
}

func TestIntegrationNextEpisodeCalculation(t *testing.T) {
	seasons := []catalog.Season{
		{
			Number: 1,
			Episodes: []catalog.Episode{
				{Number: 1}, {Number: 2}, {Number: 3},
			},
		},
		{
			Number: 2,
			Episodes: []catalog.Episode{
				{Number: 1}, {Number: 2},
			},
		},
	}

	// Not completed -> nil.
	if ns, ne := NextEpisodeSuggestion("serie", 1, 2, false, seasons); ns != nil || ne != nil {
		t.Fatalf("expected nil for incomplete episode, got %v/%v", ns, ne)
	}
	// Movie -> nil.
	if ns, ne := NextEpisodeSuggestion("movie", 0, 0, true, seasons); ns != nil || ne != nil {
		t.Fatalf("expected nil for movie, got %v/%v", ns, ne)
	}
	// Mid-season -> next episode in same season.
	ns, ne := NextEpisodeSuggestion("serie", 1, 2, true, seasons)
	if ns == nil || ne == nil || *ns != 1 || *ne != 3 {
		t.Fatalf("mid-season got (%v, %v), want (1, 3)", ns, ne)
	}
	// Season finale -> jumps to S2E1!
	ns, ne = NextEpisodeSuggestion("serie", 1, 3, true, seasons)
	if ns == nil || ne == nil || *ns != 2 || *ne != 1 {
		t.Fatalf("season finale got (%v, %v), want (2, 1)", ns, ne)
	}
	// Series finale -> nil (no further episodes).
	if ns, ne := NextEpisodeSuggestion("anime", 2, 2, true, seasons); ns != nil || ne != nil {
		t.Fatalf("series finale got (%v, %v), want (nil, nil)", ns, ne)
	}
	// No catalog metadata -> defaults to same season episode + 1.
	ns, ne = NextEpisodeSuggestion("anime", 1, 5, true, nil)
	if ns == nil || ne == nil || *ns != 1 || *ne != 6 {
		t.Fatalf("fallback without seasons got (%v, %v), want (1, 6)", ns, ne)
	}
}

// The shelf drops a title only on NextEpisodeNone, so every way of not knowing has to
// stay distinguishable from knowing there is nothing.
func TestResolveNextEpisodeState(t *testing.T) {
	season := func(number int, episodes ...int) catalog.Season {
		s := catalog.Season{Number: number, Episodes: []catalog.Episode{}}
		for _, n := range episodes {
			s.Episodes = append(s.Episodes, catalog.Episode{Number: n})
		}
		return s
	}
	long := make([]catalog.Season, 0, catalogSeasonLimit)
	for n := 1; n <= catalogSeasonLimit; n++ {
		long = append(long, season(n, 1, 2))
	}
	cases := []struct {
		name            string
		season, episode int
		seasons         []catalog.Season
		state           NextEpisodeState
		next            string
	}{
		{"next in season", 1, 1, []catalog.Season{season(1, 1, 2)}, NextEpisodeKnown, "1x2"},
		{"gap in numbering", 1, 1, []catalog.Season{season(1, 1, 4)}, NextEpisodeKnown, "1x4"},
		{"next season", 1, 2, []catalog.Season{season(2, 1), season(1, 1, 2)}, NextEpisodeKnown, "2x1"},
		{"empty season skipped", 1, 2, []catalog.Season{season(1, 1, 2), season(2), season(3, 1)}, NextEpisodeKnown, "3x1"},
		{"only an empty season left", 1, 2, []catalog.Season{season(1, 1, 2), season(2)}, NextEpisodeNone, ""},
		{"finale", 2, 2, []catalog.Season{season(1, 1), season(2, 1, 2)}, NextEpisodeNone, ""},
		{"no metadata", 1, 2, nil, NextEpisodeUnknown, "1x3"},
		{"unlisted season", 4, 2, []catalog.Season{season(1, 1)}, NextEpisodeUnknown, "4x3"},
		{"unlisted episode", 1, 9, []catalog.Season{season(1, 1, 2)}, NextEpisodeUnknown, "1x10"},
		{"truncated season list", catalogSeasonLimit, 2, long, NextEpisodeUnknown, fmt.Sprintf("%dx3", catalogSeasonLimit)},
		{"special", 0, 3, []catalog.Season{season(1, 1)}, NextEpisodeUnknown, ""},
	}
	for _, tc := range cases {
		ns, ne, state := ResolveNextEpisode("serie", tc.season, tc.episode, true, tc.seasons)
		got := ""
		if ns != nil && ne != nil {
			got = fmt.Sprintf("%dx%d", *ns, *ne)
		}
		if state != tc.state || got != tc.next {
			t.Errorf("%s: got (%q, %d), want (%q, %d)", tc.name, got, state, tc.next, tc.state)
		}
	}
}

func TestIntegrationStoreProgressListsAndSecrets(t *testing.T) {
	db, uid := openIntegrationTestDB(t)
	store := NewStore(db)
	ctx := context.Background()

	// Progress auto-completion at >= 90%.
	movieProg, err := store.UpsertProgress(ctx, ProgressItem{
		UserID:          uid,
		MediaID:         "tmdb:movie:603",
		MediaType:       "movie",
		PositionSeconds: 91,
		DurationSeconds: 100,
		Title:           "The Matrix",
	})
	if err != nil {
		t.Fatalf("upsert movie progress: %v", err)
	}
	if !movieProg.Completed {
		t.Fatalf("expected >=90%% movie progress to auto-complete")
	}

	// In-progress movie + completed serie episode should appear in Continue Watching,
	// whereas completed movie is excluded.
	_, err = store.UpsertProgress(ctx, ProgressItem{
		UserID:          uid,
		MediaID:         "tmdb:movie:157336",
		MediaType:       "movie",
		PositionSeconds: 1800,
		DurationSeconds: 7200,
		Title:           "Interstellar",
	})
	if err != nil {
		t.Fatalf("upsert in-progress movie: %v", err)
	}
	_, err = store.UpsertProgress(ctx, ProgressItem{
		UserID:          uid,
		MediaID:         "tmdb:serie:1396",
		MediaType:       "serie",
		Season:          1,
		Episode:         2,
		PositionSeconds: 2800,
		DurationSeconds: 3000,
		Title:           "Breaking Bad",
	})
	if err != nil {
		t.Fatalf("upsert serie episode: %v", err)
	}

	cw, err := store.ListContinueWatching(ctx, uid, 10)
	if err != nil {
		t.Fatalf("list continue watching: %v", err)
	}
	if len(cw) != 2 {
		t.Fatalf("continue watching len = %d, want 2 (in-progress movie + serie)", len(cw))
	}

	// Default lists + custom list + protection against deleting system lists.
	lists, err := store.ListUserLists(ctx, uid)
	if err != nil {
		t.Fatalf("list user lists: %v", err)
	}
	if len(lists) != 2 {
		t.Fatalf("expected 2 default lists, got %d", len(lists))
	}
	watchlist, err := store.GetUserList(ctx, uid, "watchlist")
	if err != nil {
		t.Fatalf("get watchlist by slug: %v", err)
	}
	if err := store.DeleteUserList(ctx, uid, watchlist.ID); !errors.Is(err, ErrProtectedList) {
		t.Fatalf("expected ErrProtectedList deleting watchlist, got %v", err)
	}

	col, err := store.CreateCustomList(ctx, uid, "Bilim Kurgu Klasikleri")
	if err != nil {
		t.Fatalf("create custom list: %v", err)
	}
	if err := store.UpsertListItem(ctx, col.ID, ListItem{
		MediaID:   "tmdb:movie:603",
		MediaType: "movie",
		TMDBID:    603,
		Title:     "The Matrix",
		Year:      "1999",
	}); err != nil {
		t.Fatalf("upsert list item: %v", err)
	}
	if err := store.UpsertListItem(ctx, watchlist.ID, ListItem{
		MediaID:   "tmdb:movie:603",
		MediaType: "movie",
		TMDBID:    603,
		Title:     "The Matrix",
	}); err != nil {
		t.Fatalf("upsert watchlist item: %v", err)
	}

	inWL, isW, colIDs, err := store.GetMediaListMembership(ctx, uid, "tmdb:movie:603")
	if err != nil {
		t.Fatalf("membership: %v", err)
	}
	if !inWL || !isW || len(colIDs) != 1 || colIDs[0] != col.ID {
		t.Fatalf("membership = (%v, %v, %v), want (true, true, [%d])", inWL, isW, colIDs, col.ID)
	}

	// Save integration then update with empty secret fields -> preserves secrets!
	st, err := store.SaveIntegration(ctx, uid, ProviderTrakt, IntegrationSaveInput{
		APIKey:      "trakt-client-id-123456",
		APISecret:   "trakt-secret-abcdef",
		AccessToken: "trakt-access-token-xyz987",
	})
	if err != nil {
		t.Fatalf("save integration: %v", err)
	}
	if !st.Connected || !st.HasAPISecret || !st.HasAccessToken {
		t.Fatalf("unexpected status after save: %+v", st)
	}
	if strings.Contains(st.APIKeyMasked, "trakt-client-id-123456") || strings.Contains(st.AccessTokenMasked, "trakt-access-token-xyz987") {
		t.Fatalf("status leaked raw secret: %+v", st)
	}

	disabled := false
	st2, err := store.SaveIntegration(ctx, uid, ProviderTrakt, IntegrationSaveInput{
		Enabled: &disabled,
	})
	if err != nil {
		t.Fatalf("update enabled only: %v", err)
	}
	if st2.Enabled || !st2.HasAPISecret || !st2.HasAccessToken {
		t.Fatalf("blank secret update did not preserve secrets: %+v", st2)
	}
	rawCfg, err := store.GetIntegration(ctx, uid, ProviderTrakt)
	if err != nil || rawCfg == nil || rawCfg.AccessToken != "trakt-access-token-xyz987" {
		t.Fatalf("stored access token lost after partial update: %+v", rawCfg)
	}
}

func TestIntegrationTraktClientAndSync(t *testing.T) {
	var scrobbleHits atomic.Int32
	var watchlistPushHits atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/users/settings":
			if r.Header.Get("trakt-api-key") != "trakt-cid-123" || r.Header.Get("Authorization") != "Bearer trakt-tok-999" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte(`{"user":{"username":"neo_trakt"}}`))
		case "/sync/last_activities":
			_, _ = w.Write([]byte(`{"all":"1","lists":{"updated_at":"1"}}`))
		case "/sync/watched/shows":
			w.Header().Set("X-Pagination-Page-Count", "1")
			_, _ = w.Write([]byte(`[]`))
		case "/sync/watched/movies", "/sync/history":
			w.Header().Set("X-Pagination-Page-Count", "1")
			if r.Method == http.MethodPost {
				w.WriteHeader(http.StatusCreated)
				_, _ = w.Write([]byte(`{"added":{"movies":1}}`))
				return
			}
			_, _ = w.Write([]byte(`[
				{"type":"movie","movie":{"title":"Inception","year":2010,"ids":{"tmdb":27205,"imdb":"tt1375666"}}}
			]`))
		case "/sync/watchlist":
			w.Header().Set("X-Pagination-Page-Count", "1")
			if r.Method == http.MethodPost {
				watchlistPushHits.Add(1)
				w.WriteHeader(http.StatusCreated)
				_, _ = w.Write([]byte(`{"added":{"movies":1}}`))
				return
			}
			_, _ = w.Write([]byte(`[
				{"type":"show","show":{"title":"Severance","year":2022,"ids":{"tmdb":95396,"imdb":"tt11280740"}}}
			]`))
		case "/users/me/lists":
			_, _ = w.Write([]byte(`[{"name":"Cyberpunk Favorites","ids":{"trakt":77,"slug":"cyberpunk-favorites"}}]`))
		case "/users/me/lists/cyberpunk-favorites/items":
			_, _ = w.Write([]byte(`[
				{"type":"movie","movie":{"title":"Blade Runner 2049","year":2017,"ids":{"tmdb":335984}}}
			]`))
		case "/scrobble/pause", "/scrobble/stop":
			scrobbleHits.Add(1)
			_, _ = w.Write([]byte(`{"action":"pause"}`))
		case "/oauth/device/code":
			_, _ = w.Write([]byte(`{"device_code":"dev-code-1","user_code":"ABCD-1234","verification_url":"https://trakt.tv/activate","expires_in":600,"interval":5}`))
		case "/oauth/device/token":
			_, _ = w.Write([]byte(`{"access_token":"trakt-tok-999","refresh_token":"trakt-ref-111"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	db, uid := openIntegrationTestDB(t)
	svc := NewService(db)
	svc.Trakt.BaseURL = srv.URL
	ctx := context.Background()

	// Device OAuth flow.
	dc, err := svc.StartDeviceAuth(ctx, uid, ProviderTrakt, "trakt-cid-123", "trakt-sec-456")
	if err != nil {
		t.Fatalf("StartDeviceAuth: %v", err)
	}
	if dc.UserCode != "ABCD-1234" || dc.DeviceCode != "dev-code-1" {
		t.Fatalf("unexpected device code: %+v", dc)
	}
	pollRes, pollStatus, err := svc.PollDeviceAuth(ctx, uid, ProviderTrakt, dc.DeviceCode, "", "")
	if err != nil {
		t.Fatalf("PollDeviceAuth: %v", err)
	}
	if pollRes.Status != "authorized" || pollRes.Username != "neo_trakt" || !pollStatus.Connected {
		t.Fatalf("unexpected poll result: %+v / %+v", pollRes, pollStatus)
	}

	// Full sync.
	status, summary, err := svc.SyncProvider(ctx, uid, ProviderTrakt)
	if err != nil {
		t.Fatalf("SyncProvider trakt: %v", err)
	}
	if summary.ContinueWatching != 0 || summary.Watched != 1 || summary.Watchlist != 1 || summary.Collections != 1 || summary.CollectionItems != 1 {
		t.Fatalf("unexpected trakt summary: %+v", summary)
	}
	if status.Username != "neo_trakt" || status.LastSyncAt == nil || status.LastError != "" {
		t.Fatalf("unexpected trakt status after sync: %+v", status)
	}

	// Verify synced collection exists in DB.
	lists, err := svc.Store.ListUserLists(ctx, uid)
	if err != nil {
		t.Fatalf("ListUserLists: %v", err)
	}
	foundCol := false
	for _, l := range lists {
		if l.Source == SourceTrakt && l.Name == "Cyberpunk Favorites" && l.ItemCount == 1 {
			foundCol = true
		}
	}
	if !foundCol {
		t.Fatalf("synced Trakt collection not found in %+v", lists)
	}

	if scrobbleHits.Load() != 0 || watchlistPushHits.Load() != 0 {
		t.Fatalf("expected no immediate pushes, got %d / %d", scrobbleHits.Load(), watchlistPushHits.Load())
	}
}

func TestIntegrationSimklClientAndSync(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasPrefix(r.URL.Path, "/sync/") && r.Header.Get("simkl-api-key") != "simkl-cid-abc" {
			t.Error("wrong SIMKL app")
		}
		switch r.URL.Path {
		case "/oauth2/device":
			if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/x-www-form-urlencoded") {
				w.WriteHeader(http.StatusUnsupportedMediaType)
				return
			}
			if err := r.ParseForm(); err != nil || r.Form.Get("client_id") != "simkl-cid-abc" || r.Form.Get("scope") != defaultSimklOAuthScope {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_, _ = w.Write([]byte(`{"device_code":"d1","user_code":"PIN99","verification_uri":"https://simkl.com/pin","expires_in":900,"interval":5}`))
		case "/oauth2/token":
			if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/x-www-form-urlencoded") {
				w.WriteHeader(http.StatusUnsupportedMediaType)
				return
			}
			if err := r.ParseForm(); err != nil ||
				r.Form.Get("grant_type") != "urn:ietf:params:oauth:grant-type:device_code" ||
				r.Form.Get("client_id") != "simkl-cid-abc" || r.Form.Get("client_secret") != "simkl-sec-abc" || r.Form.Get("device_code") != "d1" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_, _ = w.Write([]byte(`{"access_token":"simkl-tok-777","refresh_token":"simkl-ref-777","expires_in":604800}`))
		case "/users/settings":
			_, _ = w.Write([]byte(`{"user":{"name":"simkl_user"},"account":{"id":42}}`))
		case "/sync/activities":
			_, _ = w.Write([]byte(`{"all":"1"}`))
		case "/sync/all-items/movies":
			_, _ = w.Write([]byte(`{"movies":[{"status":"completed","movie":{"title":"Dune","ids":{"tmdb":"438631"}}},{"status":"plantowatch","movie":{"title":"Arrival","ids":{"tmdb":329865}}}]}`))
		case "/sync/all-items/shows":
			_, _ = w.Write([]byte(`{"shows":[{"status":"watching","last_watched":"S01E04","show":{"title":"Dark","ids":{"tmdb":70523}}}]}`))
		case "/sync/all-items/anime":
			_, _ = w.Write([]byte(`{"anime":[{"status":"watching","last_watched":"S02E08","show":{"title":"Attack on Titan","ids":{"tmdb":"1429"}}},{"status":"plantowatch","show":{"title":"Frieren","ids":{"tmdb":209867}}}]}`))
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer srv.Close()

	db, uid := openIntegrationTestDB(t)
	svc := NewService(db)
	svc.Store.SetClients(ClientCredentials{}, ClientCredentials{"server", "secret"})
	svc.Simkl.BaseURL = srv.URL
	ctx := context.Background()

	dc, err := svc.StartDeviceAuth(ctx, uid, ProviderSimkl, "simkl-cid-abc", "simkl-sec-abc")
	if err != nil {
		t.Fatalf("StartDeviceAuth simkl: %v", err)
	}
	if dc.UserCode != "PIN99" || dc.DeviceCode != "d1" || dc.VerificationURL != "https://simkl.com/pin" {
		t.Fatalf("unexpected device code response: %+v", dc)
	}

	pollRes, _, err := svc.PollDeviceAuth(ctx, uid, ProviderSimkl, dc.DeviceCode, "", "")
	if err != nil || pollRes.Status != "authorized" {
		t.Fatalf("PollDeviceAuth simkl failed: %+v err=%v", pollRes, err)
	}

	status, summary, err := svc.SyncProvider(ctx, uid, ProviderSimkl)
	if err != nil {
		t.Fatalf("SyncProvider simkl: %v", err)
	}
	if status.Username != "simkl_user" {
		t.Fatalf("username = %q, want simkl_user", status.Username)
	}
	if summary.ContinueWatching != 0 || summary.Watched != 1 || summary.Watchlist != 2 {
		t.Fatalf("unexpected simkl summary: %+v", summary)
	}

	// Summary markers do not identify per-episode watches or playback positions.
	for _, id := range []string{"tmdb:anime:1429", "tmdb:serie:70523"} {
		rows, err := svc.Store.GetMediaProgress(ctx, uid, id)
		if err != nil || len(rows) != 0 {
			t.Fatal(rows, err)
		}
		watched, err := svc.Store.ListWatched(ctx, uid, id)
		if err != nil || len(watched) != 0 {
			t.Fatal(watched, err)
		}
	}
}

func TestIntegrationMDBListClientAndSync(t *testing.T) {
	secretKey := "mdblist-secret-key-998877"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("apikey") != secretKey {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/user":
			w.Header().Set("X-RateLimit-Limit", "100")
			w.Header().Set("X-RateLimit-Remaining", "0")
			w.Header().Set("X-RateLimit-Reset", "1893456000")
			_, _ = w.Write([]byte(`{"username":"mdblist_fan","user_id":123}`))
		case "/watchlist/items":
			_, _ = w.Write([]byte(`{
				"movies":[{"id":603,"imdb_id":"tt0133093","title":"The Matrix","release_year":1999,"mediatype":"movie"}],
				"shows":[{"id":1396,"imdb_id":"tt0903747","title":"Breaking Bad","release_year":2008,"mediatype":"show"}]
			}`))
		case "/lists/user":
			_, _ = w.Write([]byte(`[
				{"id":501,"name":"Top Sci-Fi 2026","slug":"top-sci-fi-2026"},
				{"id":502,"name":"Weekend Mini Series","slug":"weekend-mini-series"}
			]`))
		case "/lists/501/items":
			_, _ = w.Write([]byte(`{
				"movies":[{"id":157336,"title":"Interstellar","release_year":2014,"mediatype":"movie"}]
			}`))
		case "/lists/502/items":
			_, _ = w.Write([]byte(`[
				{"tmdbid":87108,"title":"Chernobyl","year":2019,"mediatype":"show"}
			]`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	db, uid := openIntegrationTestDB(t)
	svc := NewService(db)
	svc.MDBList.BaseURL = srv.URL
	ctx := context.Background()

	if _, err := svc.Store.SaveIntegration(ctx, uid, ProviderMDBList, IntegrationSaveInput{
		APIKey: secretKey,
	}); err != nil {
		t.Fatalf("save mdblist: %v", err)
	}

	for _, p := range []string{"trakt", "simkl"} {
		if _, err := svc.Store.SaveIntegration(ctx, uid, p, IntegrationSaveInput{APIKey: "id", AccessToken: "access"}); err != nil {
			t.Fatal(err)
		}
	}
	status, summary, err := svc.SyncProvider(ctx, uid, ProviderMDBList)
	if err != nil {
		t.Fatalf("SyncProvider mdblist: %v", err)
	}
	var echoed int
	if err = db.Get(&echoed, "SELECT count(*) FROM sync_outbox"); err != nil || echoed != 0 {
		t.Fatal(echoed, err)
	}
	if status.Username != "mdblist_fan" || summary.Watchlist != 2 || summary.Collections != 2 || summary.CollectionItems != 2 {
		t.Fatalf("unexpected mdblist sync: status=%+v summary=%+v", status, summary)
	}

	var quota bool
	if err = db.Get(&quota, `SELECT quota_limit=100 AND quota_remaining=0 AND quota_reset_at='2030-01-01T00:00:00Z' FROM integration_sync_state WHERE user_id=? AND provider='mdblist'`, uid); err != nil || !quota {
		t.Fatal(quota, err)
	}
	lists, err := svc.Store.ListUserLists(ctx, uid)
	if err != nil {
		t.Fatalf("ListUserLists: %v", err)
	}
	mdbCols := 0
	for _, l := range lists {
		if l.Source == SourceMDBList && l.Kind == KindCollection {
			mdbCols++
		}
	}
	if mdbCols != 2 {
		t.Fatalf("expected 2 synced mdblist collections, got %d", mdbCols)
	}
}

func TestOAuthStateStoreSingleUseExpiryCapacityAndPKCE(t *testing.T) {
	now := time.Date(2026, 11, 25, 18, 0, 0, 0, time.UTC)
	store := NewOAuthStateStore(10*time.Minute, 3)
	store.nowFn = func() time.Time { return now }

	state, challenge, err := store.Create(42, ProviderSimkl, "https://movie.example/api/auth/callback/simkl", true)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if state == "" || challenge == "" {
		t.Fatalf("expected non-empty state and PKCE challenge")
	}

	pending, err := store.Consume(state, ProviderSimkl)
	if err != nil {
		t.Fatalf("Consume valid state: %v", err)
	}
	if pending.UserID != 42 || pending.Provider != ProviderSimkl || pending.CodeVerifier == "" {
		t.Fatalf("unexpected pending state: %+v", pending)
	}
	sum := sha256.Sum256([]byte(pending.CodeVerifier))
	wantChallenge := base64.RawURLEncoding.EncodeToString(sum[:])
	if challenge != wantChallenge {
		t.Fatalf("PKCE challenge = %q, want %q", challenge, wantChallenge)
	}

	// Replay must fail!
	if _, err := store.Consume(state, ProviderSimkl); !errors.Is(err, ErrInvalidOAuthState) {
		t.Fatalf("replayed state returned err=%v, want ErrInvalidOAuthState", err)
	}

	// Provider mismatch fails AND consumes state so replay also fails.
	stMismatch, _, err := store.Create(42, ProviderTrakt, "https://movie.example/api/auth/callback/trakt", false)
	if err != nil {
		t.Fatalf("Create mismatch: %v", err)
	}
	if _, err := store.Consume(stMismatch, ProviderSimkl); !errors.Is(err, ErrInvalidOAuthState) {
		t.Fatalf("provider mismatch err=%v, want ErrInvalidOAuthState", err)
	}
	if _, err := store.Consume(stMismatch, ProviderTrakt); !errors.Is(err, ErrInvalidOAuthState) {
		t.Fatalf("expected mismatch consumption to prevent replay, got err=%v", err)
	}

	// Expiry check.
	stExp, _, _ := store.Create(42, ProviderTrakt, "https://movie.example/api/auth/callback/trakt", false)
	now = now.Add(11 * time.Minute)
	if _, err := store.Consume(stExp, ProviderTrakt); !errors.Is(err, ErrInvalidOAuthState) {
		t.Fatalf("expired state err=%v, want ErrInvalidOAuthState", err)
	}

	// Capacity cap evicts oldest entry.
	s1, _, _ := store.Create(1, ProviderTrakt, "https://a/cb", false)
	now = now.Add(time.Second)
	s2, _, _ := store.Create(2, ProviderTrakt, "https://a/cb", false)
	now = now.Add(time.Second)
	s3, _, _ := store.Create(3, ProviderTrakt, "https://a/cb", false)
	now = now.Add(time.Second)
	s4, _, _ := store.Create(4, ProviderTrakt, "https://a/cb", false)

	if _, err := store.Consume(s1, ProviderTrakt); !errors.Is(err, ErrInvalidOAuthState) {
		t.Fatalf("expected oldest entry s1 to be evicted, got err=%v", err)
	}
	for _, s := range []string{s2, s3, s4} {
		if _, err := store.Consume(s, ProviderTrakt); err != nil {
			t.Fatalf("expected recent entry to remain valid, got err=%v", err)
		}
	}
}

func TestOAuthSimklPKCEFlowAndDefaultExpiry(t *testing.T) {
	var capturedChallenge string
	var capturedVerifier string
	var revokeHits atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/oauth2/token":
			if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/x-www-form-urlencoded") {
				w.WriteHeader(http.StatusUnsupportedMediaType)
				return
			}
			if err := r.ParseForm(); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if r.Form.Get("grant_type") != "authorization_code" ||
				r.Form.Get("code") != "simkl-auth-code-1" ||
				r.Form.Get("client_id") != "simkl-cid-1" ||
				r.Form.Get("client_secret") != "simkl-sec-1" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			capturedVerifier = r.Form.Get("code_verifier")
			// Omit expires_in to verify 7-day SIMKL Auth V2 default!
			_, _ = w.Write([]byte(`{"access_token":"simkl-v2-access-1","refresh_token":"simkl-v2-refresh-1","token_type":"bearer"}`))
		case "/users/settings":
			if r.Header.Get("Authorization") != "Bearer simkl-v2-access-1" || r.Header.Get("simkl-api-key") != "simkl-cid-1" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte(`{"user":{"name":"simkl_oauth_user"}}`))
		case "/oauth2/revoke":
			if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/x-www-form-urlencoded") || r.Header.Get("Authorization") != "" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if err := r.ParseForm(); err != nil || r.Form.Get("token") != "simkl-v2-access-1" || r.Form.Get("client_id") != "simkl-cid-1" || r.Form.Get("client_secret") != "simkl-sec-1" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			revokeHits.Add(1)
			w.WriteHeader(http.StatusInternalServerError) // even if revoke fails, local delete must succeed
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	db, uid := openIntegrationTestDB(t)
	svc := NewService(db)
	svc.Store.SetClients(ClientCredentials{}, ClientCredentials{"server", "secret"})
	svc.Simkl.BaseURL = srv.URL
	svc.OAuthStates = NewOAuthStateStore(10*time.Minute, 64)
	ctx := context.Background()

	// EmptyStatus defaults Enabled=true.
	empty := EmptyStatus(ProviderSimkl)
	if !empty.Enabled || empty.Configured || empty.Connected {
		t.Fatalf("unexpected EmptyStatus: %+v", empty)
	}

	start, err := svc.StartOAuth(ctx, uid, ProviderSimkl, "simkl-cid-1", "simkl-sec-1", "https://app.example.com/api/auth/callback/simkl")
	if err != nil {
		t.Fatalf("StartOAuth simkl: %v", err)
	}
	u, err := url.Parse(start.AuthorizeURL)
	if err != nil {
		t.Fatalf("parse authorize URL: %v", err)
	}
	if u.Host != "simkl.com" || u.Path != "/oauth2/authorize" {
		t.Fatalf("unexpected SIMKL authorize URL: %s", start.AuthorizeURL)
	}
	q := u.Query()
	capturedChallenge = q.Get("code_challenge")
	if q.Get("code_challenge_method") != "S256" || capturedChallenge == "" || q.Get("state") == "" || q.Get("scope") != defaultSimklOAuthScope {
		t.Fatalf("missing PKCE/state/scope params in %s", start.AuthorizeURL)
	}

	st, err := svc.CompleteOAuthCallback(ctx, ProviderSimkl, "simkl-auth-code-1", q.Get("state"))
	if err != nil {
		t.Fatalf("CompleteOAuthCallback simkl: %v", err)
	}
	if !st.Connected || !st.Enabled || !st.HasRefreshToken || st.Username != "simkl_oauth_user" || st.TokenExpiresAt == nil {
		t.Fatalf("unexpected SIMKL status after OAuth callback: %+v", st)
	}
	// Verify PKCE verifier matched the challenge sent to authorize URL.
	sum := sha256.Sum256([]byte(capturedVerifier))
	if base64.RawURLEncoding.EncodeToString(sum[:]) != capturedChallenge {
		t.Fatalf("code_verifier did not match code_challenge")
	}
	// Verify 7-day default TTL (~6..8 days from now).
	ttl := time.Until(*st.TokenExpiresAt)
	if ttl < 6*24*time.Hour || ttl > 8*24*time.Hour {
		t.Fatalf("SIMKL default token TTL = %v, want ~7d", ttl)
	}

	// Best-effort revoke + delete succeeds even when upstream returns 500.
	if err := svc.RevokeAndDeleteIntegration(ctx, uid, ProviderSimkl); err != nil {
		t.Fatalf("RevokeAndDeleteIntegration: %v", err)
	}
	if revokeHits.Load() != 1 {
		t.Fatalf("expected 1 revoke attempt, got %d", revokeHits.Load())
	}
	cfg, err := svc.Store.GetIntegration(ctx, uid, ProviderSimkl)
	if err != nil || cfg == nil || cfg.APIKey != "simkl-cid-1" || cfg.APISecret != "simkl-sec-1" || cfg.AccessToken != "" || cfg.RefreshToken != "" {
		t.Fatal("disconnect should preserve only the app")
	}
}

func TestOAuthTraktAutoRefreshConcurrencyAndBackgroundKeeper(t *testing.T) {
	var mu sync.Mutex
	activeAccess := "trakt-expired-access"
	activeRefresh := "trakt-refresh-v1"
	refreshCount := 0
	doubleSpent := false

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/oauth/token":
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["grant_type"] != "refresh_token" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			// Small delay to amplify concurrency race if locking were broken.
			time.Sleep(25 * time.Millisecond)
			mu.Lock()
			defer mu.Unlock()
			if body["refresh_token"] != activeRefresh {
				doubleSpent = true
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
				return
			}
			refreshCount++
			activeAccess = "trakt-fresh-access-v" + string(rune('0'+refreshCount))
			activeRefresh = "trakt-refresh-v" + string(rune('1'+refreshCount))
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token":  activeAccess,
				"refresh_token": activeRefresh,
				"token_type":    "bearer",
				"expires_in":    86400,
			})
		case "/users/settings":
			mu.Lock()
			want := "Bearer " + activeAccess
			mu.Unlock()
			if r.Header.Get("Authorization") != want || want == "Bearer trakt-expired-access" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte(`{"user":{"username":"trakt_refreshed"}}`))
		case "/sync/last_activities":
			mu.Lock()
			want := "Bearer " + activeAccess
			mu.Unlock()
			if r.Header.Get("Authorization") != want {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte(`{"all":"1"}`))
		case "/sync/watched/shows", "/sync/watched/movies", "/sync/watchlist", "/users/me/lists":
			mu.Lock()
			want := "Bearer " + activeAccess
			mu.Unlock()
			if r.Header.Get("Authorization") != want {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte(`[]`))
		case "/scrobble/pause", "/scrobble/stop":
			mu.Lock()
			want := "Bearer " + activeAccess
			mu.Unlock()
			if r.Header.Get("Authorization") != want {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte(`{"action":"pause"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	db, uid := openIntegrationTestDB(t)
	svc := NewService(db)
	svc.Trakt.BaseURL = srv.URL
	svc.refreshLocker = newTokenRefreshLocker()
	svc.Store.SetEncryptionKey(testSecretsKey) // rotation compares the stored, encrypted value
	ctx := context.Background()

	// Seed an expiring token (5 minutes left, inside 15m proactive window).
	soon := time.Now().UTC().Add(5 * time.Minute)
	_, err := svc.Store.SaveIntegration(ctx, uid, ProviderTrakt, IntegrationSaveInput{
		APIKey:         "trakt-cid",
		APISecret:      "trakt-sec",
		AccessToken:    "trakt-expired-access",
		RefreshToken:   "trakt-refresh-v1",
		TokenExpiresAt: &soon,
		RedirectURI:    "https://app.example.com/api/auth/callback/trakt",
	})
	if err != nil {
		t.Fatalf("SaveIntegration: %v", err)
	}

	// Fire 6 concurrent EnsureValidToken calls -> mutex must serialize them so
	// ONLY ONE refresh occurs and Trakt's rotating refresh token is NEVER double-spent!
	var wg sync.WaitGroup
	errs := make(chan error, 6)
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			cfg, err := svc.EnsureValidToken(ctx, uid, ProviderTrakt, false)
			if err != nil {
				errs <- err
				return
			}
			if cfg.AccessToken == "trakt-expired-access" {
				errs <- errors.New("returned stale access token")
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent EnsureValidToken error: %v", err)
	}
	if doubleSpent {
		t.Fatalf("concurrent refresh double-spent Trakt rotating refresh token")
	}
	if refreshCount != 1 {
		t.Fatalf("expected exactly 1 upstream refresh under contention, got %d", refreshCount)
	}

	// Now simulate a 401 on SyncProvider even when token_expires_at looks far in the future.
	farFuture := time.Now().UTC().Add(20 * time.Hour)
	_, _ = svc.Store.SaveIntegration(ctx, uid, ProviderTrakt, IntegrationSaveInput{
		AccessToken:    "revoked-by-upstream-token",
		TokenExpiresAt: &farFuture,
	})
	status, _, err := svc.SyncProvider(ctx, uid, ProviderTrakt)
	if err != nil {
		t.Fatalf("SyncProvider should have auto-refreshed on 401 and retried once, got err=%v", err)
	}
	if status.Username != "trakt_refreshed" || status.LastError != "" {
		t.Fatalf("unexpected status after 401 retry: %+v", status)
	}

	// Background token keeper refreshes tokens expiring within 24h.
	expiringIn5h := time.Now().UTC().Add(5 * time.Hour)
	_, _ = svc.Store.SaveIntegration(ctx, uid, ProviderTrakt, IntegrationSaveInput{
		TokenExpiresAt: &expiringIn5h,
	})
	refreshed, failed := svc.RefreshExpiringTokens(ctx, 24*time.Hour)
	if refreshed != 1 || failed != 0 {
		t.Fatalf("RefreshExpiringTokens = (%d, %d), want (1, 0)", refreshed, failed)
	}
}
