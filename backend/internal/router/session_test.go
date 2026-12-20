package router

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"geekmovievault/internal/auth"
	"geekmovievault/internal/config"
	"geekmovievault/internal/middleware"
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

	for _, cookie := range []string{middleware.SessionCookieName, middleware.PrefixedSessionCookieName} {
		req := httptest.NewRequest(http.MethodGet, "/api/auth/session", nil)
		req.AddCookie(&http.Cookie{Name: cookie, Value: token})
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		user := sessionUser(t, rec)
		if user == nil {
			t.Fatalf("%s: user = null for a valid session", cookie)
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
}

// TestSessionReadsAnythingButASessionTokenAsSignedOut: no credential that /me
// refuses may name an account here. The 2FA ticket matters most: it is handed
// out on a password alone, and honouring it would skip the second factor.
func TestSessionReadsAnythingButASessionTokenAsSignedOut(t *testing.T) {
	srv, db, _ := newTestServer(t, nil)
	valid := insertTestUser(t, db, "alice", false)

	must := func(token string, err error) string {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
	sessionSecret := auth.SessionKey(testSecret, "casdoor-session")
	tokens := map[string]string{
		"expired":         must(auth.CreateToken("alice", sessionSecret, -1)),
		"stream token":    must(auth.CreateStreamToken("alice", sessionSecret, time.Hour)),
		"other key":       must(auth.CreateToken("alice", "another-"+sessionSecret, 1)),
		"deleted account": must(auth.CreateToken("nobody", sessionSecret, 1)),
		"garbage":         "not-a-jwt",
	}
	for name, token := range tokens {
		t.Run(name, func(t *testing.T) {
			bearer := get(t, srv, "/api/auth/session", token)
			if user := sessionUser(t, bearer); user != nil {
				t.Errorf("bearer: user = %v, want null", user)
			}
			req := httptest.NewRequest(http.MethodGet, "/api/auth/session", nil)
			req.AddCookie(&http.Cookie{Name: middleware.SessionCookieName, Value: token})
			rec := httptest.NewRecorder()
			srv.ServeHTTP(rec, req)
			if user := sessionUser(t, rec); user != nil {
				t.Errorf("cookie: user = %v, want null", user)
			}
			// /me keeps its contract.
			if me := get(t, srv, "/api/auth/me", token); me.Code != http.StatusUnauthorized {
				t.Errorf("/me = %d, want 401", me.Code)
			}
		})
	}
	// A token in the query string is a playback credential, never a session.
	if user := sessionUser(t, get(t, srv, "/api/auth/session?token="+valid, "")); user != nil {
		t.Errorf("query token: user = %v, want null", user)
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
// bounded, but a viewer who used up the search or login budget must not look
// signed out on the next reload.
func TestSessionIsRateLimitedInItsOwnBucket(t *testing.T) {
	srv, db, _ := newTestServer(t, func(c *config.Config) {
		c.RateLimitSearchPerMinute = 1
		c.RateLimitLoginPerMinute = 1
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
	// The login start route itself stays usable (separate bucket from session).
	req := httptest.NewRequest(http.MethodGet, "/api/auth/oidc/start", nil)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code == http.StatusTooManyRequests {
		t.Errorf("oidc/start = %d: session checks must not spend the login budget", rec.Code)
	}
}
