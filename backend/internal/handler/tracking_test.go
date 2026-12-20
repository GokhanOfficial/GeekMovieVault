package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jmoiron/sqlx"

	"geekmovievault/internal/catalog"
	"geekmovievault/internal/integrations"
)

func withMockIntegrationFactory(t *testing.T, fn func(db *sqlx.DB) *integrations.Service) {
	t.Helper()
	trackingServiceFactoryMu.Lock()
	prev := trackingServiceFactory
	trackingServiceFactory = fn
	trackingServiceFactoryMu.Unlock()
	t.Cleanup(func() {
		trackingServiceFactoryMu.Lock()
		trackingServiceFactory = prev
		trackingServiceFactoryMu.Unlock()
	})
}

func TestTrackingRequiresAuthentication(t *testing.T) {
	h, _ := newTestHandler(t)

	cases := []struct {
		name string
		rec  *httptest.ResponseRecorder
	}{
		{"continue-watching", doGet(h.GetContinueWatching, "/api/user/continue-watching")},
		{"get-progress", doGet(h.GetMediaProgress, "/api/user/progress/tmdb:movie:603", withPathValue("mediaID", "tmdb:movie:603"))},
		{"upsert-progress", doRequest(h.UpsertProgress, http.MethodPut, "/api/user/progress", `{"media_id":"tmdb:movie:603"}`)},
		{"delete-progress", doRequest(h.DeleteProgress, http.MethodDelete, "/api/user/progress/tmdb:movie:603", "", withPathValue("mediaID", "tmdb:movie:603"))},
		{"media-status", doGet(h.GetMediaTrackingStatus, "/api/user/media/tmdb:movie:603/status", withPathValue("mediaID", "tmdb:movie:603"))},
		{"list-lists", doGet(h.ListUserLists, "/api/user/lists")},
		{"list-items", doGet(h.GetUserListItems, "/api/user/lists/watchlist/items", withPathValue("listID", "watchlist"))},
		{"create-list", doRequest(h.CreateUserList, http.MethodPost, "/api/user/lists", `{"name":"Test"}`)},
		{"delete-list", doRequest(h.DeleteUserList, http.MethodDelete, "/api/user/lists/1", "", withPathValue("listID", "1"))},
		{"put-list-item", doRequest(h.PutUserListItem, http.MethodPut, "/api/user/lists/watchlist/items", `{"media_id":"tmdb:movie:603"}`, withPathValue("listID", "watchlist"))},
		{"remove-list-item", doRequest(h.RemoveUserListItem, http.MethodDelete, "/api/user/lists/watchlist/items/tmdb:movie:603", "", withPathValue("listID", "watchlist"), withPathValue("mediaID", "tmdb:movie:603"))},
		{"list-integrations", doGet(h.ListIntegrations, "/api/user/integrations")},
		{"save-integration", doRequest(h.SaveIntegration, http.MethodPut, "/api/user/integrations/trakt", `{"api_key":"abc"}`, withPathValue("provider", "trakt"))},
		{"delete-integration", doRequest(h.DeleteIntegration, http.MethodDelete, "/api/user/integrations/trakt", "", withPathValue("provider", "trakt"))},
		{"sync-integration", doRequest(h.SyncIntegration, http.MethodPost, "/api/user/integrations/trakt/sync", "", withPathValue("provider", "trakt"))},
		{"device-code", doRequest(h.IntegrationDeviceCode, http.MethodPost, "/api/user/integrations/trakt/device-code", `{}`, withPathValue("provider", "trakt"))},
		{"device-poll", doRequest(h.IntegrationDevicePoll, http.MethodPost, "/api/user/integrations/trakt/device-poll", `{"device_code":"x"}`, withPathValue("provider", "trakt"))},
		{"oauth-start", doRequest(h.StartIntegrationOAuth, http.MethodPost, "/api/user/integrations/trakt/oauth/start", `{}`, withPathValue("provider", "trakt"))},
	}

	for _, tc := range cases {
		if tc.rec.Code != http.StatusUnauthorized {
			t.Errorf("%s: status = %d, want 401", tc.name, tc.rec.Code)
		}
	}
}

func TestTrackingProgressContinueWatchingAndNextEpisode(t *testing.T) {
	h, fake := newTestHandler(t)
	user := newUser(t, h.DB, "alice", false)

	// Configure fake catalog so S1 has 2 episodes and S2 starts at E1.
	fake.detailFn = func(_ context.Context, id catalog.ID) (catalog.Detail, error) {
		return catalog.Detail{
			MediaItem: catalog.MediaItem{ID: id.String(), Type: id.Type, Title: "Breaking Bad"},
			Seasons: []catalog.Season{
				{Number: 1, Episodes: []catalog.Episode{{Number: 1}, {Number: 2}}},
				{Number: 2, Episodes: []catalog.Episode{{Number: 1}, {Number: 2}}},
			},
		}, nil
	}

	// 1. Upsert movie progress >= 90% -> auto-completes AND adds to watched list!
	rec := doRequest(h.UpsertProgress, http.MethodPut, "/api/user/progress", `{
		"media_id": "tmdb:movie:603",
		"media_type": "movie",
		"position_seconds": 7000,
		"duration_seconds": 7500,
		"title": "The Matrix",
		"poster": "/matrix.jpg"
	}`, withUser(&user))
	statusIs(t, rec, http.StatusOK)
	var upsertMovie struct {
		Item integrations.ProgressItem `json:"item"`
	}
	decode(t, rec, &upsertMovie)
	if !upsertMovie.Item.Completed {
		t.Fatalf("expected movie >=90%% to auto-complete")
	}

	// Verify movie is now marked watched in status endpoint.
	stRec := doGet(h.GetMediaTrackingStatus, "/api/user/media/tmdb:movie:603/status",
		withUser(&user), withPathValue("mediaID", "tmdb:movie:603"))
	statusIs(t, stRec, http.StatusOK)
	stMap := decodeMap(t, stRec)
	if stMap["is_watched"] != true {
		t.Fatalf("expected completed movie to be in watched list, got %+v", stMap)
	}

	// 2. Upsert completed season-1 finale episode -> next_season=2, next_episode=1.
	rec = doRequest(h.UpsertProgress, http.MethodPut, "/api/user/progress", `{
		"media_id": "tmdb:serie:1396",
		"media_type": "serie",
		"season": 1,
		"episode": 2,
		"position_seconds": 2800,
		"duration_seconds": 3000,
		"title": "Breaking Bad"
	}`, withUser(&user))
	statusIs(t, rec, http.StatusOK)

	// 3. Upsert in-progress movie.
	rec = doRequest(h.UpsertProgress, http.MethodPut, "/api/user/progress", `{
		"media_id": "tmdb:movie:157336",
		"media_type": "movie",
		"position_seconds": 1200,
		"duration_seconds": 7200,
		"title": "Interstellar"
	}`, withUser(&user))
	statusIs(t, rec, http.StatusOK)

	// 4. Continue watching should return Interstellar + Breaking Bad (with next S2E1), NOT completed Matrix.
	cwRec := doGet(h.GetContinueWatching, "/api/user/continue-watching", withUser(&user))
	statusIs(t, cwRec, http.StatusOK)
	var cwOut struct {
		Items []integrations.ProgressItem `json:"items"`
	}
	decode(t, cwRec, &cwOut)
	if len(cwOut.Items) != 2 {
		t.Fatalf("continue watching len = %d, want 2: %+v", len(cwOut.Items), cwOut.Items)
	}
	var foundSerie bool
	for _, it := range cwOut.Items {
		if it.MediaID == "tmdb:movie:603" {
			t.Fatalf("completed movie should not appear in continue watching")
		}
		if it.MediaID == "tmdb:serie:1396" {
			foundSerie = true
			if it.NextSeason == nil || it.NextEpisode == nil || *it.NextSeason != 2 || *it.NextEpisode != 1 {
				t.Fatalf("expected next episode S2E1, got %v / %v", it.NextSeason, it.NextEpisode)
			}
		}
	}
	if !foundSerie {
		t.Fatalf("expected Breaking Bad in continue watching")
	}

	// 5. GetMediaProgress returns rows + latest + next episode.
	mpRec := doGet(h.GetMediaProgress, "/api/user/progress/tmdb:serie:1396",
		withUser(&user), withPathValue("mediaID", "tmdb:serie:1396"))
	statusIs(t, mpRec, http.StatusOK)
	var mpOut struct {
		Items       []integrations.ProgressItem `json:"items"`
		Latest      *integrations.ProgressItem  `json:"latest"`
		NextSeason  *int                        `json:"next_season"`
		NextEpisode *int                        `json:"next_episode"`
	}
	decode(t, mpRec, &mpOut)
	if len(mpOut.Items) != 1 || mpOut.Latest == nil || mpOut.NextSeason == nil || *mpOut.NextSeason != 2 || *mpOut.NextEpisode != 1 {
		t.Fatalf("unexpected GetMediaProgress: %+v", mpOut)
	}

	// 6. DeleteProgress removes the row.
	delRec := doRequest(h.DeleteProgress, http.MethodDelete, "/api/user/progress/tmdb:serie:1396?season=1&episode=2",
		"", withUser(&user), withPathValue("mediaID", "tmdb:serie:1396"))
	statusIs(t, delRec, http.StatusOK)
	delMap := decodeMap(t, delRec)
	if delMap["deleted"].(float64) != 1 {
		t.Fatalf("expected deleted=1, got %+v", delMap)
	}
}

func TestTrackingUserListsCRUDAndIsolation(t *testing.T) {
	h, _ := newTestHandler(t)
	alice := newUser(t, h.DB, "alice", false)
	bob := newUser(t, h.DB, "bob", false)

	// Default lists are created automatically.
	rec := doGet(h.ListUserLists, "/api/user/lists", withUser(&alice))
	statusIs(t, rec, http.StatusOK)
	var listResp struct {
		Lists []integrations.UserList `json:"lists"`
	}
	decode(t, rec, &listResp)
	if len(listResp.Lists) != 2 {
		t.Fatalf("expected 2 default lists, got %d", len(listResp.Lists))
	}

	// Create custom collection.
	cRec := doRequest(h.CreateUserList, http.MethodPost, "/api/user/lists",
		`{"name":"Hafta Sonu Filmleri"}`, withUser(&alice))
	statusIs(t, cRec, http.StatusCreated)
	var created struct {
		List integrations.UserList `json:"list"`
	}
	decode(t, cRec, &created)
	colID := strconv.Itoa(created.List.ID)

	// Add item to watchlist by slug and to custom collection by numeric ID.
	putWL := doRequest(h.PutUserListItem, http.MethodPut, "/api/user/lists/watchlist/items",
		`{"media_id":"tmdb:movie:603","title":"The Matrix","year":"1999"}`,
		withUser(&alice), withPathValue("listID", "watchlist"))
	statusIs(t, putWL, http.StatusOK)

	putCol := doRequest(h.PutUserListItem, http.MethodPut, "/api/user/lists/"+colID+"/items",
		`{"media_id":"tmdb:movie:603","title":"The Matrix","year":"1999"}`,
		withUser(&alice), withPathValue("listID", colID))
	statusIs(t, putCol, http.StatusOK)

	// Bob cannot read or delete Alice's custom collection.
	bobRead := doGet(h.GetUserListItems, "/api/user/lists/"+colID+"/items",
		withUser(&bob), withPathValue("listID", colID))
	statusIs(t, bobRead, http.StatusNotFound)

	bobDel := doRequest(h.DeleteUserList, http.MethodDelete, "/api/user/lists/"+colID,
		"", withUser(&bob), withPathValue("listID", colID))
	statusIs(t, bobDel, http.StatusNotFound)

	// Alice cannot delete system watchlist.
	delSys := doRequest(h.DeleteUserList, http.MethodDelete, "/api/user/lists/watchlist",
		"", withUser(&alice), withPathValue("listID", "watchlist"))
	statusIs(t, delSys, http.StatusBadRequest)

	// Status endpoint reflects watchlist + collection membership.
	stRec := doGet(h.GetMediaTrackingStatus, "/api/user/media/tmdb:movie:603/status",
		withUser(&alice), withPathValue("mediaID", "tmdb:movie:603"))
	statusIs(t, stRec, http.StatusOK)
	var stOut struct {
		InWatchlist   bool  `json:"in_watchlist"`
		IsWatched     bool  `json:"is_watched"`
		CollectionIDs []int `json:"collection_ids"`
	}
	decode(t, stRec, &stOut)
	if !stOut.InWatchlist || stOut.IsWatched || len(stOut.CollectionIDs) != 1 || stOut.CollectionIDs[0] != created.List.ID {
		t.Fatalf("unexpected media tracking status: %+v", stOut)
	}

	// Remove item from watchlist and delete custom collection.
	rmRec := doRequest(h.RemoveUserListItem, http.MethodDelete, "/api/user/lists/watchlist/items/tmdb:movie:603",
		"", withUser(&alice), withPathValue("listID", "watchlist"), withPathValue("mediaID", "tmdb:movie:603"))
	statusIs(t, rmRec, http.StatusOK)

	delCol := doRequest(h.DeleteUserList, http.MethodDelete, "/api/user/lists/"+colID,
		"", withUser(&alice), withPathValue("listID", colID))
	statusIs(t, delCol, http.StatusOK)
}

func TestTrackingIntegrationsEndpointsMaskSecretsAndSync(t *testing.T) {
	var pushCalls atomic.Int32
	traktSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/oauth/device/code":
			_, _ = w.Write([]byte(`{"device_code":"dev123","user_code":"CODE-99","verification_url":"https://trakt.tv/activate","expires_in":600,"interval":5}`))
		case "/oauth/device/token":
			_, _ = w.Write([]byte(`{"access_token":"raw-trakt-access-9999","refresh_token":"raw-trakt-refresh-8888"}`))
		case "/users/settings":
			_, _ = w.Write([]byte(`{"user":{"username":"trakt_tester"}}`))
		case "/sync/last_activities":
			_, _ = w.Write([]byte(`{"all":"1"}`))
		case "/sync/watched/shows":
			w.Header().Set("X-Pagination-Page-Count", "1")
			_, _ = w.Write([]byte(`[]`))
		case "/sync/watched/movies":
			w.Header().Set("X-Pagination-Page-Count", "1")
			_, _ = w.Write([]byte(`[{"type":"movie","movie":{"title":"Dune","year":2021,"ids":{"tmdb":438631}}}]`))
		case "/sync/watchlist":
			w.Header().Set("X-Pagination-Page-Count", "1")
			if r.Method == http.MethodPost {
				pushCalls.Add(1)
				w.WriteHeader(http.StatusCreated)
				_, _ = w.Write([]byte(`{}`))
				return
			}
			_, _ = w.Write([]byte(`[]`))
		case "/users/me/lists":
			_, _ = w.Write([]byte(`[]`))
		case "/scrobble/pause", "/scrobble/stop":
			pushCalls.Add(1)
			_, _ = w.Write([]byte(`{}`))
		default:
			_, _ = w.Write([]byte(`[]`))
		}
	}))
	defer traktSrv.Close()

	withMockIntegrationFactory(t, func(db *sqlx.DB) *integrations.Service {
		svc := integrations.NewService(db)
		svc.Trakt.BaseURL = traktSrv.URL
		return svc
	})

	h, _ := newTestHandler(t)
	user := newUser(t, h.DB, "alice", false)

	// Invalid provider rejected.
	badRec := doRequest(h.SaveIntegration, http.MethodPut, "/api/user/integrations/unknown",
		`{"api_key":"abc"}`, withUser(&user), withPathValue("provider", "unknown"))
	statusIs(t, badRec, http.StatusBadRequest)

	// Save Trakt Client ID & Secret.
	saveRec := doRequest(h.SaveIntegration, http.MethodPut, "/api/user/integrations/trakt",
		`{"api_key":"raw-client-id-12345","api_secret":"raw-client-secret-67890"}`,
		withUser(&user), withPathValue("provider", "trakt"))
	statusIs(t, saveRec, http.StatusOK)
	if strings.Contains(saveRec.Body.String(), "raw-client-id-12345") || strings.Contains(saveRec.Body.String(), "raw-client-secret-67890") {
		t.Fatalf("SaveIntegration response leaked raw credentials: %s", saveRec.Body.String())
	}

	// Start device code flow (empty body uses stored Client ID).
	dcRec := doRequest(h.IntegrationDeviceCode, http.MethodPost, "/api/user/integrations/trakt/device-code",
		"", withUser(&user), withPathValue("provider", "trakt"))
	statusIs(t, dcRec, http.StatusOK)
	dcMap := decodeMap(t, dcRec)
	if dcMap["user_code"] != "CODE-99" {
		t.Fatalf("unexpected device code response: %+v", dcMap)
	}

	// Poll device token -> saves tokens without ever returning raw tokens in JSON!
	pollRec := doRequest(h.IntegrationDevicePoll, http.MethodPost, "/api/user/integrations/trakt/device-poll",
		`{"device_code":"dev123"}`, withUser(&user), withPathValue("provider", "trakt"))
	statusIs(t, pollRec, http.StatusOK)
	for _, secret := range []string{"raw-trakt-access-9999", "raw-trakt-refresh-8888", "raw-client-id-12345", "raw-client-secret-67890"} {
		if strings.Contains(pollRec.Body.String(), secret) {
			t.Fatalf("DevicePoll response leaked secret %q: %s", secret, pollRec.Body.String())
		}
	}

	for _, rec := range []*httptest.ResponseRecorder{saveRec, pollRec} {
		data := decodeMap(t, rec)
		view, ok := data["integration"].(map[string]any)
		if !ok || view["server_credentials"] != false || view["sync"] == nil || view["provider"] != "trakt" {
			t.Fatal(data)
		}
	}
	// ListIntegrations returns all 3 providers with masked keys only.
	listRec := doGet(h.ListIntegrations, "/api/user/integrations", withUser(&user))
	statusIs(t, listRec, http.StatusOK)
	for _, secret := range []string{"raw-trakt-access-9999", "raw-trakt-refresh-8888", "raw-client-id-12345", "raw-client-secret-67890"} {
		if strings.Contains(listRec.Body.String(), secret) {
			t.Fatalf("ListIntegrations response leaked secret %q: %s", secret, listRec.Body.String())
		}
	}
	var listOut struct {
		Integrations []integrations.IntegrationStatus `json:"integrations"`
	}
	decode(t, listRec, &listOut)
	if len(listOut.Integrations) != 3 {
		t.Fatalf("expected 3 providers, got %d", len(listOut.Integrations))
	}

	// Trigger SyncIntegration.
	syncRec := doRequest(h.SyncIntegration, http.MethodPost, "/api/user/integrations/trakt/sync",
		"", withUser(&user), withPathValue("provider", "trakt"))
	statusIs(t, syncRec, http.StatusAccepted)
	if decodeMap(t, syncRec)["status"] != "started" {
		t.Fatal(syncRec.Body.String())
	}
	for deadline := time.Now().Add(4 * time.Second); ; {
		views, err := h.TrackingService().Views(t.Context(), user.ID)
		if err != nil {
			t.Fatal(err)
		}
		var finished bool
		for _, v := range views {
			if v.Provider == "trakt" && !v.Sync.Running && v.Username == "trakt_tester" && v.Sync.LastFull != nil {
				finished = true
			}
		}
		if finished {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal(views)
		}
		time.Sleep(10 * time.Millisecond)
	}
	// Only the watchlist mutation should enqueue. A periodic tick must not push.
	putRec := doRequest(h.PutUserListItem, http.MethodPut, "/api/user/lists/watchlist/items",
		`{"media_id":"tmdb:movie:603"}`, withUser(&user), withPathValue("listID", "watchlist"))
	statusIs(t, putRec, http.StatusOK)

	progRec := doRequest(h.UpsertProgress, http.MethodPut, "/api/user/progress",
		`{"media_id":"tmdb:movie:603","position_seconds":300,"duration_seconds":1000}`,
		withUser(&user))
	statusIs(t, progRec, http.StatusOK)

	drainCacheWrites(t, h)
	var queued int
	if err := h.DB.Get(&queued, "SELECT count(*) FROM sync_outbox WHERE op='watchlist_add'"); err != nil || queued != 1 {
		t.Fatalf("queued=%d err=%v", queued, err)
	}
	if pushCalls.Load() != 0 {
		t.Fatalf("expected no immediate Trakt push calls, got %d", pushCalls.Load())
	}

	// DeleteIntegration disconnects provider.
	delRec := doRequest(h.DeleteIntegration, http.MethodDelete, "/api/user/integrations/trakt",
		"", withUser(&user), withPathValue("provider", "trakt"))
	statusIs(t, delRec, http.StatusOK)
}

func TestTrackingOAuthStartAndCallbackEndpoints(t *testing.T) {
	var revokeHits atomic.Int32
	simklSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/oauth2/token":
			if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/x-www-form-urlencoded") {
				w.WriteHeader(http.StatusUnsupportedMediaType)
				return
			}
			if err := r.ParseForm(); err != nil || r.Form.Get("code") != "valid-code-123" || r.Form.Get("code_verifier") == "" {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
				return
			}
			_, _ = w.Write([]byte(`{"access_token":"secret-simkl-access-xyz","refresh_token":"secret-simkl-refresh-abc","expires_in":604800}`))
		case "/users/settings":
			_, _ = w.Write([]byte(`{"user":{"name":"geek_simkl"}}`))
		case "/oauth2/revoke":
			if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/x-www-form-urlencoded") {
				w.WriteHeader(http.StatusUnsupportedMediaType)
				return
			}
			revokeHits.Add(1)
			w.WriteHeader(http.StatusOK)
		default:
			http.NotFound(w, r)
		}
	}))
	defer simklSrv.Close()

	withMockIntegrationFactory(t, func(db *sqlx.DB) *integrations.Service {
		svc := integrations.NewService(db)
		svc.Simkl.BaseURL = simklSrv.URL
		return svc
	})

	h, _ := newTestHandler(t)
	h.Config.TrustProxy = true
	user := newUser(t, h.DB, "alice", false)

	// Open-redirect / wrong-host redirect_uri must be rejected with 400.
	badHostRec := doRequest(h.StartIntegrationOAuth, http.MethodPost, "http://app.example.com/api/user/integrations/simkl/oauth/start",
		`{"api_key":"my-cid","api_secret":"my-secret","redirect_uri":"https://evil.example/api/auth/callback/simkl"}`,
		withUser(&user), withPathValue("provider", "simkl"))
	statusIs(t, badHostRec, http.StatusBadRequest)

	badPathRec := doRequest(h.StartIntegrationOAuth, http.MethodPost, "http://app.example.com/api/user/integrations/simkl/oauth/start",
		`{"api_key":"my-cid","api_secret":"my-secret","redirect_uri":"https://app.example.com/other/path"}`,
		withUser(&user), withPathValue("provider", "simkl"))
	statusIs(t, badPathRec, http.StatusBadRequest)

	// Start OAuth deriving https scheme from X-Forwarded-Proto when TrustProxy=true.
	startRec := doRequest(h.StartIntegrationOAuth, http.MethodPost, "http://app.example.com/api/user/integrations/simkl/oauth/start",
		`{"api_key":"my-simkl-client-id","api_secret":"my-simkl-client-secret"}`,
		withUser(&user),
		withPathValue("provider", "simkl"),
		func(r *http.Request) { r.Header.Set("X-Forwarded-Proto", "https") },
	)
	statusIs(t, startRec, http.StatusOK)
	startMap := decodeMap(t, startRec)
	if startMap["redirect_uri"] != "https://app.example.com/api/auth/callback/simkl" {
		t.Fatalf("redirect_uri = %v, want https://app.example.com/api/auth/callback/simkl", startMap["redirect_uri"])
	}
	authURLStr, _ := startMap["authorize_url"].(string)
	parsedAuth, err := url.Parse(authURLStr)
	if err != nil {
		t.Fatalf("parse authorize_url: %v", err)
	}
	state := parsedAuth.Query().Get("state")
	if parsedAuth.Host != "simkl.com" || parsedAuth.Path != "/oauth2/authorize" || state == "" || parsedAuth.Query().Get("code_challenge_method") != "S256" || parsedAuth.Query().Get("scope") != "media:read media:write" {
		t.Fatalf("authorize_url invalid for SIMKL Auth V2: %s", authURLStr)
	}

	// Provider error callback redirects to /settings?integration=simkl&status=error&reason=...
	errCb := doGet(h.IntegrationOAuthCallback, "/api/auth/callback/simkl?error=access_denied&error_description=User+cancelled",
		withPathValue("provider", "simkl"))
	statusIs(t, errCb, http.StatusFound)
	errLoc := errCb.Header().Get("Location")
	if !strings.HasPrefix(errLoc, "/settings?integration=simkl&status=error&reason=") {
		t.Fatalf("unexpected error callback redirect: %s", errLoc)
	}

	// Valid public callback (no auth cookie) exchanges code and redirects to status=connected!
	cbRec := doGet(h.IntegrationOAuthCallback, "/api/auth/callback/simkl?code=valid-code-123&state="+url.QueryEscape(state),
		withPathValue("provider", "simkl"))
	statusIs(t, cbRec, http.StatusFound)
	if loc := cbRec.Header().Get("Location"); loc != "/settings?integration=simkl&status=connected" {
		t.Fatalf("callback Location = %q, want /settings?integration=simkl&status=connected", loc)
	}

	// Replaying the same state must fail and redirect with error!
	replayRec := doGet(h.IntegrationOAuthCallback, "/api/auth/callback/simkl?code=valid-code-123&state="+url.QueryEscape(state),
		withPathValue("provider", "simkl"))
	statusIs(t, replayRec, http.StatusFound)
	if loc := replayRec.Header().Get("Location"); !strings.Contains(loc, "status=error") || !strings.Contains(loc, "invalid_or_expired_state") {
		t.Fatalf("replayed callback Location = %q, want status=error&reason=invalid_or_expired_state", loc)
	}

	// Verify ListIntegrations exposes token_expires_at and masks all secrets.
	listRec := doGet(h.ListIntegrations, "/api/user/integrations", withUser(&user))
	statusIs(t, listRec, http.StatusOK)
	for _, secret := range []string{"secret-simkl-access-xyz", "secret-simkl-refresh-abc", "my-simkl-client-secret"} {
		if strings.Contains(listRec.Body.String(), secret) {
			t.Fatalf("ListIntegrations leaked secret %q: %s", secret, listRec.Body.String())
		}
	}
	var listOut struct {
		Integrations []integrations.IntegrationStatus `json:"integrations"`
	}
	decode(t, listRec, &listOut)
	var simklStatus *integrations.IntegrationStatus
	for i := range listOut.Integrations {
		if listOut.Integrations[i].Provider == integrations.ProviderSimkl {
			simklStatus = &listOut.Integrations[i]
		}
	}
	if simklStatus == nil || !simklStatus.Connected || !simklStatus.HasRefreshToken || simklStatus.TokenExpiresAt == nil || simklStatus.Username != "geek_simkl" {
		t.Fatalf("unexpected SIMKL status after OAuth: %+v", simklStatus)
	}

	// DeleteIntegration triggers best-effort upstream revoke.
	delRec := doRequest(h.DeleteIntegration, http.MethodDelete, "/api/user/integrations/simkl",
		"", withUser(&user), withPathValue("provider", "simkl"))
	statusIs(t, delRec, http.StatusOK)
	if revokeHits.Load() != 1 {
		t.Fatalf("expected 1 upstream revoke call on disconnect, got %d", revokeHits.Load())
	}
}

func TestTrackingHydratesPostersBackdropsAndRatings(t *testing.T) {
	h, fake := newTestHandler(t)
	user := newUser(t, h.DB, "alice", false)

	fake.detailFn = func(_ context.Context, id catalog.ID) (catalog.Detail, error) {
		switch id.String() {
		case "tmdb:movie:603":
			return catalog.Detail{
				MediaItem: catalog.MediaItem{
					ID:          "tmdb:movie:603",
					Type:        catalog.TypeMovie,
					Title:       "The Matrix",
					Poster:      "https://image.tmdb.org/t/p/w500/matrix.jpg",
					Backdrop:    "https://image.tmdb.org/t/p/w1280/matrix-bg.jpg",
					Year:        "1999",
					VoteAverage: 8.7,
				},
			}, nil
		case "tmdb:serie:1396":
			return catalog.Detail{
				MediaItem: catalog.MediaItem{
					ID:          "tmdb:serie:1396",
					Type:        catalog.TypeSerie,
					Title:       "Breaking Bad",
					Poster:      "https://image.tmdb.org/t/p/w500/bb.jpg",
					Backdrop:    "https://image.tmdb.org/t/p/w1280/bb-bg.jpg",
					Year:        "2008",
					VoteAverage: 9.5,
				},
				Seasons: []catalog.Season{
					{Number: 1, Episodes: []catalog.Episode{{Number: 1}, {Number: 2}}},
				},
			}, nil
		default:
			return catalog.Detail{
				MediaItem: catalog.MediaItem{
					ID:          id.String(),
					Type:        id.Type,
					Title:       "Dune",
					Poster:      "https://image.tmdb.org/t/p/w500/dune.jpg",
					Backdrop:    "https://image.tmdb.org/t/p/w1280/dune-bg.jpg",
					Year:        "2021",
					VoteAverage: 8.0,
				},
			}, nil
		}
	}

	svc := integrations.NewService(h.DB)
	ctx := context.Background()

	// Seed watch_progress rows WITHOUT posters/backdrops (as synced from SIMKL/Trakt).
	if _, err := svc.Store.UpsertProgress(ctx, integrations.ProgressItem{
		UserID:          user.ID,
		MediaID:         "tmdb:movie:603",
		MediaType:       "movie",
		PositionSeconds: 1200,
		DurationSeconds: 7200,
		Title:           "The Matrix",
	}); err != nil {
		t.Fatalf("seed movie progress: %v", err)
	}
	if _, err := svc.Store.UpsertProgress(ctx, integrations.ProgressItem{
		UserID:          user.ID,
		MediaID:         "tmdb:serie:1396",
		MediaType:       "serie",
		Season:          1,
		Episode:         1,
		PositionSeconds: 2900,
		DurationSeconds: 3000,
		Completed:       true,
		Title:           "Breaking Bad",
	}); err != nil {
		t.Fatalf("seed serie progress: %v", err)
	}

	// 1. GetContinueWatching hydrates poster + backdrop for BOTH movie and serie AND persists to SQLite.
	cwRec := doGet(h.GetContinueWatching, "/api/user/continue-watching", withUser(&user))
	statusIs(t, cwRec, http.StatusOK)
	var cwOut struct {
		Items []integrations.ProgressItem `json:"items"`
	}
	decode(t, cwRec, &cwOut)
	if len(cwOut.Items) != 2 {
		t.Fatalf("continue watching len = %d, want 2", len(cwOut.Items))
	}
	for _, it := range cwOut.Items {
		if it.Poster == "" || it.Backdrop == "" {
			t.Fatalf("continue watching item missing hydrated artwork: %+v", it)
		}
		if it.MediaID == "tmdb:serie:1396" && (it.NextSeason == nil || *it.NextSeason != 1 || it.NextEpisode == nil || *it.NextEpisode != 2) {
			t.Fatalf("expected next S1E2, got %v/%v", it.NextSeason, it.NextEpisode)
		}
	}
	// Verify watch_progress rows in SQLite were persisted with real artwork.
	persistedProg, err := svc.Store.ListContinueWatching(ctx, user.ID, 10)
	if err != nil {
		t.Fatalf("ListContinueWatching DB check: %v", err)
	}
	for _, it := range persistedProg {
		if it.Poster == "" || it.Backdrop == "" {
			t.Fatalf("watch_progress DB row was not persisted with artwork: %+v", it)
		}
	}

	// 2. Seed watchlist items WITHOUT poster, vote_average, or year (as synced from SIMKL).
	wl, _, err := svc.Store.EnsureDefaultLists(ctx, user.ID)
	if err != nil {
		t.Fatalf("EnsureDefaultLists: %v", err)
	}
	if err := svc.Store.UpsertListItem(ctx, wl.ID, integrations.ListItem{
		MediaID:   "tmdb:movie:438631",
		MediaType: "movie",
		TMDBID:    438631,
		Title:     "Dune",
	}); err != nil {
		t.Fatalf("seed watchlist item: %v", err)
	}

	beforeCalls := fake.countFor("Detail")
	listRec := doGet(h.GetUserListItems, "/api/user/lists/watchlist/items",
		withUser(&user), withPathValue("listID", "watchlist"))
	statusIs(t, listRec, http.StatusOK)
	var listOut struct {
		Items []integrations.ListItem `json:"items"`
	}
	decode(t, listRec, &listOut)
	if len(listOut.Items) != 1 {
		t.Fatalf("watchlist len = %d, want 1", len(listOut.Items))
	}
	gotItem := listOut.Items[0]
	if gotItem.Poster != "https://image.tmdb.org/t/p/w500/dune.jpg" || gotItem.VoteAverage != 8.0 || gotItem.Year != "2021" {
		t.Fatalf("watchlist item not hydrated properly: %+v", gotItem)
	}
	if fake.countFor("Detail") != beforeCalls+1 {
		t.Fatalf("expected 1 Detail call for unhydrated watchlist item, got %d", fake.countFor("Detail")-beforeCalls)
	}

	// Verify persisted into user_list_items in SQLite so a second request makes ZERO Detail calls!
	dbItems, err := svc.Store.ListItems(ctx, wl.ID)
	if err != nil || len(dbItems) != 1 {
		t.Fatalf("ListItems DB check: %+v err=%v", dbItems, err)
	}
	if dbItems[0].Poster != "https://image.tmdb.org/t/p/w500/dune.jpg" || dbItems[0].VoteAverage != 8.0 || dbItems[0].Year != "2021" {
		t.Fatalf("user_list_items DB row not persisted with hydrated metadata: %+v", dbItems[0])
	}

	afterFirst := fake.countFor("Detail")
	listRec2 := doGet(h.GetUserListItems, "/api/user/lists/watchlist/items",
		withUser(&user), withPathValue("listID", "watchlist"))
	statusIs(t, listRec2, http.StatusOK)
	if fake.countFor("Detail") != afterFirst {
		t.Fatalf("second GetUserListItems should not call Detail again, got +%d calls", fake.countFor("Detail")-afterFirst)
	}
	drainCacheWrites(t, h)
}

func TestTrackingJobsStopOnClose(t *testing.T) {
	for _, job := range []string{"hydrate", "reconcile"} {
		t.Run(job, func(t *testing.T) {
			h, f := newTestHandler(t)
			user := newUser(t, h.DB, "alice", false)
			svc := h.TrackingService()
			started := make(chan struct{})
			release := make(chan struct{})
			defer close(release)
			f.detailFn = func(ctx context.Context, id catalog.ID) (catalog.Detail, error) {
				close(started)
				select {
				case <-release:
				case <-ctx.Done():
				}
				return catalog.Detail{}, context.Canceled
			}
			returned := make(chan struct{})
			if job == "hydrate" {
				_, err := svc.Store.UpsertProgress(t.Context(), integrations.ProgressItem{UserID: user.ID, MediaID: "tmdb:movie:603", MediaType: "movie", PositionSeconds: 1200, DurationSeconds: 7200})
				if err != nil {
					t.Fatal(err)
				}
				h.enqueueMetadataHydration(user.ID)
				close(returned)
			} else {
				go func() {
					svc.SeriesChanged(t.Context(), user.ID, map[string]integrations.ListItem{"tmdb:serie:1396": {MediaID: "tmdb:serie:1396"}})
					close(returned)
				}()
			}
			select {
			case <-started:
			case <-time.After(time.Second):
				t.Fatal("no lookup")
			}
			select {
			case <-returned:
			case <-time.After(300 * time.Millisecond):
				t.Fatal("lookup blocked pull")
			}
			ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
			defer cancel()
			if err := h.Close(ctx); err != nil {
				t.Fatal(err)
			}
		})
	}
}
