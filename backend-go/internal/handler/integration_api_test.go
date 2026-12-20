package handler

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"geekmovievault/internal/catalog"
	"geekmovievault/internal/integrations"
)

func TestIntegrationAPIIsolation(t *testing.T) {
	h, _ := newTestHandler(t)
	a, b := newUser(t, h.DB, "alice", false), newUser(t, h.DB, "bob", false)
	h.Config.TraktClientID = "server-client"
	h.Config.TraktClientSecret = "server-secret"
	h.SyncBase = t.Context()
	h.Tracking = h.TrackingService()
	defer h.Tracking.Wait()
	entered := make(chan struct{}, 2)
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer alice-token" || r.URL.Path != "/sync/last_activities" {
			t.Error("wrong account or URL")
		}
		entered <- struct{}{}
		<-release
		fmt.Fprint(w, `{"all":"same"}`)
	}))
	defer srv.Close()
	defer close(release)
	h.Tracking.Trakt.BaseURL = srv.URL
	for _, u := range []int{a.ID, b.ID} {
		token := "alice-token"
		if u == b.ID {
			token = "bob-token"
		}
		if _, err := h.Tracking.Store.SaveIntegration(t.Context(), u, "trakt", integrations.IntegrationSaveInput{AccessToken: token}); err != nil {
			t.Fatal(err)
		}
		h.DB.MustExec(`INSERT INTO integration_sync_state(user_id,provider,activities_json,last_full_sync_at,last_result_json,quota_limit,quota_remaining,quota_reset_at,account_tier,limits_json)
 VALUES(?,'trakt','{"all":"same"}','2026-03-01T10:00:00Z','{"pulled":2}',100,56,'2026-03-02T00:00:00Z','vip','{"watchlist":{"item_count":250}}')`, u)
		h.DB.MustExec(`INSERT INTO sync_watchlist VALUES(?,'trakt','movies','trakt:1','tmdb:movie:1')`, u)
		h.DB.MustExec(`INSERT INTO sync_outbox(user_id,provider,op,payload_json,next_attempt_at,state,created_at) VALUES(?,'trakt','history_add','[]','2026','dead','2026')`, u)
	}
	h.DB.MustExec(`INSERT INTO sync_unmatched(user_id,provider,remote_key,title,reason,seen_at) VALUES(?,'trakt','other','private','unknown','2099-01-01')`, b.ID)
	h.DB.MustExec(`WITH RECURSIVE seq(n) AS (SELECT 1 UNION ALL SELECT n+1 FROM seq WHERE n<201)
 INSERT INTO sync_unmatched(user_id,provider,remote_key,title,reason,seen_at)
 SELECT ?,'trakt',cast(n AS TEXT),'title','bad mapping',datetime('2026-01-01','+'||n||' seconds') FROM seq`, a.ID)
	// Alice has two local titles but just one in the remote mirror.
	localList, _, err := h.Tracking.Store.EnsureDefaultLists(t.Context(), a.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"tmdb:movie:1", "tmdb:movie:2"} {
		if err = h.Tracking.Store.UpsertListItem(integrations.WithWatchImport(t.Context(), "trakt"), localList.ID, integrations.ListItem{MediaID: id, MediaType: "movie"}); err != nil {
			t.Fatal(err)
		}
	}
	const base = "/api/user/integrations"
	opts := []reqOpt{withUser(&a), withPathValue("provider", "trakt")}
	for _, fn := range []http.HandlerFunc{h.TouchIntegrations, h.IntegrationUnmatched, h.RetryIntegrationOutbox} {
		statusIs(t, doRequest(fn, "POST", base, ""), 401)
	}
	unmatched := doRequest(h.IntegrationUnmatched, "GET", base+"/trakt/unmatched", "", opts...)
	statusIs(t, unmatched, 200)
	var items []integrations.UnmatchedItem
	decode(t, unmatched, &items)
	if len(items) != 200 || items[0].Key != "201" || strings.Contains(unmatched.Body.String(), "private") {
		t.Fatal("unmatched ordering, cap or isolation")
	}
	manual := func() *httptest.ResponseRecorder {
		return doRequest(h.SyncIntegration, "POST", base+"/trakt/sync", "", opts...)
	}
	first := manual()
	statusIs(t, first, 202)
	if decodeMap(t, first)["status"] != "started" {
		t.Fatal(first.Body.String())
	}
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("manual pull never started")
	}
	second := manual()
	statusIs(t, second, 202)
	if decodeMap(t, second)["status"] != "running" {
		t.Fatal(second.Body.String())
	}
	list := doGet(h.ListIntegrations, base, withUser(&a))
	statusIs(t, list, 200)
	if strings.Contains(list.Body.String(), "server-") {
		t.Fatal("server credentials exposed")
	}
	var views struct {
		Integrations []integrations.IntegrationView `json:"integrations"`
	}
	decode(t, list, &views)
	var found bool
	for _, v := range views.Integrations {
		if v.Provider != "trakt" {
			continue
		}
		found = true
		q := v.Sync
		if !v.Server || !v.Connected || !q.Running || q.Dead != 1 || q.Unmatched != 201 || q.Limits.Used != 2 || q.Limits.Max == nil || *q.Limits.Max != 250 || q.Quota.Remaining == nil || *q.Quota.Remaining != 56 || q.LastError != nil || q.LastFull == nil || string(q.Result) != `{"pulled":2}` {
			t.Fatal(list.Body.String())
		}
	}
	if !found {
		t.Fatal("missing provider")
	}
	retry := doRequest(h.RetryIntegrationOutbox, "POST", base+"/trakt/outbox/retry", "", opts...)
	statusIs(t, retry, 200)
	if decodeMap(t, retry)["retried"] != float64(1) {
		t.Fatal(retry.Body.String())
	}
	if c, err := h.Tracking.Store.OutboxCounts(t.Context(), b.ID, "trakt"); err != nil || c.Dead != 1 {
		t.Fatal(c, err)
	}
	release <- struct{}{}
	waitIdle := func() {
		for deadline := time.Now().Add(3 * time.Second); ; {
			rows, err := h.Tracking.Views(t.Context(), a.ID)
			if err != nil {
				t.Fatal(err)
			}
			running := false
			for _, v := range rows {
				running = running || v.Sync.Running
			}
			if !running {
				return
			}
			if time.Now().After(deadline) {
				t.Fatal("pull did not finish")
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	waitIdle()
	gap := manual()
	statusIs(t, gap, 429)
	seconds, err := strconv.Atoi(gap.Header().Get("Retry-After"))
	if err != nil || seconds <= 0 || seconds > 120 || decodeMap(t, gap)["retry_after"] != float64(seconds) {
		t.Fatal(gap.Body.String())
	}
	h.DB.MustExec(`UPDATE integration_sync_state SET last_checked_at='2001-01-01T00:00:00Z', last_attempt_at='2001-01-01T00:00:00Z' WHERE user_id=?`, a.ID)
	touch := doRequest(h.TouchIntegrations, "POST", base+"/touch", "", withUser(&a))
	statusIs(t, touch, 204)
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("touch did not kick")
	}
	release <- struct{}{}
	waitIdle()
	var ok bool
	if err = h.DB.Get(&ok, `SELECT (SELECT last_user_active_at IS NOT NULL FROM integration_sync_state WHERE user_id=?)
 AND (SELECT last_user_active_at IS NULL AND last_checked_at IS NULL FROM integration_sync_state WHERE user_id=?)`, a.ID, b.ID); err != nil || !ok {
		t.Fatal(ok, err)
	}
}

func TestSyncShutdownResponses(t *testing.T) {
	h, _ := newTestHandler(t)
	user := newUser(t, h.DB, "alice", false)
	ctx, cancel := context.WithCancel(t.Context())
	h.SyncBase = ctx
	h.Tracking = h.TrackingService()
	cancel()
	for _, fn := range []http.HandlerFunc{h.TouchIntegrations, h.SyncIntegration} {
		rec := doRequest(fn, "POST", "/api/user/integrations/touch", "", withUser(&user), withPathValue("provider", "trakt"))
		statusIs(t, rec, 503)
		if !strings.Contains(rec.Body.String(), "Sunucu kapanıyor") {
			t.Fatal(rec.Body.String())
		}
	}
}

func TestPulledSeriesMembership(t *testing.T) {
	h, catalogue := newTestHandler(t)
	user := newUser(t, h.DB, "alice", false)
	ctx := t.Context()
	calls := map[int]int{}
	var callsMu sync.Mutex
	catalogue.detailFn = func(_ context.Context, id catalog.ID) (catalog.Detail, error) {
		callsMu.Lock()
		calls[id.TMDBID]++
		callsMu.Unlock()
		return catalog.Detail{MediaItem: catalog.MediaItem{Title: "The Expanse"}, Seasons: []catalog.Season{
			{Number: 1, Episodes: []catalog.Episode{{Number: 1, AirDate: "2020-01-01"}, {Number: 2, AirDate: "2020-01-02"}, {Number: 3, AirDate: "2099-01-01"}}},
		}}, nil
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/sync/activities":
			fmt.Fprint(w, `{"all":"same"}`)
		case "/sync/all-items/shows":
			fmt.Fprint(w, `{"shows":[
 {"status":"completed","show":{"ids":{"simkl":1,"tmdb":"63639"}},"seasons":[{"number":1,"episodes":[{"number":1,"tmdb":{"season":1,"episode":1}},{"number":2,"tmdb":{"season":1,"episode":2}}]}]},
 {"status":"watching","show":{"ids":{"simkl":2,"tmdb":"123"}},"seasons":[{"number":1,"episodes":[{"number":1,"tmdb":{"season":1,"episode":1}}]}]}
 ]}`)
		default:
			fmt.Fprint(w, "{}")
		}
	}))
	defer srv.Close()
	svc := h.TrackingService()
	svc.Simkl.BaseURL = srv.URL
	if _, err := svc.Store.SaveIntegration(ctx, user.ID, "simkl", integrations.IntegrationSaveInput{APIKey: "id", AccessToken: "access"}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, _, err := svc.SyncProvider(ctx, user.ID, "simkl"); err != nil {
			t.Fatal(err)
		}
	}
	// Pull completion no longer waits for catalogue work.
	waitFor(t, func() bool {
		callsMu.Lock()
		lookedUp := len(calls) == 2
		callsMu.Unlock()
		_, member, _, err := svc.Store.GetMediaListMembership(ctx, user.ID, "tmdb:serie:63639")
		if err != nil {
			t.Fatal(err)
		}
		return lookedUp && member
	})
	waitForPool(t, h.background())
	callsMu.Lock()
	defer callsMu.Unlock()
	if len(calls) != 2 || calls[63639] != 1 || calls[123] != 1 {
		t.Fatal(calls)
	}
	for id, want := range map[string]bool{"tmdb:serie:63639": true, "tmdb:serie:123": false} {
		if _, got, _, err := svc.Store.GetMediaListMembership(ctx, user.ID, id); err != nil || got != want {
			t.Fatal(id, got, err)
		}
	}
	var title string
	if err := h.DB.Get(&title, "SELECT title FROM user_list_items WHERE media_id='tmdb:serie:63639'"); err != nil || title != "The Expanse" {
		t.Fatal(title, err)
	}
	if counts, err := svc.Store.OutboxCounts(ctx, user.ID, "simkl"); err != nil || counts.Pending != 0 {
		t.Fatal(counts, err)
	}
}

func TestPersonalIntegrationCredentials(t *testing.T) {
	h, _ := newTestHandler(t)
	a, b := newUser(t, h.DB, "alice", false), newUser(t, h.DB, "bob", false)
	h.Config.TraktClientID = "server-client"
	h.Config.TraktClientSecret = "server-secret"
	h.Tracking = h.TrackingService()
	const base = "/api/user/integrations"
	put := func(p, body string, want int) integrations.IntegrationView {
		rec := doRequest(h.SaveIntegration, "PUT", base+"/"+p, body, withUser(&a), withPathValue("provider", p))
		statusIs(t, rec, want)
		if strings.Contains(rec.Body.String(), "private-client") || strings.Contains(rec.Body.String(), "private-secret") {
			t.Fatal("credential leaked")
		}
		var result struct {
			Integration integrations.IntegrationView `json:"integration"`
		}
		if want == 200 {
			decode(t, rec, &result)
		}
		return result.Integration
	}
	put("trakt", `{"api_secret":"private-secret"}`, 400)
	put("simkl", `{"api_key":"private-client"}`, 400)
	put("simkl", `{"api_secret":"private-secret"}`, 400)
	put("simkl", `{"api_key":"private-client","api_secret":"private-secret"}`, 200)
	if !put("simkl", `{"api_key":"private-client","api_secret":""}`, 200).HasAPISecret {
		t.Fatal("secret dropped")
	}
	put("simkl", `{"api_key":"different"}`, 400)
	v := put("trakt", `{"api_key":"private-client"}`, 200)
	if v.CredentialSource != "user" || !v.Server || v.HasAPISecret || v.APIKeyMasked == "" {
		t.Fatal("bad personal app status")
	}
	for _, opt := range []reqOpt{withUser(&a), withUser(&b)} {
		rec := doRequest(h.ListIntegrations, "GET", base, "", opt)
		statusIs(t, rec, 200)
		var list struct {
			Integrations []integrations.IntegrationView `json:"integrations"`
		}
		decode(t, rec, &list)
		if list.Integrations[2].CredentialSource != "none" {
			t.Fatal("unconfigured status")
		}
	}
	cfg, err := h.Tracking.Store.ListIntegrations(t.Context(), b.ID)
	if err != nil || cfg[0].CredentialSource != "server" || cfg[0].APIKeyMasked != "" || cfg[1].CredentialSource != "none" {
		t.Fatal("cross-user leak")
	}
	del := func(p string, code int) *httptest.ResponseRecorder {
		rec := doRequest(h.DeleteIntegrationCredentials, "DELETE", base+"/"+p+"/credentials", "", withUser(&a), withPathValue("provider", p))
		statusIs(t, rec, code)
		return rec
	}
	statusIs(t, doRequest(h.DeleteIntegrationCredentials, "DELETE", base+"/trakt/credentials", ""), 401)
	del("mdblist", 400)
	decode(t, del("trakt", 200), &v)
	if v.CredentialSource != "server" || !v.Server || v.APIKeyMasked != "" || v.Connected {
		t.Fatal("server fallback")
	}
	decode(t, del("simkl", 200), &v)
	if v.CredentialSource != "none" || v.Configured || v.HasAPISecret {
		t.Fatal("missing server fallback")
	}
}
