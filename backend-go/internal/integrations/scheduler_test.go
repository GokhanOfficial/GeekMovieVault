package integrations

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestTraktPublicClient(t *testing.T) {
	ctx := t.Context()
	var calls atomic.Int32
	s, u := pullServer(t, "trakt", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/users/settings" {
			fmt.Fprint(w, `{"user":{"username":"alice"}}`)
			return
		}
		var b map[string]string
		if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
			t.Error(err)
		}
		if _, ok := b["client_secret"]; ok || b["client_id"] != "public" || !strings.HasPrefix(r.UserAgent(), "GeekMovieVault/") {
			t.Error("wrong credentials or user agent")
		}
		calls.Add(1)
		switch r.URL.Path {
		case "/oauth/device/code":
			if len(b) != 1 {
				t.Error(b)
			}
			fmt.Fprint(w, `{"device_code":"one","user_code":"two","expires_in":120}`)
		case "/oauth/device/token":
			if len(b) != 2 {
				t.Error(b)
			}
			if b["code"] == "blocked" {
				w.WriteHeader(418)
				return
			}
			fmt.Fprint(w, `{"access_token":"access","refresh_token":"refresh","expires_in":21600}`)
		case "/oauth/token":
			if b["redirect_uri"] != "https://app.test/callback" {
				t.Error(b)
			}
			if b["grant_type"] == "refresh_token" {
				if len(b) != 4 || b["refresh_token"] != "refresh" {
					t.Error(b)
				}
			} else if len(b) != 5 || b["code_verifier"] == "" || b["code"] != "code" || b["grant_type"] != "authorization_code" {
				t.Error(b)
			}
			fmt.Fprint(w, `{"access_token":"updated","refresh_token":"rotated","expires_in":43200}`)
		case "/oauth/revoke":
			if len(b) != 2 || b["token"] != "updated" {
				t.Error(b)
			}
		default:
			t.Error(r.URL.Path)
		}
	})
	if err := s.Store.DeleteIntegration(ctx, u, "trakt"); err != nil {
		t.Fatal(err)
	}
	s.Store.SetClients(ClientCredentials{ID: "public"}, ClientCredentials{})
	start, err := s.StartOAuth(ctx, u, "trakt", "", "", "https://app.test/callback")
	if err != nil {
		t.Fatal(err)
	}
	dest, err := url.Parse(start.AuthorizeURL)
	if err != nil || dest.Host != "auth.trakt.tv" || dest.Query().Get("code_challenge_method") != "S256" || dest.Query().Get("code_challenge") == "" {
		t.Fatal(dest, err)
	}
	if _, err = s.CompleteOAuthCallback(ctx, "trakt", "code", dest.Query().Get("state")); err != nil {
		t.Fatal(err)
	}
	if _, err = s.StartDeviceAuth(ctx, u, "trakt", "", ""); err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.PollDeviceAuth(ctx, u, "trakt", "blocked", "", ""); err == nil || !strings.Contains(err.Error(), "Members listesine") {
		t.Fatal(err)
	}
	if _, _, err = s.PollDeviceAuth(ctx, u, "trakt", "one", "", ""); err != nil {
		t.Fatal(err)
	}
	cfg, err := s.Store.stored(ctx, u, "trakt")
	if err != nil || cfg.APIKey != "" || cfg.APISecret != "" || cfg.Lifetime != 21600 {
		t.Fatal("server credentials copied or expiry ignored", err)
	}
	current, err := s.EnsureValidToken(ctx, u, "trakt", true)
	if err != nil || current.RefreshToken != "rotated" || current.Lifetime != 43200 || current.refreshWindow() != 3*time.Hour {
		t.Fatal("rotated token not stored", err)
	}
	queueMovie(t, s, u)
	if c, err := s.Store.OutboxCounts(ctx, u, "trakt"); err != nil || c.Pending != 1 {
		t.Fatal(c, err)
	}
	if err = s.RevokeAndDeleteIntegration(ctx, u, "trakt"); err != nil || calls.Load() != 6 {
		t.Fatal(calls.Load(), err)
	}
}

func TestClientPriorityAndKeeper(t *testing.T) {
	ctx := t.Context()
	db, u := openIntegrationTestDB(t)
	s := NewStore(db)
	now := time.Now().UTC()
	s.now = func() time.Time { return now }
	s.SetClients(ClientCredentials{"env", "secret"}, ClientCredentials{"env2", "secret2"})
	exp := now.Add(24 * time.Hour)
	if _, err := s.SaveIntegration(ctx, u, "trakt", IntegrationSaveInput{APIKey: "legacy", AccessToken: "access", RefreshToken: "r", TokenExpiresAt: &exp, Lifetime: 86400}); err != nil {
		t.Fatal(err)
	}
	cfg, err := s.GetIntegration(ctx, u, "trakt")
	if err != nil || cfg.APIKey != "legacy" || cfg.APISecret != "" {
		t.Fatal("legacy client mixed with env", err)
	}
	if _, err = s.SaveIntegration(ctx, u, "simkl", IntegrationSaveInput{AccessToken: "access"}); err != nil {
		t.Fatal(err)
	}
	cfg, err = s.GetIntegration(ctx, u, "simkl")
	if err != nil || cfg.APIKey != "env2" || cfg.APISecret != "secret2" {
		t.Fatal("missing server fallback", err)
	}
	for _, hours := range []int{24, 7, 6, 5} {
		now = exp.Add(-time.Duration(hours) * time.Hour)
		due, err := s.ListExpiringIntegrations(ctx, 24*time.Hour)
		if err != nil || (len(due) == 1) != (hours <= 6) {
			t.Fatal(hours, len(due), err)
		}
	}
	if (IntegrationConfig{Lifetime: 604800}).refreshWindow() != 24*time.Hour {
		t.Fatal("window not capped")
	}
}

func TestSyncTriggerGaps(t *testing.T) {
	for _, tc := range []struct {
		p       string
		trigger Trigger
		gap     time.Duration
	}{
		{"trakt", Scheduled, time.Hour}, {"simkl", Scheduled, 24 * time.Hour}, {"mdblist", Scheduled, 24 * time.Hour}, {"mdblist", Touch, time.Hour}, {"simkl", Touch, 120 * time.Second}, {"trakt", Manual, 120 * time.Second}, {"mdblist", Manual, 120 * time.Second},
	} {
		t.Run(fmt.Sprintf("%s-%d", tc.p, tc.trigger), func(t *testing.T) {
			var calls atomic.Int32
			s, u := pullServer(t, tc.p, func(w http.ResponseWriter, r *http.Request) { calls.Add(1); w.WriteHeader(500) })
			s.MDBList.BaseURL = s.Trakt.BaseURL
			s.SyncBase = t.Context()
			now := time.Now().UTC()
			s.Store.now = func() time.Time { return now }
			s.Store.db.MustExec("INSERT INTO integration_sync_state(user_id,provider,last_checked_at) VALUES(?,?,?)", u, tc.p, now.Add(-tc.gap+time.Second).Format(time.RFC3339Nano))
			if _, retry, err := s.Kick(t.Context(), u, tc.p, tc.trigger); err != nil || retry != 1 {
				t.Fatal(retry, err)
			}
			now = now.Add(time.Second)
			s.scan(t.Context(), u, tc.trigger)
			s.Wait()
			if calls.Load() != 1 {
				t.Fatal(calls.Load())
			}
		})
	}
}

func TestDeferredSimklWatchlistRemoval(t *testing.T) {
	for _, history := range []bool{false, true} {
		var calls atomic.Int32
		s, u := pullServer(t, "simkl", func(w http.ResponseWriter, r *http.Request) { calls.Add(1); fmt.Fprint(w, "{}") })
		ctx := t.Context()
		now := time.Now()
		s.Store.now = func() time.Time { return now }
		list, _, err := s.Store.EnsureDefaultLists(ctx, u)
		if err != nil {
			t.Fatal(err)
		}
		item := ListItem{MediaID: "tmdb:serie:3", MediaType: "serie"}
		if err = s.Store.UpsertListItem(WithWatchImport(ctx, "simkl"), list.ID, item); err != nil {
			t.Fatal(err)
		}
		if _, err = s.Store.RemoveListItem(ctx, list.ID, item.MediaID); err != nil {
			t.Fatal(err)
		}
		now = now.Add(time.Minute)
		if worked, err := s.processOutbox(ctx, pushLimits()); err != nil || worked {
			t.Fatal(worked, err)
		}
		if c, err := s.Store.OutboxCounts(ctx, u, "simkl"); err != nil || c.Pending != 1 {
			t.Fatal(c, err)
		}
		if history {
			s.Store.db.MustExec("INSERT INTO simkl_history_titles(user_id,media_id) VALUES(?,?)", u, item.MediaID)
		}
		s.Store.db.MustExec("INSERT INTO integration_sync_state(user_id,provider,last_full_sync_at) VALUES(?,'simkl','2026')", u)
		runBatch(t, s)
		if (calls.Load() == 0) != history {
			t.Fatal(history, calls.Load())
		}
	}
}

func TestThrottledKickAndTouchDedup(t *testing.T) {
	s, u := pullServer(t, "simkl", func(w http.ResponseWriter, r *http.Request) { t.Error("unexpected pull") })
	now := time.Now().UTC()
	s.Store.db.MustExec("INSERT INTO integration_sync_state(user_id,provider,last_checked_at) VALUES(?,'simkl',?)", u, now.Format(time.RFC3339Nano))
	var reads atomic.Int32
	entered, release := make(chan struct{}), make(chan struct{})
	s.Store.now = func() time.Time {
		switch reads.Add(1) {
		case 1:
			close(entered)
			<-release
		case 2:
			if s.running(u, "simkl") {
				t.Error("visible during throttle check")
			}
		}
		return now
	}
	defer s.Wait()
	defer close(release)
	if err := s.TouchUser(u); err != nil {
		t.Fatal(err)
	}
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("scan not started")
	}
	for range 20 {
		if err := s.TouchUser(u); err != nil {
			t.Fatal(err)
		}
	}
	if _, ok := activeTouches.Load(pullAccount{db: s.Store.db, user: u}); !ok {
		t.Fatal("missing scan")
	}
	if reads.Load() != 1 {
		t.Fatal("duplicate scan")
	}
	if _, retry, err := s.Kick(t.Context(), u, "simkl", Manual); err != nil || retry != 120 {
		t.Fatal(retry, err)
	}
	if s.running(u, "simkl") {
		t.Fatal("throttled pull reported as running")
	}
}
func TestReconnectBypassesGap(t *testing.T) {
	var shows atomic.Int32
	s, u := pullServer(t, "trakt", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Pagination-Page-Count", "1")
		switch r.URL.Path {
		case "/oauth/device/token":
			fmt.Fprint(w, `{"access_token":"fresh","refresh_token":"rotated"}`)
		case "/users/settings":
			fmt.Fprint(w, `{"user":{"username":"alice"}}`)
		case "/sync/last_activities":
			fmt.Fprint(w, `{"all":"same"}`)
		case "/sync/watched/shows":
			shows.Add(1)
			fmt.Fprint(w, "[]")
		default:
			fmt.Fprint(w, "[]")
		}
	})
	ctx := t.Context()
	s.SyncBase = ctx
	stamp := time.Now().UTC().Format(time.RFC3339Nano)
	s.Store.db.MustExec(`INSERT INTO integration_sync_state(user_id,provider,last_checked_at,last_full_sync_at,activities_json) VALUES(?,'trakt',?,?,'{"all":"same"}')`, u, stamp, stamp)
	if _, gap, err := s.Kick(ctx, u, "trakt", Manual); err != nil || gap <= 0 {
		t.Fatal(gap, err)
	}
	if _, _, err := s.PollDeviceAuth(ctx, u, "trakt", "code", "", ""); err != nil {
		t.Fatal(err)
	}
	for limit := time.Now().Add(3 * time.Second); shows.Load() == 0; {
		if time.Now().After(limit) {
			t.Fatal("full pull skipped")
		}
		time.Sleep(time.Millisecond * 5)
	}
	s.Wait()
	if shows.Load() != 1 {
		t.Fatal(shows.Load())
	}
}

func TestDeferredRemovalAllowsHistory(t *testing.T) {
	var sent atomic.Int32
	s, u := pullServer(t, "simkl", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/sync/history" || r.Method != "POST" {
			t.Errorf("unexpected %s", r.URL.Path)
		}
		sent.Add(1)
		fmt.Fprint(w, "{}")
	})
	ctx := t.Context()
	list, _, err := s.Store.EnsureDefaultLists(ctx, u)
	if err != nil {
		t.Fatal(err)
	}
	item := ListItem{MediaID: "tmdb:serie:3", MediaType: "serie"}
	if err = s.Store.UpsertListItem(WithWatchImport(ctx, "simkl"), list.ID, item); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Store.RemoveListItem(ctx, list.ID, item.MediaID); err != nil {
		t.Fatal(err)
	}
	queueMovie(t, s, u)
	s.Store.db.MustExec("UPDATE sync_outbox SET next_attempt_at='2001-01-01'")
	runBatch(t, s)
	var ops []string
	if err = s.Store.db.Select(&ops, "SELECT op FROM sync_outbox WHERE state='pending'"); err != nil || fmt.Sprint(ops) != "[watchlist_remove]" || sent.Load() != 1 {
		t.Fatal(ops, err, sent.Load())
	}
}

func TestFailedAttemptGap(t *testing.T) {
	for _, tc := range []struct {
		p    string
		want time.Duration
	}{{"simkl", 6 * time.Hour}, {"mdblist", 6 * time.Hour}, {"trakt", time.Hour}} {
		t.Run(tc.p, func(t *testing.T) {
			s, u := pullServer(t, tc.p, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(503) })
			s.MDBList.BaseURL = s.Trakt.BaseURL
			now := time.Now().UTC()
			s.Store.now = func() time.Time { return now }
			// Old success, so only the failed attempt gates the next run.
			s.Store.db.MustExec("INSERT INTO integration_sync_state(user_id,provider,last_checked_at) VALUES(?,?,?)", u, tc.p, now.Add(-48*time.Hour).Format(time.RFC3339Nano))
			if _, _, err := s.SyncProvider(t.Context(), u, tc.p); err == nil {
				t.Fatal("expected failure")
			}
			// Manual and Touch are gated by their own gap only (MDBList Touch: 1h).
			for _, trigger := range []Trigger{Manual, Touch} {
				want := 120
				if tc.p == "mdblist" && trigger == Touch {
					want = 3600
				}
				if _, retry, err := s.Kick(t.Context(), u, tc.p, trigger); err != nil || retry != want {
					t.Fatal(trigger, retry, err)
				}
			}
			now = now.Add(tc.want - time.Second)
			if _, retry, err := s.Kick(t.Context(), u, tc.p, Scheduled); err != nil || retry != 1 {
				t.Fatal("scheduled before gap", retry, err)
			}
			now = now.Add(time.Second)
			defer s.Wait()
			if status, _, err := s.Kick(t.Context(), u, tc.p, Scheduled); err != nil || status != "started" {
				t.Fatal("scheduled after gap", status, err)
			}
		})
	}
}
