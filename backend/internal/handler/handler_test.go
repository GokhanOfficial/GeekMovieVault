package handler

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jmoiron/sqlx"
	_ "github.com/mattn/go-sqlite3"

	"geekmovievault/internal/config"
	"geekmovievault/internal/database"
	"geekmovievault/internal/kratos"
	"geekmovievault/internal/manifests"
	"geekmovievault/internal/middleware"
	"geekmovievault/internal/models"
)

// TestMain silences slog. Several tests deliberately provoke upstream failures
// and database errors, and the resulting warning lines drown the test output.
// The warnings themselves are asserted through the response payloads, not by
// reading the log.
func TestMain(m *testing.M) {
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	os.Exit(m.Run())
}

// ---------------------------------------------------------------------------
// Catalogue fakes
// ---------------------------------------------------------------------------

// The handler codes against two interfaces (catalog.Catalog and provider.Sources)
// so the tests never touch the network. Both fakes live in fake_catalog_test.go;
// the constructors below are the only way a test should obtain one.

// ---------------------------------------------------------------------------
// Database + handler helpers
// ---------------------------------------------------------------------------

// newTestDB opens a migrated, file-backed database.
//
// A file (never ":memory:") is mandatory: the pool has six connections and
// SQLite gives every connection its own empty in-memory database, so a second
// connection would see no tables at all. Each test gets its own directory, so no
// two tests share state.
//
// The directory is created outside t.TempDir() and removed with a retry loop:
// several handlers deliberately do work in a background goroutine (page-visit
// logging, favourite cache warming) that can still touch SQLite for a few
// milliseconds after the test body returns, recreating the -wal/-shm files while
// the directory is being emptied. Without the retry the *cleanup* fails with
// "directory not empty" — a race that is not a behaviour under test.
func newTestDB(t *testing.T) *sqlx.DB {
	t.Helper()
	dir, err := os.MkdirTemp("", "gmv-handler-test-")
	if err != nil {
		t.Fatalf("temp dir: %v", err)
	}
	dsn := "file:" + filepath.Join(dir, "test.db") +
		"?_journal_mode=WAL&_busy_timeout=5000&_foreign_keys=ON"
	db, err := sqlx.Open("sqlite3", dsn)
	if err != nil {
		_ = os.RemoveAll(dir)
		t.Fatalf("open db: %v", err)
	}
	db.SetMaxOpenConns(6)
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
		t.Logf("could not remove the temp database directory %s", dir)
	})
	return db
}

// newTestHandler builds a Handler wired to the catalogue fake and a real
// database.
func newTestHandler(t *testing.T) (*Handler, *fakeCatalog) {
	t.Helper()
	h, catalogFake, _ := newTestHandlerWithSources(t)
	return h, catalogFake
}

// newTestHandlerWithSources also hands back the provider fake, for the tests
// that drive GET /api/media/{id}/sources.
func newTestHandlerWithSources(t *testing.T) (*Handler, *fakeCatalog, *fakeSources) {
	t.Helper()
	db := newTestDB(t)
	catalogFake := newFakeCatalog()
	sourcesFake := newFakeSources()
	cfg := &config.Config{
		JWTSecret: "handler-test-secret-value-long-enough-0123456789",
	}
	h := &Handler{
		DB:        db,
		Config:    cfg,
		Catalog:   catalogFake,
		Providers: sourcesFake,
		Auth:      middleware.NewAuthMiddleware(db, kratos.NewClient("http://kratos.invalid"), cfg),
		// The manifest store is wired for the same reason production wires it: the
		// fan-out request reads its provider order from provider_stats. Leaving it nil
		// here would have made the ordering read dead in every test, which is exactly
		// the failure TestStreamOrderComesFromStats exists to catch — a test that
		// passes because the feature is absent.
		Manifests: manifests.NewStore(db),
	}
	// media_cache writes run on a background worker that only the Handler's
	// Close stops. Without this the test binary leaks one goroutine per handler,
	// and a test that asserts "the row is there" has nothing to synchronise on.
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = h.Close(ctx)
	})
	return h, catalogFake, sourcesFake
}

// drainCacheWrites waits until every batch the handler enqueued is committed.
//
// The media_cache writes are deliberately off the request's critical path (a
// synchronous write on that path is what produced SQLITE_BUSY and a silently
// empty cache), so a test that asserts the row exists has to state *when* it
// expects it: after the writer is closed, not after the handler returned. This
// helper is that statement, and it doubles as the no-leak proof: the worker is
// stopped, not merely waited for.
func drainCacheWrites(t *testing.T, h *Handler) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := h.Close(ctx); err != nil {
		t.Fatalf("drain the media_cache writer: %v", err)
	}
}

// newUser inserts a user and returns it.
func newUser(t *testing.T, db *sqlx.DB, username string, isAdmin bool) models.User {
	t.Helper()
	if _, err := db.Exec(
		"INSERT INTO users (username, password_hash, created_at) VALUES (?, '', CURRENT_TIMESTAMP)", username); err != nil {
		t.Fatalf("insert user: %v", err)
	}
	var u models.User
	if err := db.Get(&u, "SELECT * FROM users WHERE username = ?", username); err != nil {
		t.Fatalf("read user: %v", err)
	}
	u.IsAdmin = isAdmin
	db.MustExec("INSERT INTO kratos_identities (user_id, identity_id, email, approved, is_admin) VALUES (?, ?, ?, 1, ?)",
		u.ID, "identity-"+username, username+"@example.com", isAdmin)
	return u
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// request builds a GET request with optional path values and a user in context.
type reqOpt func(*http.Request)

func withUser(u *models.User) reqOpt {
	// *r = *… : http.Request.WithContext returns a copy, so the context has to be
	// copied back into the caller's request or it is silently discarded.
	return func(r *http.Request) { *r = *withContextUser(r, u) }
}

func withPathValue(name, value string) reqOpt {
	return func(r *http.Request) { r.SetPathValue(name, value) }
}

func withContextUser(r *http.Request, u *models.User) *http.Request {
	ctx := context.WithValue(r.Context(), middleware.UserContextKey, u)
	return r.WithContext(ctx)
}

func doGet(h http.HandlerFunc, target string, opts ...reqOpt) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, target, nil)
	for _, opt := range opts {
		opt(req)
	}
	rec := httptest.NewRecorder()
	h(rec, req)
	return rec
}

func doRequest(h http.HandlerFunc, method, target, body string, opts ...reqOpt) *httptest.ResponseRecorder {
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, target, reader)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for _, opt := range opts {
		opt(req)
	}
	rec := httptest.NewRecorder()
	h(rec, req)
	return rec
}

// decode unmarshals a JSON response body, failing the test with the raw body on
// error (which is almost always the interesting part).
func decode(t *testing.T, rec *httptest.ResponseRecorder, dst any) {
	t.Helper()
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("Content-Type = %q, want JSON (body: %s)", ct, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), dst); err != nil {
		t.Fatalf("decode %T: %v (body: %s)", dst, err, rec.Body.String())
	}
}

// decodeMap is the common case: a check on raw JSON keys/values.
func decodeMap(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var m map[string]any
	decode(t, rec, &m)
	return m
}

func statusIs(t *testing.T, rec *httptest.ResponseRecorder, want int) {
	t.Helper()
	if rec.Code != want {
		t.Fatalf("status = %d, want %d (body: %s)", rec.Code, want, rec.Body.String())
	}
}

func bodyContains(t *testing.T, rec *httptest.ResponseRecorder, substr string) {
	t.Helper()
	if !strings.Contains(rec.Body.String(), substr) {
		t.Fatalf("body does not contain %q: %s", substr, rec.Body.String())
	}
}

// mediaItemsOf extracts a []any of media items from a decoded payload.
func mediaItemsOf(t *testing.T, v any) []map[string]any {
	t.Helper()
	raw, ok := v.([]any)
	if !ok {
		t.Fatalf("value is %T, want a JSON array (a null here is the frontend TypeError we guard against)", v)
	}
	out := make([]map[string]any, 0, len(raw))
	for _, item := range raw {
		m, ok := item.(map[string]any)
		if !ok {
			t.Fatalf("item is %T, want an object", item)
		}
		out = append(out, m)
	}
	return out
}

func titlesOf(items []map[string]any) []string {
	out := make([]string, 0, len(items))
	for _, it := range items {
		if t, ok := it["title"].(string); ok {
			out = append(out, t)
		}
	}
	return out
}
