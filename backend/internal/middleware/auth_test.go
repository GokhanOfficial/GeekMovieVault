package middleware

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jmoiron/sqlx"
	_ "github.com/mattn/go-sqlite3"

	"geekmovievault/internal/auth"
	"geekmovievault/internal/config"
	"geekmovievault/internal/database"
	"geekmovievault/internal/kratos"
	"geekmovievault/internal/kratos/kratostest"
	"geekmovievault/internal/models"
)

const authSecret = "middleware-test-secret-value-long-enough-0123456789"

func newAuthTest(t *testing.T) (*AuthMiddleware, *sqlx.DB, *kratostest.Server) {
	t.Helper()
	db, err := sqlx.Open("sqlite3", "file:"+filepath.Join(t.TempDir(), "auth.db")+"?_journal_mode=WAL&_busy_timeout=5000&_foreign_keys=ON")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := database.Migrate(db); err != nil {
		t.Fatal(err)
	}
	fake := kratostest.New(t)
	cfg := &config.Config{JWTSecret: authSecret, Kratos: config.KratosConfig{AdminRole: "admin", AdminEmails: "listed@example.com"}}
	return NewAuthMiddleware(db, kratos.NewClient(fake.URL), cfg), db, fake
}

// signIn creates an account and a session whose cookie value is username.
func signIn(db *sqlx.DB, fake *kratostest.Server, username string, approved bool, role string) {
	db.MustExec("INSERT INTO users (username, password_hash) VALUES (?, '')", username)
	db.MustExec(`INSERT INTO kratos_identities (user_id, identity_id, email, approved)
		SELECT id, 'id-' || username, username || '@example.com', ? FROM users WHERE username = ?`, approved, username)
	fake.Set(username, kratostest.Session{IdentityID: "id-" + username, Email: username + "@example.com", Metadata: map[string]any{"role": role}})
}

// serve runs the request through wrap and reports the user the handler saw.
func serve(wrap func(http.Handler) http.Handler, r *http.Request) (rec *httptest.ResponseRecorder, username string, admin bool) {
	rec = httptest.NewRecorder()
	wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u := UserFromContext(r.Context()); u != nil {
			username, admin = u.Username, u.IsAdmin
		}
	})).ServeHTTP(rec, r)
	return rec, username, admin
}

func requestAs(method, token string) *http.Request {
	r := httptest.NewRequest(method, "/api/x", nil)
	if token != "" {
		kratostest.AddCookie(r, token)
	}
	return r
}

func TestAccessLevels(t *testing.T) {
	m, db, fake := newAuthTest(t)
	signIn(db, fake, "viewer", true, "user")
	signIn(db, fake, "waiting", false, "user")
	signIn(db, fake, "root", true, "admin")
	signIn(db, fake, "listed", true, "")
	fake.Set("halfway", kratostest.Session{IdentityID: "id-root", NeedsAAL2: true})
	// A users.is_admin left over from an older version grants nothing.
	signIn(db, fake, "legacy", true, "")
	db.MustExec("UPDATE users SET is_admin = 1 WHERE username = 'legacy'")

	for _, tc := range []struct {
		token           string
		required, admin int
		code            string
	}{
		{"viewer", 200, 403, "admin_required"},
		{"legacy", 200, 403, "admin_required"},
		{"waiting", 403, 403, "approval_required"},
		{"root", 200, 200, ""},
		{"listed", 200, 200, ""},
		{"halfway", 401, 401, "second_factor_required"},
		{"unknown", 401, 401, "authentication_required"},
		{"", 401, 401, "authentication_required"},
	} {
		reqRec, _, _ := serve(m.Required, requestAs("GET", tc.token))
		if reqRec.Code != tc.required {
			t.Errorf("%q: Required = %d, want %d", tc.token, reqRec.Code, tc.required)
		}
		if reqRec.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%q: Required Cache-Control = %q, want no-store", tc.token, reqRec.Header().Get("Cache-Control"))
		}
		rec, username, isAdmin := serve(m.AdminRequired, requestAs("GET", tc.token))
		if rec.Code != tc.admin || !strings.Contains(rec.Body.String(), tc.code) {
			t.Errorf("%q: AdminRequired = %d %s, want %d %s", tc.token, rec.Code, rec.Body, tc.admin, tc.code)
		}
		if rec.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%q: an admin answer can be stored", tc.token)
		}
		if tc.admin == 200 && (username != tc.token || !isAdmin) {
			t.Errorf("%q: handler saw %q admin=%v", tc.token, username, isAdmin)
		}
	}
}

// TestRevocationIgnoresTheWhoamiCache: the identity may come from the cache, the
// approval may not.
func TestRevocationIgnoresTheWhoamiCache(t *testing.T) {
	m, db, fake := newAuthTest(t)
	signIn(db, fake, "viewer", true, "")
	if rec, _, _ := serve(m.Required, requestAs("GET", "viewer")); rec.Code != 200 {
		t.Fatalf("status = %d", rec.Code)
	}
	db.MustExec("UPDATE kratos_identities SET approved = 0")
	if rec, _, _ := serve(m.Required, requestAs("GET", "viewer")); rec.Code != 403 {
		t.Errorf("status = %d right after the revocation, want 403", rec.Code)
	}
}

func TestMutationsNeedOurOrigin(t *testing.T) {
	m, db, fake := newAuthTest(t)
	signIn(db, fake, "root", true, "admin")
	for _, wrap := range []func(http.Handler) http.Handler{m.Required, m.AdminRequired} {
		for origin, want := range map[string]int{"https://attacker.example": 403, "http://example.com": 200, "": 200} {
			for _, method := range []string{"POST", "PUT", "PATCH", "DELETE"} {
				r := requestAs(method, "root")
				if origin != "" {
					r.Header.Set("Origin", origin)
				}
				if rec, _, _ := serve(wrap, r); rec.Code != want {
					t.Errorf("%s from %q = %d, want %d", method, origin, rec.Code, want)
				}
			}
			r := requestAs("GET", "root")
			r.Header.Set("Origin", origin)
			if rec, _, _ := serve(wrap, r); rec.Code != 200 {
				t.Errorf("GET from %q = %d, want 200", origin, rec.Code)
			}
		}
	}
}

func TestStreamToken(t *testing.T) {
	m, db, fake := newAuthTest(t)
	signIn(db, fake, "root", true, "admin")
	signIn(db, fake, "waiting", false, "")
	mint := func(username, secret string, d time.Duration) string {
		token, err := auth.CreateStreamToken(username, auth.StreamScope{MediaID: "tmdb:movie:603"}, secret, d)
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
	valid := mint("root", authSecret, time.Hour)
	inQuery := func(token string) *http.Request {
		return httptest.NewRequest("GET", "/api/stream/play?token="+token, nil)
	}
	viewer := func(r *http.Request) (user *models.User, scope *auth.StreamScope) {
		m.StreamOptional(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			user, scope = RequireViewer(w, r)
		})).ServeHTTP(httptest.NewRecorder(), r)
		return user, scope
	}
	inHeader := httptest.NewRequest("GET", "/api/stream/play", nil)
	inHeader.Header.Set("Authorization", "bearer "+valid)

	for _, r := range []*http.Request{inQuery(valid), inHeader} {
		if rec, username, _ := serve(m.StreamOptional, r); rec.Code != 200 || username != "" {
			t.Errorf("stream route: %d, %q looks signed in", rec.Code, username)
		}
		if user, scope := viewer(r); user == nil || user.Username != "root" || user.IsAdmin || scope == nil || scope.MediaID != "tmdb:movie:603" {
			t.Errorf("viewer = %+v with scope %+v, want root without admin rights and the shared title", user, scope)
		}
		for _, wrap := range []func(http.Handler) http.Handler{m.Required, m.AdminRequired} {
			if rec, _, _ := serve(wrap, r); rec.Code != 401 {
				t.Errorf("a stream token opened an account route: %d", rec.Code)
			}
		}
	}
	if rec, _, _ := serve(m.StreamOptional, inQuery(mint("waiting", authSecret, time.Hour))); rec.Code != 403 {
		t.Errorf("unapproved account = %d, want 403", rec.Code)
	}
	for name, token := range map[string]string{
		"expired": mint("root", authSecret, -time.Minute), "foreign key": mint("root", "x"+authSecret, time.Hour),
		"deleted account": mint("nobody", authSecret, time.Hour), "garbage": "not-a-token", "none": "",
	} {
		if rec, username, _ := serve(m.StreamOptional, inQuery(token)); rec.Code != 200 || username != "" {
			t.Errorf("%s: %d user %q, want an anonymous pass", name, rec.Code, username)
		}
		if user, _ := viewer(inQuery(token)); user != nil {
			t.Errorf("%s: accepted as %q", name, user.Username)
		}
	}

	// The browser session wins, so opening a link does not limit a signed-in user.
	signedIn := inQuery(valid)
	kratostest.AddCookie(signedIn, "root")
	if user, scope := viewer(signedIn); user == nil || scope != nil {
		t.Errorf("signed in with a link: user %v, scope %+v, want no scope", user, scope)
	}

	// A handler that did not ask for the scope must not accept the link at all.
	rec := httptest.NewRecorder()
	m.StreamOptional(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if RequireUser(w, r) != nil {
			t.Error("RequireUser accepted a shared link")
		}
	})).ServeHTTP(rec, inQuery(valid))
	if rec.Code != 403 {
		t.Errorf("RequireUser on a shared link = %d, want 403", rec.Code)
	}
	byUser := UserOrClientKey(func(*http.Request) string { return "address" })
	m.StreamOptional(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		if key := byUser(r); !strings.HasPrefix(key, "user:") {
			t.Errorf("a shared link is limited by %q, want its owner", key)
		}
	})).ServeHTTP(httptest.NewRecorder(), inQuery(valid))

	// A shared link and its signed segments keep working while Kratos is down.
	fake.FailWith(http.StatusBadGateway)
	withBoth := inQuery(valid)
	kratostest.AddCookie(withBoth, "root")
	if user, _ := viewer(withBoth); user == nil || user.Username != "root" {
		t.Error("an outage broke a valid stream link")
	}
}

func TestRequireUserExplainsWhyNobodyIsSignedIn(t *testing.T) {
	m, db, fake := newAuthTest(t)
	signIn(db, fake, "viewer", true, "")
	gate := m.StreamOptional(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if RequireUser(w, r) != nil {
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	status := func(token string) int {
		rec := httptest.NewRecorder()
		gate.ServeHTTP(rec, requestAs("GET", token))
		return rec.Code
	}
	if got := status("viewer"); got != 204 {
		t.Errorf("signed in = %d, want 204", got)
	}
	if got := status(""); got != 401 {
		t.Errorf("anonymous = %d, want 401", got)
	}
	fake.FailWith(http.StatusBadGateway)
	if got := status("unseen"); got != 503 {
		t.Errorf("outage = %d, want 503", got)
	}
	rec := httptest.NewRecorder()
	if RequireUser(rec, requestAs("GET", "")) != nil || rec.Code != 401 {
		t.Errorf("no middleware = %d, want 401", rec.Code)
	}
}
