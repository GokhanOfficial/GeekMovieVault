package router

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"geekmovievault/internal/config"
	"geekmovievault/internal/kratos/kratostest"
)

// sessionUser asserts a 200 and returns the body's "user", which is nil for an
// anonymous visitor. The key itself has to be present: the frontend tells
// "signed out" from "not an answer" by it.
func sessionUser(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s), want 200", rec.Code, rec.Body.String())
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", cc)
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("body %q: %v", rec.Body.String(), err)
	}
	user, present := body["user"]
	if !present {
		t.Fatalf("body %q has no user key", rec.Body.String())
	}
	if user == nil {
		return nil
	}
	return user.(map[string]any)
}

// TestSessionAnswersAnonymousVisitorsWith200 is the reason the route exists: the
// login page asks who is signed in on its first load, and a 401 there is a red
// console error for a visitor who has done nothing wrong.
func TestSessionAnswersAnonymousVisitorsWith200(t *testing.T) {
	srv, _, _ := newTestServer(t, nil)
	if user := sessionUser(t, get(t, srv, "/api/auth/session", "")); user != nil {
		t.Errorf("user = %v, want null", user)
	}
}

// TestSessionMatchesMeForASignedInUser: the two must describe the same account
// the same way, because the frontend uses them interchangeably.
func TestSessionMatchesMeForASignedInUser(t *testing.T) {
	srv, db, _ := newTestServer(t, nil)
	token := insertTestUser(t, db, "alice", true)

	user := sessionUser(t, get(t, srv, "/api/auth/session", token))
	if user == nil {
		t.Fatal("user = null for a valid session")
	}
	if user["is_admin"] != true {
		t.Errorf("is_admin = %v for the Kratos admin role", user["is_admin"])
	}
	var me map[string]any
	if err := json.Unmarshal(get(t, srv, "/api/auth/me", token).Body.Bytes(), &me); err != nil {
		t.Fatal(err)
	}
	if len(user) != len(me) {
		t.Errorf("session user %v and /me %v differ", user, me)
	}
	for k, v := range me {
		if user[k] != v {
			t.Errorf("%s = %v, /me says %v", k, user[k], v)
		}
	}
}

// TestSessionReadsAnythingButALiveSessionAsSignedOut: no credential that /me
// refuses may name an account here.
func TestSessionReadsAnythingButALiveSessionAsSignedOut(t *testing.T) {
	srv, db, _ := newTestServer(t, nil)
	valid := insertTestUser(t, db, "alice", false)
	alice := kratostest.Session{IdentityID: "identity-alice", Email: "alice@example.com"}
	inactive, expired, halfway := alice, alice, alice
	inactive.Inactive = true
	expired.ExpiresAt = time.Now().Add(-time.Minute)
	halfway.NeedsAAL2 = true
	fakeKratos(db).Set("inactive", inactive)
	fakeKratos(db).Set("expired", expired)
	fakeKratos(db).Set("halfway", halfway)

	for name, code := range map[string]string{
		"inactive": "authentication_required",
		"expired":  "authentication_required",
		"unknown":  "authentication_required",
		"halfway":  "second_factor_required",
	} {
		t.Run(name, func(t *testing.T) {
			rec := get(t, srv, "/api/auth/session", name)
			if user := sessionUser(t, rec); user != nil {
				t.Errorf("user = %v, want null", user)
			}
			if got := strings.Contains(rec.Body.String(), `"second_factor_required":true`); got != (name == "halfway") {
				t.Errorf("second factor hint = %v (%s)", got, rec.Body)
			}
			me := get(t, srv, "/api/auth/me", name)
			if me.Code != http.StatusUnauthorized || !strings.Contains(me.Body.String(), code) {
				t.Errorf("/me = %d %s, want 401 %s", me.Code, me.Body, code)
			}
		})
	}

	// A stream token is a playback credential, never a session.
	var minted struct{ Token string }
	if err := json.Unmarshal(get(t, srv, "/api/auth/stream-token?media=tmdb:movie:603", valid).Body.Bytes(), &minted); err != nil || minted.Token == "" {
		t.Fatalf("no stream token (%v)", err)
	}
	if user := sessionUser(t, get(t, srv, "/api/auth/session?token="+minted.Token, "")); user != nil {
		t.Errorf("query token: user = %v, want null", user)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/user/preferences", nil)
	req.Header.Set("Authorization", "Bearer "+minted.Token)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("bearer stream token on an account route = %d, want 401", rec.Code)
	}
}

// TestKratosOutageIsNotASignOut: a viewer must not be thrown to the login form
// because the identity service is restarting, and nobody may get in either.
func TestKratosOutageIsNotASignOut(t *testing.T) {
	srv, db, _ := newTestServer(t, nil)
	token := insertTestUser(t, db, "alice", true)
	fakeKratos(db).FailWith(http.StatusBadGateway)
	for _, path := range []string{"/api/auth/session", "/api/auth/me", "/api/user/preferences", "/api/admin/accounts"} {
		rec := get(t, srv, path, token)
		if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "session_check_failed") || rec.Header().Get("Retry-After") == "" {
			t.Errorf("%s = %d %s, want a 503 with Retry-After", path, rec.Code, rec.Body)
		}
	}
}

// TestFirstSignInWaitsForApproval covers a Kratos identity this server has never
// seen: it gets an account, but nothing opens before an administrator approves.
func TestFirstSignInWaitsForApproval(t *testing.T) {
	srv, db, _ := newTestServer(t, nil)
	fakeKratos(db).Set("new", kratostest.Session{IdentityID: "identity-new", Email: "new@example.com", Name: "New Viewer"})

	rec := get(t, srv, "/api/auth/session", "new")
	user := sessionUser(t, rec)
	if user == nil || user["display_name"] != "New Viewer" || !strings.Contains(rec.Body.String(), `"pending_approval":true`) {
		t.Fatalf("session = %s, want a pending account", rec.Body)
	}
	if rec := get(t, srv, "/api/user/preferences", "new"); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "approval_required") {
		t.Errorf("pending account = %d %s, want 403 approval_required", rec.Code, rec.Body)
	}

	admin := insertTestUser(t, db, "root", true)
	req := httptest.NewRequest(http.MethodPut, fmt.Sprintf("/api/admin/accounts/%v/approval", user["id"]), strings.NewReader(`{"approved":true}`))
	kratostest.AddCookie(req, admin)
	req.Header.Set("Content-Type", "application/json")
	approval := httptest.NewRecorder()
	srv.ServeHTTP(approval, req)
	if approval.Code >= 300 {
		t.Fatalf("approval = %d %s", approval.Code, approval.Body)
	}
	if rec := get(t, srv, "/api/user/preferences", "new"); rec.Code != http.StatusOK {
		t.Errorf("approved account = %d, want 200 at once", rec.Code)
	}
}

// TestLogoutTakesEffectAtOnce: the whoami cache must not keep a session alive
// after the user signed out, under any Cookie header it was cached with.
func TestLogoutTakesEffectAtOnce(t *testing.T) {
	srv, db, _ := newTestServer(t, nil)
	token := insertTestUser(t, db, "alice", false)
	if rec := get(t, srv, "/api/auth/me", token); rec.Code != http.StatusOK {
		t.Fatalf("/me = %d before the logout", rec.Code)
	}
	withExtra := httptest.NewRequest(http.MethodGet, "/api/auth/me", nil)
	withExtra.AddCookie(&http.Cookie{Name: "theme", Value: "dark"})
	kratostest.AddCookie(withExtra, token)
	srv.ServeHTTP(httptest.NewRecorder(), withExtra)

	logout := func(origin string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/auth/logout", nil)
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		kratostest.AddCookie(req, token)
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		return rec
	}
	if rec := logout("https://attacker.example"); rec.Code != http.StatusForbidden {
		t.Errorf("cross-site logout = %d, want 403", rec.Code)
	}
	if rec := logout("https://vault.example.com"); rec.Code != http.StatusOK {
		t.Fatalf("logout = %d %s", rec.Code, rec.Body)
	}
	// Kratos still answers for the cookie: the browser ends that session next.
	if user := sessionUser(t, get(t, srv, "/api/auth/session", token)); user != nil {
		t.Error("the session survived the logout")
	}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, withExtra)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("the other cached Cookie header = %d, want 401", rec.Code)
	}
	if rec := logout(""); rec.Code != http.StatusOK {
		t.Errorf("a second logout = %d, want 200", rec.Code)
	}
}

func TestAuthConfigNamesTheKratosAddresses(t *testing.T) {
	srv, _, _ := newTestServer(t, nil)
	if body := get(t, srv, "/api/auth/config", "").Body.String(); !strings.Contains(body, `"kratos_public_url":"/_auth"`) || !strings.Contains(body, `"portal_settings_url":null`) {
		t.Errorf("standalone config = %s", body)
	}
	srv, _, _ = newTestServer(t, func(c *config.Config) {
		c.Kratos.PublicURL, c.Kratos.PortalSettingsURL = "https://id.example.com", "https://auth.example.com/settings"
	})
	if body := get(t, srv, "/api/auth/config", "").Body.String(); !strings.Contains(body, "https://id.example.com") || !strings.Contains(body, "https://auth.example.com/settings") {
		t.Errorf("central config = %s", body)
	}
}

// TestRetiredSignInRoutesAreGone keeps the old login surface from coming back.
func TestRetiredSignInRoutesAreGone(t *testing.T) {
	srv, _, _ := newTestServer(t, nil)
	for _, path := range []string{"/api/auth/oidc/start", "/api/auth/oidc/callback", "/api/auth/login", "/api/auth/login/step1"} {
		if rec := get(t, srv, path, ""); rec.Code != http.StatusNotFound {
			t.Errorf("%s = %d, want 404", path, rec.Code)
		}
	}
}

// TestSessionReportsADatabaseFailureAsAnOutage: "could not check" must not be
// answered as "signed out", or a database hiccup throws every viewer to the
// login form.
func TestSessionReportsADatabaseFailureAsAnOutage(t *testing.T) {
	srv, db, _ := newTestServer(t, nil)
	token := insertTestUser(t, db, "alice", false)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	rec := get(t, srv, "/api/auth/session", token)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", rec.Code)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", cc)
	}
	if strings.Contains(rec.Body.String(), "sql") || strings.Contains(rec.Body.String(), "alice") {
		t.Errorf("body %q leaks the failure", rec.Body.String())
	}
	// Nothing to look up, so an anonymous visitor still gets the login page.
	if user := sessionUser(t, get(t, srv, "/api/auth/session", "")); user != nil {
		t.Errorf("user = %v, want null", user)
	}
}

// TestSessionIsRateLimitedInItsOwnBucket: the route is open to anyone, so it is
// bounded, but a viewer who used up the search budget must not look
// signed out on the next reload.
func TestSessionIsRateLimitedInItsOwnBucket(t *testing.T) {
	srv, db, _ := newTestServer(t, func(c *config.Config) {
		c.RateLimitSearchPerMinute = 1
		c.RateLimitStreamPerMinute = 1
		c.RateLimitBurst = 1
	})
	token := insertTestUser(t, db, "alice", false)
	for i := 0; i < 5; i++ {
		get(t, srv, "/api/media/search?q=x", token)
		get(t, srv, "/api/stream/play", token)
	}

	if user := sessionUser(t, get(t, srv, "/api/auth/session", token)); user == nil {
		t.Fatal("an exhausted search budget hid the session")
	}
	var last *httptest.ResponseRecorder
	for i := 0; i < 5; i++ {
		last = get(t, srv, "/api/auth/session", token)
	}
	if last.Code != http.StatusTooManyRequests || last.Header().Get("Retry-After") == "" {
		t.Fatalf("status = %d, Retry-After = %q, want a 429 with a hint", last.Code, last.Header().Get("Retry-After"))
	}
}
