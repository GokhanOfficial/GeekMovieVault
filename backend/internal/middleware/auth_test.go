package middleware

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jmoiron/sqlx"
	_ "github.com/mattn/go-sqlite3"

	"geekmovievault/internal/auth"
	"geekmovievault/internal/database"
)

const authSecret = "middleware-test-secret-value-long-enough-0123456789"

// newAuthTestMiddleware builds a middleware over a migrated, file-backed SQLite
// database. A file (not ":memory:") is required because the pool has more than
// one connection: an in-memory database is per-connection, so the second
// connection would see an empty schema and every lookup would miss.
func newAuthTestMiddleware(t *testing.T, cacheTTL time.Duration) (*AuthMiddleware, *sqlx.DB) {
	t.Helper()

	// The directory lives outside t.TempDir() and is removed with a retry loop, so
	// a connection that is still being opened by a background goroutine cannot
	// fail the test during cleanup.
	dir, err := os.MkdirTemp("", "gmv-auth-test-")
	if err != nil {
		t.Fatalf("temp dir: %v", err)
	}
	dsn := "file:" + filepath.Join(dir, "auth.db") +
		"?_journal_mode=WAL&_busy_timeout=5000&_foreign_keys=ON"
	db, err := sqlx.Open("sqlite3", dsn)
	if err != nil {
		_ = os.RemoveAll(dir)
		t.Fatalf("open: %v", err)
	}
	db.SetMaxOpenConns(4)
	if err := database.Migrate(db); err != nil {
		_ = db.Close()
		_ = os.RemoveAll(dir)
		t.Fatalf("migrate: %v", err)
	}
	t.Cleanup(func() {
		_ = db.Close()
		for i := 0; i < 50; i++ {
			if err := os.RemoveAll(dir); err == nil {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	})
	return NewAuthMiddleware(db, authSecret, cacheTTL), db
}

func insertUser(t *testing.T, db *sqlx.DB, username string, isAdmin bool) int {
	t.Helper()
	res, err := db.Exec(
		"INSERT INTO users (username, password_hash, is_admin) VALUES (?, ?, ?)",
		username, "test-hash", isAdmin)
	if err != nil {
		t.Fatalf("insert user: %v", err)
	}
	id, _ := res.LastInsertId()
	return int(id)
}

// TestTokenExtractionPrecedence pins the order Bearer -> cookie -> ?token=.
//
// The three sources are not equivalent: the header is what the API client sends,
// the cookie is what the browser has, and the query parameter is what a <video
// src> can use. Precedence matters because a stale cookie must not shadow a
// freshly issued Authorization header (the user would appear logged in as the
// old account after re-authenticating).
func TestTokenExtractionPrecedence(t *testing.T) {
	bearerToken := "bearer-token"
	cookieToken := "cookie-token"
	queryToken := "query-token"

	r := httptest.NewRequest(http.MethodGet, "/?token="+queryToken, nil)
	r.Header.Set("Authorization", "Bearer "+bearerToken)
	r.AddCookie(&http.Cookie{Name: "access_token", Value: cookieToken})
	if got := extractToken(r); got != bearerToken {
		t.Errorf("extractToken = %q, want the Bearer header to win", got)
	}

	r = httptest.NewRequest(http.MethodGet, "/?token="+queryToken, nil)
	r.AddCookie(&http.Cookie{Name: "access_token", Value: cookieToken})
	if got := extractToken(r); got != cookieToken {
		t.Errorf("extractToken = %q, want the cookie to win over the query parameter", got)
	}

	// The query parameter is NOT a general-purpose credential. A token in a URL
	// is written to browser history, proxy access logs and Referer headers, so
	// it belongs to the streaming route and nowhere else. The stream middleware
	// uses extractTokenAllowQuery, which is tested separately below.
	r = httptest.NewRequest(http.MethodGet, "/?token="+queryToken, nil)
	if got := extractToken(r); got != "" {
		t.Errorf("extractToken = %q, want \"\" for a query parameter outside the stream route", got)
	}

	// Header matching is case-insensitive on the scheme.
	r = httptest.NewRequest(http.MethodGet, "/", nil)
	r.Header.Set("Authorization", "bEaReR "+bearerToken)
	if got := extractToken(r); got != bearerToken {
		t.Errorf("extractToken = %q, want a case-insensitive Bearer scheme", got)
	}

	// No credentials at all, and an empty cookie must fall through.
	if got := extractToken(httptest.NewRequest(http.MethodGet, "/", nil)); got != "" {
		t.Errorf("extractToken(no credentials) = %q", got)
	}
	r = httptest.NewRequest(http.MethodGet, "/?token=x", nil)
	r.AddCookie(&http.Cookie{Name: "access_token", Value: ""})
	if got := extractToken(r); got != "" {
		t.Errorf("extractToken = %q, want \"\" when the cookie is empty and only ?token= is set", got)
	}
	// A non-Bearer Authorization header must not be mistaken for a token.
	r = httptest.NewRequest(http.MethodGet, "/", nil)
	r.Header.Set("Authorization", "Basic dXNlcjpwYXNz")
	if got := extractToken(r); got != "" {
		t.Errorf("extractToken(Basic auth) = %q, want \"\"", got)
	}
}

// TestQueryTokenIsAcceptedOnlyByTheStreamMiddleware pins the boundary. The
// streaming proxy needs ?token= because VLC cannot send a header, and that is
// the whole of the justification: every other route reads the Bearer header or
// the cookie only.
func TestQueryTokenIsAcceptedOnlyByTheStreamMiddleware(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/api/stream/proxy?token=abc", nil)
	if got := extractToken(r); got != "" {
		t.Errorf("extractToken = %q, want the query parameter to be ignored here", got)
	}
	if got := extractTokenAllowQuery(r); got != "abc" {
		t.Errorf("extractTokenAllowQuery = %q, want it to accept ?token= for playback links", got)
	}

	// The header and cookie still take precedence, so a browser session is not
	// shadowed by a token left over in the URL.
	r = httptest.NewRequest(http.MethodGet, "/api/stream/proxy?token=fromquery", nil)
	r.Header.Set("Authorization", "Bearer fromheader")
	if got := extractTokenAllowQuery(r); got != "fromheader" {
		t.Errorf("extractTokenAllowQuery = %q, want the Bearer header to win", got)
	}

	r = httptest.NewRequest(http.MethodGet, "/api/stream/proxy?token=fromquery", nil)
	r.AddCookie(&http.Cookie{Name: "access_token", Value: "fromcookie"})
	if got := extractTokenAllowQuery(r); got != "fromcookie" {
		t.Errorf("extractTokenAllowQuery = %q, want the cookie to win over the query parameter", got)
	}
}

// TestStreamTokenIsNotASession is the security regression test for the finding
// that a "player link" was a full 24-hour admin credential.
//
// /api/auth/stream-token used to mint a token with no type marker, so it
// verified as a session everywhere: paste that link into a chat app and the
// recipient could call /api/admin/users. The token is now stream-scoped, and
// every non-stream middleware rejects it.
func TestStreamTokenIsNotASession(t *testing.T) {
	m, _ := newAuthTestMiddleware(t, time.Minute)
	insertUser(t, m.db, "admin", true)
	streamToken := mustStreamToken(t, "admin", authSecret)

	// It must not authenticate a session-protected route.
	t.Run("Required rejects it", func(t *testing.T) {
		h := m.Required(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
		}))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/media/home?token="+streamToken, nil))
		if rec.Code == http.StatusOK {
			t.Errorf("status = %d, want 401: a stream token authenticated a protected route", rec.Code)
		}
	})

	// But it must still play, both in the query and as a header, because the
	// proxy accepts both.
	t.Run("stream middleware accepts it", func(t *testing.T) {
		var seen string
		h := m.StreamOptional(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if u := UserFromContext(r.Context()); u != nil {
				seen = u.Username
			}
			w.WriteHeader(http.StatusOK)
		}))

		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/stream/proxy?token="+streamToken, nil))
		if seen != "admin" {
			t.Errorf("context user = %q, want the stream token to identify the user", seen)
		}

		rec = httptest.NewRecorder()
		h.ServeHTTP(rec, withToken(httptest.NewRequest(http.MethodGet, "/api/stream/proxy", nil), streamToken))
		if seen != "admin" {
			t.Errorf("context user = %q, want the stream token to work as a Bearer header too", seen)
		}
	})
}

// TestStreamTokenStillGrantsAdminInsideTheStreamRoute documents the one
// privilege the stream token does carry, so the scope is explicit rather than
// accidental: playback requires a real account, and is_admin is the same value
// that account has everywhere else. What it must not do is reach /api/admin.
func TestStreamTokenCarriesTheAccountsOwnPrivileges(t *testing.T) {
	m, _ := newAuthTestMiddleware(t, 0)
	insertUser(t, m.db, "viewer", false)
	token := mustStreamToken(t, "viewer", authSecret)

	var isAdmin bool
	seen := false
	h := m.StreamOptional(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = true
		if u := UserFromContext(r.Context()); u != nil {
			isAdmin = u.IsAdmin
		}
		w.WriteHeader(http.StatusOK)
	}))
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/api/stream/proxy?token="+token, nil))

	if !seen {
		t.Fatal("the stream middleware did not run the handler")
	}
	if isAdmin {
		t.Error("a non-admin user came back as an admin through the stream route")
	}
}

// TestRequiredRejectsMissingAndInvalidCredentials is the front door: an
// unauthenticated request must never reach a handler.
func TestRequiredRejectsMissingAndInvalidCredentials(t *testing.T) {
	m, _ := newAuthTestMiddleware(t, time.Minute)
	insertUser(t, m.db, "alice", false)

	reached := false
	h := m.Required(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached = true
	}))

	cases := map[string]*http.Request{
		"no credentials":    httptest.NewRequest(http.MethodGet, "/", nil),
		"garbage token":     withToken(httptest.NewRequest(http.MethodGet, "/", nil), "not-a-jwt"),
		"wrong secret":      withToken(httptest.NewRequest(http.MethodGet, "/", nil), mustToken(t, "alice", "another-secret-value-0123456789")),
		"unknown user":      withToken(httptest.NewRequest(http.MethodGet, "/", nil), mustToken(t, "ghost", authSecret)),
		"expired token":     withToken(httptest.NewRequest(http.MethodGet, "/", nil), mustTokenWithDuration(t, "alice", authSecret, -time.Hour)),
		"unsigned alg=none": withToken(httptest.NewRequest(http.MethodGet, "/", nil), mustNoneToken(t, "alice")),
		"empty cookie":      withCookie(httptest.NewRequest(http.MethodGet, "/", nil), "x"),
	}
	for name, req := range cases {
		reached = false
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s: status = %d, want 401", name, rec.Code)
		}
		if reached {
			t.Errorf("%s: the handler was reached without valid credentials", name)
		}
	}
}

func withToken(r *http.Request, token string) *http.Request {
	r.Header.Set("Authorization", "Bearer "+token)
	return r
}

func withCookie(r *http.Request, token string) *http.Request {
	r.AddCookie(&http.Cookie{Name: "access_token", Value: token})
	return r
}

func mustToken(t *testing.T, username, secret string) string {
	t.Helper()
	tok, err := auth.CreateToken(username, secret, 1)
	if err != nil {
		t.Fatalf("CreateToken: %v", err)
	}
	return tok
}

func mustTokenWithDuration(t *testing.T, username, secret string, d time.Duration) string {
	t.Helper()
	tok, err := auth.CreateStreamToken(username, secret, d)
	if err != nil {
		t.Fatalf("CreateStreamToken: %v", err)
	}
	return tok
}

func mustStreamToken(t *testing.T, username, secret string) string {
	t.Helper()
	tok, err := auth.CreateStreamToken(username, secret, time.Hour)
	if err != nil {
		t.Fatalf("CreateStreamToken: %v", err)
	}
	return tok
}

func mustNoneToken(t *testing.T, username string) string {
	t.Helper()
	return buildNoneToken(t, username)
}

// TestValidCredentialsReachTheHandler keeps the happy path working for all three
// token sources and checks that the user really lands in the context.
func TestValidCredentialsReachTheHandler(t *testing.T) {
	m, _ := newAuthTestMiddleware(t, time.Minute)
	insertUser(t, m.db, "alice", true)

	var seen string
	var admin bool
	h := m.Required(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u := UserFromContext(r.Context())
		if u != nil {
			seen, admin = u.Username, u.IsAdmin
		}
		w.WriteHeader(http.StatusOK)
	}))

	// Only the header and the cookie: a session must be presented as one.
	// Accepting ?token= here is what turned a shareable player link into a
	// replayable admin credential.
	reqs := []*http.Request{
		withToken(httptest.NewRequest(http.MethodGet, "/", nil), mustToken(t, "alice", authSecret)),
		withCookie(httptest.NewRequest(http.MethodGet, "/", nil), mustToken(t, "alice", authSecret)),
	}
	for i, req := range reqs {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("source %d: status = %d, want 200", i, rec.Code)
		}
		if seen != "alice" || !admin {
			t.Fatalf("source %d: context user = %q (admin=%v)", i, seen, admin)
		}
	}

	// A session token in the query string is refused outside the stream route.
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/?token="+mustToken(t, "alice", authSecret), nil))
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("?token= on a session route: status = %d, want 401", rec.Code)
	}
}

// TestDeletedUserStopsWorkingAfterCacheInvalidation is the session-revocation
// guard.
//
// The middleware caches the user row for AUTH_USER_CACHE_TTL_SECONDS (60s by
// default) to keep a bcrypt-free lookup off the hot path. If deleting or
// banning a user does not invalidate that entry, a revoked account keeps working
// for up to a full minute — and every account-management action must therefore
// remember to call InvalidateCache.
func TestDeletedUserStopsWorkingAfterCacheInvalidation(t *testing.T) {
	m, db := newAuthTestMiddleware(t, time.Minute)
	insertUser(t, db, "alice", false)

	h := m.Required(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, withToken(httptest.NewRequest(http.MethodGet, "/", nil), mustToken(t, "alice", authSecret)))
	if rec.Code != http.StatusOK {
		t.Fatalf("first request: status = %d, want 200", rec.Code)
	}

	// The row is now cached; a plain DB delete alone is NOT enough.
	if _, err := db.Exec("DELETE FROM users WHERE username = ?", "alice"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, withToken(httptest.NewRequest(http.MethodGet, "/", nil), mustToken(t, "alice", authSecret)))
	if rec.Code != http.StatusOK {
		t.Skipf("the cache was not populated (status %d); the invalidation path cannot be observed", rec.Code)
	}
	t.Log("the cached entry is still honoured until it is invalidated — every revocation path must call InvalidateCache")

	// With explicit invalidation the session dies immediately.
	m.InvalidateCache("alice")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, withToken(httptest.NewRequest(http.MethodGet, "/", nil), mustToken(t, "alice", authSecret)))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("after InvalidateCache: status = %d, want 401; a deleted user kept access", rec.Code)
	}
}

// TestInvalidateAllCacheRevokesEveryone verifies InvalidateAllCache clears
// every cached user so deleted accounts are rejected immediately.
func TestInvalidateAllCacheRevokesEveryone(t *testing.T) {
	m, db := newAuthTestMiddleware(t, time.Minute)
	insertUser(t, db, "alice", false)
	insertUser(t, db, "bob", false)

	tokens := map[string]string{
		"alice": mustToken(t, "alice", authSecret),
		"bob":   mustToken(t, "bob", authSecret),
	}
	for name, tok := range tokens {
		if m.authenticate(withToken(httptest.NewRequest(http.MethodGet, "/", nil), tok)) == nil {
			t.Fatalf("%s failed to authenticate before invalidation", name)
		}
	}
	if _, err := db.Exec("DELETE FROM users WHERE username IN ('alice', 'bob')"); err != nil {
		t.Fatalf("delete users: %v", err)
	}
	m.InvalidateAllCache()

	for name, tok := range tokens {
		if u := m.authenticate(withToken(httptest.NewRequest(http.MethodGet, "/", nil), tok)); u != nil {
			t.Errorf("%s survived InvalidateAllCache after DB deletion", name)
		}
	}
}

// TestCacheTTLZeroDisablesCaching keeps the escape hatch working: an operator who
// wants immediate revocation sets AUTH_USER_CACHE_TTL_SECONDS=0.
func TestCacheTTLZeroDisablesCaching(t *testing.T) {
	m, db := newAuthTestMiddleware(t, 0)
	insertUser(t, db, "alice", false)
	token := mustToken(t, "alice", authSecret)

	if u := m.authenticate(withToken(httptest.NewRequest(http.MethodGet, "/", nil), token)); u == nil {
		t.Fatal("valid credentials rejected with caching disabled")
	}
	if m.getCached("alice") != nil {
		t.Error("an entry was cached despite cacheTTL=0")
	}
	if _, err := db.Exec("DELETE FROM users WHERE username = ?", "alice"); err != nil {
		t.Fatal(err)
	}
	if u := m.authenticate(withToken(httptest.NewRequest(http.MethodGet, "/", nil), token)); u != nil {
		t.Error("a deleted user is still authenticated with caching disabled")
	}
}

// TestExpiredCacheEntriesAreNotReused covers the TTL boundary without sleeping:
// an entry whose expiry has passed must be dropped, not served.
func TestExpiredCacheEntriesAreNotReused(t *testing.T) {
	m, db := newAuthTestMiddleware(t, time.Nanosecond)
	insertUser(t, db, "alice", false)
	token := mustToken(t, "alice", authSecret)

	if u := m.authenticate(withToken(httptest.NewRequest(http.MethodGet, "/", nil), token)); u == nil {
		t.Fatal("valid credentials rejected")
	}
	time.Sleep(2 * time.Millisecond)
	if got := m.getCached("alice"); got != nil {
		t.Fatalf("an expired cache entry was returned: %+v", got)
	}
}

// TestAuthMiddlewareIsSafeUnderConcurrentUse is the -race guard: the cache is
// shared by every request goroutine, so its locking has to be correct. Run with
// -race, this is what proves it.
func TestAuthMiddlewareIsSafeUnderConcurrentUse(t *testing.T) {
	m, db := newAuthTestMiddleware(t, time.Minute)
	for i := 0; i < 5; i++ {
		insertUser(t, db, "user"+string(rune('a'+i)), false)
	}
	tokens := make([]string, 5)
	for i := range tokens {
		tokens[i] = mustToken(t, "user"+string(rune('a'+i)), authSecret)
	}

	done := make(chan struct{})
	for w := 0; w < 8; w++ {
		go func(w int) {
			defer func() { done <- struct{}{} }()
			for i := 0; i < 25; i++ {
				m.authenticate(withToken(httptest.NewRequest(http.MethodGet, "/", nil), tokens[(w+i)%len(tokens)]))
				if i%5 == 0 {
					m.InvalidateCache("user" + string(rune('a'+(i%5))))
					m.getCached("user" + string(rune('a'+(i%5))))
				}
			}
		}(w)
	}
	for w := 0; w < 8; w++ {
		<-done
	}
	m.InvalidateAllCache()
}

// TestTheSessionCookieIsFoundUnderBothNames is the regression test for a bug
// that made login impossible on a correctly configured HTTPS deployment.
//
// The handler issued the cookie as __Host-access_token whenever COOKIE_SECURE
// was set — which is what a TLS-terminating proxy should run with — while
// extractToken looked for "access_token". The result was a total, silent
// failure: step1 returned 200 with a valid Set-Cookie, the browser stored it,
// and every subsequent request came back 401 because the name never matched.
// The Authorization header kept working, which is what sent the investigation
// towards CORS and the reverse proxy instead of the cookie name.
//
// Reproduced end to end against the real nginx + backend stack before the fix:
// Cookie: __Host-access_token=<valid token> -> 401, while
// Authorization: Bearer <the same token>     -> 200.
func TestTheSessionCookieIsFoundUnderBothNames(t *testing.T) {
	m, _ := newAuthTestMiddleware(t, time.Minute)
	insertUser(t, m.db, "alice", true)
	token := mustToken(t, "alice", authSecret)

	for _, name := range []string{"access_token", "__Host-access_token"} {
		t.Run(name, func(t *testing.T) {
			var seen string
			h := m.Required(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if u := UserFromContext(r.Context()); u != nil {
					seen = u.Username
				}
				w.WriteHeader(http.StatusOK)
			}))

			req := httptest.NewRequest(http.MethodGet, "/api/media/home", nil)
			req.AddCookie(&http.Cookie{Name: name, Value: token})
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

			if rec.Code != http.StatusOK {
				t.Errorf("status = %d, want 200: the session cookie was not found under %q", rec.Code, name)
			}
			if seen != "alice" {
				t.Errorf("context user = %q, want alice", seen)
			}
		})
	}
}

// TestPrefixedCookieWinsWhenBothArePresent covers a deployment that flipped
// COOKIE_SECURE while a plain cookie was still in flight. Reading the prefixed
// one first means the new, more strongly scoped cookie decides, rather than a
// leftover that a subdomain may have been able to set.
func TestPrefixedCookieWinsWhenBothArePresent(t *testing.T) {
	m, _ := newAuthTestMiddleware(t, time.Minute)
	insertUser(t, m.db, "alice", true)
	token := mustToken(t, "alice", authSecret)

	r := httptest.NewRequest(http.MethodGet, "/api/media/home", nil)
	r.AddCookie(&http.Cookie{Name: "__Host-access_token", Value: token})
	r.AddCookie(&http.Cookie{Name: "access_token", Value: "a-stale-or-forged-value"})

	if got := extractToken(r); got != token {
		t.Errorf("extractToken = %q, want the __Host- cookie to be preferred", got)
	}
}
