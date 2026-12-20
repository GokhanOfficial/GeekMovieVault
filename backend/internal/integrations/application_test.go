package integrations

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
)

func TestPersonalTraktApplication(t *testing.T) {
	db, u := openIntegrationTestDB(t)
	s := NewService(db)
	ctx := t.Context()
	s.Store.SetClients(ClientCredentials{"shared", "shared-secret"}, ClientCredentials{})
	const own = "personal-trakt"
	var pushed, revoked, refreshed, pulled atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/oauth/") {
			var body map[string]string
			if json.NewDecoder(r.Body).Decode(&body) != nil || body["client_id"] != own {
				t.Error("wrong OAuth app")
			}
			if _, ok := body["client_secret"]; ok {
				t.Error("public app inherited secret")
			}
			if r.URL.Path == "/oauth/revoke" {
				revoked.Store(body["token"] == "rotated")
				fmt.Fprint(w, `{}`)
				return
			}
			if body["grant_type"] == "refresh_token" {
				refreshed.Store(body["refresh_token"] == "refresh")
				fmt.Fprint(w, `{"access_token":"rotated","refresh_token":"new","expires_in":86400}`)
				return
			}
			if body["code_verifier"] == "" || body["code"] != "code" {
				t.Error("missing PKCE exchange")
			}
			fmt.Fprint(w, `{"access_token":"first","refresh_token":"refresh","expires_in":86400}`)
			return
		}
		if r.Header.Get("trakt-api-key") != own {
			t.Error("wrong API app")
		}
		if r.URL.Path == "/users/settings" {
			fmt.Fprint(w, `{"user":{"username":"personal"}}`)
			return
		}
		if r.Header.Get("Authorization") != "Bearer rotated" {
			t.Error("wrong token")
		}
		switch r.URL.Path {
		case "/sync/last_activities":
			pulled.Store(true)
			fmt.Fprint(w, `{"all":"1"}`)
		case "/sync/history":
			pushed.Store(r.Method == "POST")
			fmt.Fprint(w, `{"added":{"movies":1}}`)
		default:
			w.Header().Set("X-Pagination-Page-Count", "1")
			w.Header().Set("X-Pagination-Item-Count", "0")
			fmt.Fprint(w, "[]")
		}
	}))
	defer srv.Close()
	s.Trakt.BaseURL = srv.URL
	if _, err := s.Store.SaveApplication(ctx, u, "trakt", IntegrationSaveInput{APIKey: own}); err != nil {
		t.Fatal(err)
	}
	start, err := s.StartOAuth(ctx, u, "trakt", "", "", "https://app.test/callback")
	if err != nil {
		t.Fatal(err)
	}
	auth, err := url.Parse(start.AuthorizeURL)
	if err != nil || auth.Query().Get("client_id") != own || auth.Query().Get("code_challenge") == "" {
		t.Fatal("wrong PKCE URL")
	}
	if _, err = s.CompleteOAuthCallback(ctx, "trakt", "code", auth.Query().Get("state")); err != nil {
		t.Fatal(err)
	}
	if _, err = s.EnsureValidToken(ctx, u, "trakt", true); err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.SyncProvider(ctx, u, "trakt"); err != nil {
		t.Fatal(err)
	}
	queueMovie(t, s, u)
	db.MustExec("UPDATE sync_outbox SET next_attempt_at='2001-01-01'")
	runBatch(t, s)
	if err = s.RevokeAndDeleteIntegration(ctx, u, "trakt"); err != nil {
		t.Fatal(err)
	}
	if !refreshed.Load() || !pulled.Load() || !pushed.Load() || !revoked.Load() {
		t.Fatal("incomplete personal-app lifecycle")
	}
}

func TestApplicationSwitchInvalidatesState(t *testing.T) {
	db, u := openIntegrationTestDB(t)
	s := NewService(db)
	ctx := t.Context()
	s.Store.SetClients(ClientCredentials{"shared", "secret"}, ClientCredentials{})
	start, err := s.StartOAuth(ctx, u, "trakt", "", "", "https://app.test/callback")
	if err != nil {
		t.Fatal(err)
	}
	auth, _ := url.Parse(start.AuthorizeURL)
	for _, key := range []string{"own-first", "own-second", ""} {
		if _, err = s.Store.SaveIntegration(ctx, u, "trakt", IntegrationSaveInput{AccessToken: "access", RefreshToken: "refresh", Username: "old"}); err != nil {
			t.Fatal(err)
		}
		db.MustExec("INSERT INTO integration_sync_state(user_id,provider) VALUES(?,'trakt')", u)
		db.MustExec("INSERT INTO sync_outbox(user_id,provider,op,payload_json,next_attempt_at,state,created_at) VALUES(?,'trakt','history_add','[]','2026','pending','2026')", u)
		db.MustExec("INSERT OR REPLACE INTO watched_items(user_id,media_id,season,episode,watched_at,sources,updated_at) VALUES(?,'tmdb:movie:1',0,0,'2026',3,'2026')", u)
		var st IntegrationStatus
		if key == "" {
			st, err = s.Store.RemoveCredentials(ctx, u, "trakt")
		} else {
			in := IntegrationSaveInput{APIKey: key}
			if key == "own-first" {
				in.APISecret = "own-secret"
			}
			st, err = s.Store.SaveApplication(ctx, u, "trakt", in)
		}
		if err != nil || st.Connected || st.HasAccessToken || st.HasRefreshToken || st.Username != "" || st.HasAPISecret != (key == "own-first") {
			t.Fatal("incorrect switch", err)
		}
		var remaining int
		if err = db.Get(&remaining, "SELECT (SELECT count(*) FROM integration_sync_state)+(SELECT count(*) FROM sync_outbox)+(SELECT sources FROM watched_items)"); err != nil || remaining != 1 {
			t.Fatal("stale state", err)
		}
		if key == "own-first" {
			if _, err = s.CompleteOAuthCallback(ctx, "trakt", "code", auth.Query().Get("state")); !errors.Is(err, ErrInvalidOAuthState) {
				t.Fatal("stale callback", err)
			}
		}
	}
}

func TestDeviceApplicationIsolation(t *testing.T) {
	db, alice := openIntegrationTestDB(t)
	bob, err := db.MustExec("INSERT INTO users(username,password_hash) VALUES ('bob','hash')").LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	s := NewService(db)
	s.Store.SetClients(ClientCredentials{"shared", "shared-secret"}, ClientCredentials{})
	if _, err = s.Store.SaveApplication(t.Context(), alice, "trakt", IntegrationSaveInput{APIKey: "private"}); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		if json.NewDecoder(r.Body).Decode(&body) != nil {
			t.Error("bad request")
		}
		fmt.Fprintf(w, `{"device_code":"%s","user_code":"ABC","verification_url":"https://example.test","expires_in":600,"interval":5}`, body["client_id"])
	}))
	defer srv.Close()
	s.Trakt.BaseURL = srv.URL
	for user, want := range map[int]string{alice: "private", int(bob): "shared"} {
		resp, err := s.StartDeviceAuth(t.Context(), user, "trakt", "", "")
		if err != nil || resp.DeviceCode != want {
			t.Fatal("device request used wrong app", err)
		}
	}
	if _, _, err = s.PollDeviceAuth(t.Context(), alice, "trakt", "code", "shared", ""); !errors.Is(err, ErrInvalidInput) {
		t.Fatal("mismatched poll accepted")
	}
}
