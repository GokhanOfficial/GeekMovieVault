package router

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jmoiron/sqlx"
	_ "github.com/mattn/go-sqlite3"

	"geekmovievault/internal/auth"
	"geekmovievault/internal/catalog"
	"geekmovievault/internal/config"
	"geekmovievault/internal/database"
	"geekmovievault/internal/handler"
	"geekmovievault/internal/middleware"
	"geekmovievault/internal/provider"
)

// stubCatalog and stubSources are minimal implementations of the two
// dependencies the handlers code against. The router tests are about the route
// table and the middleware chain, not about payload normalisation, so these
// answer with one plausible row and nothing else.
type stubCatalog struct{}

func stubItem() catalog.MediaItem {
	return catalog.MediaItem{
		ID:    catalog.ID{Type: catalog.TypeMovie, TMDBID: 1}.String(),
		Title: "Yıldız",
		Type:  catalog.TypeMovie,
		Year:  "2020",
	}
}

func (stubCatalog) page(t catalog.MediaType) (catalog.Page, error) {
	item := stubItem()
	item.Type = t
	return catalog.Page{
		Items:      []catalog.MediaItem{item},
		Pagination: catalog.PaginationInfo{Total: 1, Page: 1, PerPage: 20, LastPage: 1, TotalPage: 1, Exact: true},
	}, nil
}

func (c stubCatalog) Latest(ctx context.Context, t catalog.MediaType, page int) (catalog.Page, error) {
	return c.page(t)
}

func (c stubCatalog) Search(ctx context.Context, q string, t catalog.MediaType, page int) (catalog.Page, error) {
	return c.page(t)
}

func (c stubCatalog) SearchMulti(ctx context.Context, q string, page int) (catalog.Page, error) {
	return c.page(catalog.TypeMovie)
}

func (c stubCatalog) Discover(ctx context.Context, q catalog.DiscoverQuery) (catalog.Page, error) {
	return c.page(q.MediaType)
}

func (c stubCatalog) Detail(ctx context.Context, id catalog.ID) (catalog.Detail, error) {
	d := catalog.Detail{MediaItem: stubItem()}
	d.ID = id.String()
	d.Type = id.Type
	return d, nil
}

func (c stubCatalog) Similar(ctx context.Context, id catalog.ID, page int) (catalog.Page, error) {
	return c.page(id.Type)
}

func (c stubCatalog) LatestEpisodes(ctx context.Context, limit int) ([]catalog.MediaItem, error) {
	item := stubItem()
	item.Type = catalog.TypeSerie
	item.EpisodeName = "Bölüm"
	return []catalog.MediaItem{item}, nil
}

func (c stubCatalog) Genres(ctx context.Context) ([]catalog.Genre, error) {
	return []catalog.Genre{{Key: "action", LabelTR: "Aksiyon", MovieID: 28, TVID: 10759}}, nil
}

type stubSources struct {
	mu       sync.Mutex
	lastReq  provider.StreamRequest
	reqCount int
}

func (s *stubSources) Sources(ctx context.Context, req provider.StreamRequest) (provider.SourcesResult, error) {
	s.mu.Lock()
	s.lastReq = req
	s.reqCount++
	s.mu.Unlock()
	return provider.SourcesResult{
		Sources: []provider.Source{{
			ID: "stub:1080p:0000000000000000", Provider: "stub",
			Quality: "1080p", Format: provider.FormatHLS, Lang: "tr",
		}},
		Missing: []string{},
	}, nil
}

func (s *stubSources) lastRequest() provider.StreamRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastReq
}

func (*stubSources) Resolve(ctx context.Context, req provider.StreamRequest, sourceID string) (provider.Candidate, error) {
	return provider.Candidate{
		Provider: "stub", URL: "https://cdn.example/play.m3u8",
		Quality: "1080p", Format: provider.FormatHLS, Lang: "tr",
	}, nil
}

// The streaming half of provider.Sources. A router test only needs the route to
// exist and to be reachable, so these three answer emptily rather than fan out —
// the relay's own behaviour is tested in internal/handler, against a fake that
// scripts the events.
func (s *stubSources) StreamsStream(ctx context.Context, req provider.StreamRequest, emit func(provider.StreamEvent) error) (provider.StreamsResult, error) {
	_ = emit(provider.StreamEvent{T: "ready"})
	_ = emit(provider.StreamEvent{T: "done"})
	return provider.StreamsResult{}, nil
}

func (s *stubSources) CacheKey(req provider.StreamRequest) string {
	return fmt.Sprintf("%d|%s|%d|%d", req.TMDBID, req.MediaType, req.Season, req.Episode)
}

func (s *stubSources) CachedSources(req provider.StreamRequest) (provider.SourcesResult, bool) {
	return provider.SourcesResult{}, false
}

// StoreStreamResult reports success: the router tests exercise routing, not the
// client's truncated rule.
func (s *stubSources) StoreStreamResult(req provider.StreamRequest, streams provider.StreamsResult) bool {
	return true
}

var (
	_ catalog.Catalog  = stubCatalog{}
	_ provider.Sources = (*stubSources)(nil)
)

const testSecret = "router-test-secret-value-long-enough-0123456789"

func testConfig() *config.Config {
	return &config.Config{
		OIDC: config.OIDCConfig{
			Issuer:       "https://auth.example.com",
			ClientID:     "test-client",
			ClientSecret: "test-secret",
			RedirectURI:  "https://vault.example.com/api/auth/oidc/callback",
			AdminEmails:  "root@example.com",
		},
		JWTSecret:                 testSecret,
		JWTExpiryDays:             14,
		CORSOrigins:               "https://vault.example.com",
		AuthUserCacheTTL:          0,
		RequestTimingLogThreshold: time.Hour,
		RateLimitLoginPerMinute:   1000,
		RateLimitSearchPerMinute:  1000,
		RateLimitStreamPerMinute:  1000,
		RateLimitBurst:            100,
		RateLimitBucketTTLMinutes: 10,
		TrustProxy:                false,
		ProxyMaxConcurrentStreams: 2,
		ProxyChunkSize:            1024,
	}
}

func newTestServer(t *testing.T, mutate func(*config.Config)) (http.Handler, *sqlx.DB, *config.Config) {
	srv, db, cfg, _ := newTestServerWithSources(t, mutate)
	return srv, db, cfg
}

func newTestServerWithSources(t *testing.T, mutate func(*config.Config)) (http.Handler, *sqlx.DB, *config.Config, *stubSources) {
	t.Helper()

	// The directory is removed with a retry loop: the page-visit insert and the
	// favourite cache warm-up run in background goroutines and can touch SQLite a
	// few milliseconds after the test body returns.
	dir, err := os.MkdirTemp("", "gmv-router-test-")
	if err != nil {
		t.Fatalf("temp dir: %v", err)
	}
	dsn := "file:" + filepath.Join(dir, "router.db") +
		"?_journal_mode=WAL&_busy_timeout=5000&_foreign_keys=ON"
	db, err := sqlx.Open("sqlite3", dsn)
	if err != nil {
		_ = os.RemoveAll(dir)
		t.Fatalf("open: %v", err)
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
	})

	cfg := testConfig()
	if mutate != nil {
		mutate(cfg)
	}
	sources := &stubSources{}
	h := &handler.Handler{
		DB:        db,
		Config:    cfg,
		Catalog:   stubCatalog{},
		Providers: sources,
		OIDC:      auth.NewOIDCLogin(cfg.OIDC.EffectiveIssuer(), cfg.OIDC.ClientID, cfg.OIDC.ClientSecret, cfg.OIDC.RedirectURI),
		Auth:      middleware.NewOIDCAuthMiddleware(db, cfg.JWTSecret),
	}
	return New(h, cfg), db, cfg, sources
}

func insertTestUser(t *testing.T, db *sqlx.DB, username string, isAdmin bool) string {
	t.Helper()
	res, err := db.Exec("INSERT INTO users (username, password_hash, is_admin, created_at) VALUES (?, ?, 0, CURRENT_TIMESTAMP)",
		username, "oidc")
	if err != nil {
		t.Fatalf("insert user: %v", err)
	}
	uid, err := res.LastInsertId()
	if err != nil {
		t.Fatalf("last insert id: %v", err)
	}
	email := username + "@example.com"
	if isAdmin {
		email = "root@example.com"
	}
	if _, err := db.Exec(
		"INSERT INTO oidc_accounts (user_id, issuer, subject, email, approved) VALUES (?, ?, ?, ?, 1)",
		uid, "https://auth.example.com", "sub-"+username, email); err != nil {
		t.Fatalf("insert oidc_account: %v", err)
	}
	sessionKey := auth.SessionKey(testSecret, "casdoor-session")
	token, err := auth.CreateToken(username, sessionKey, 1)
	if err != nil {
		t.Fatalf("token: %v", err)
	}
	return token
}

func get(t *testing.T, srv http.Handler, target, token string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, target, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	return rec
}

// TestCatalogueRoutesRequireAuthentication is the access-control check on the real
// route table. An endpoint that is accidentally mounted outside the auth group is
// invisible in a unit test and very visible in production.
func TestCatalogueRoutesRequireAuthentication(t *testing.T) {
	srv, db, _ := newTestServer(t, nil)
	token := insertTestUser(t, db, "alice", false)

	protected := []string{
		"/api/media/home",
		"/api/media/genres",
		"/api/media/genre/action",
		"/api/media/search?q=x",
		"/api/media/browse",
		"/api/media/media/1?type=movie",
		"/api/media/media/1/similar",
		"/api/media/tmdb:movie:1/sources?type=movie",
		"/api/media/media/tmdb:movie:1/sources?type=movie",
		"/api/addons/some-token",
		"/api/addons/some-token/sources",
		"/api/stream/live/some-token/play",
		"/api/favorites/",
		"/api/auth/me",
		"/api/auth/stream-token",
		"/api/admin/accounts",
		"/api/admin/overview",
	}
	for _, target := range protected {
		t.Run("anonymous "+target, func(t *testing.T) {
			if rec := get(t, srv, target, ""); rec.Code != http.StatusUnauthorized {
				t.Fatalf("status = %d, want 401", rec.Code)
			}
		})
	}

	// Authenticated: the routes must exist. A chi-level 404 means the route is not
	// registered at all, which is invisible in a handler unit test.
	for _, target := range []string{
		"/api/media/home",
		"/api/media/genres",
		"/api/media/genre/action",
		"/api/media/search?q=izmir",
		"/api/media/browse",
		"/api/media/media/1?type=movie",
		"/api/media/media/1/similar?type=movie",
		"/api/favorites/",
		"/api/auth/me",
	} {
		t.Run("authenticated "+target, func(t *testing.T) {
			rec := get(t, srv, target, token)
			if rec.Code == http.StatusNotFound && strings.Contains(rec.Body.String(), "404 page not found") {
				t.Fatalf("route %q is not registered", target)
			}
		})
	}
}

// TestMediaDetailRouteIsMountedAtTheDoubledPath is the regression guard for a
// naming trap: the detail and similar routes are registered *inside* the
// /media group, which already contributes the first "media" segment, so the live
// path is /api/media/media/{mediaID}.
//
// Regression guard: the route used to be documented as /api/media/{mediaID}
// (in router.go and on the handler), and the documentation was wrong. A reader
// who "fixed" the route to match it would have 404'd the detail page and the
// "more like this" shelf in every deployed frontend, because the frontend calls
// the doubled path (frontend/src/api/media.ts, `/media/media/${mediaId}`). This
// test fails if the route ever moves on its own.
func TestMediaDetailRouteIsMountedAtTheDoubledPath(t *testing.T) {
	srv, db, _ := newTestServer(t, nil)
	token := insertTestUser(t, db, "alice", false)

	doubled := get(t, srv, "/api/media/media/1?type=movie", token)
	if doubled.Code == http.StatusNotFound {
		t.Fatal("the doubled path is no longer registered; the frontend calls /media/media/{id} and the detail page is now broken")
	}

	similar := get(t, srv, "/api/media/media/1/similar?type=movie", token)
	if similar.Code == http.StatusNotFound {
		t.Error("the similar shelf is no longer registered under /api/media/media/{id}/similar")
	}

	// The single-segment path must stay unregistered: a silently added alias would
	// make the documented and the real paths both "work", and the next reader would
	// again have no way to tell which one the frontend uses.
	single := get(t, srv, "/api/media/1?type=movie", token)
	if single.Code != http.StatusNotFound {
		t.Fatalf("the single-segment path answers %d; it was never part of the API", single.Code)
	}
	if !strings.Contains(single.Body.String(), "404 page not found") {
		t.Errorf("body = %q, want chi's not-found for an unregistered path", single.Body.String())
	}
}

// TestAdminRoutesRequireTheAdminRole is the privilege-escalation check on the real
// middleware chain, not just on the handler.
func TestAdminRoutesRequireTheAdminRole(t *testing.T) {
	srv, db, _ := newTestServer(t, nil)
	userToken := insertTestUser(t, db, "alice", false)
	adminToken := insertTestUser(t, db, "root", true)

	if rec := get(t, srv, "/api/admin/accounts", userToken); rec.Code != http.StatusForbidden {
		t.Errorf("non-admin status = %d, want 403", rec.Code)
	}
	if rec := get(t, srv, "/api/admin/accounts", adminToken); rec.Code != http.StatusOK {
		t.Errorf("admin status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}
}

// TestStreamRouteIsOptionalAuthButStillRequiresAUserAtTheHandler is the two-layer
// auth design: the route is mounted with Optional so the handler can decide, and
// the handler must still reject an anonymous request (including a download).
func TestStreamRouteIsOptionalAuthButStillRequiresAUserAtTheHandler(t *testing.T) {
	srv, db, _ := newTestServer(t, nil)
	token := insertTestUser(t, db, "alice", false)

	anonymous := get(t, srv, "/api/stream/proxy?media_id=1&type=movie&download=1", "")
	if anonymous.Code != http.StatusUnauthorized {
		t.Errorf("anonymous download status = %d, want 401", anonymous.Code)
	}
	// Authenticated: the upstream has no video source in the stub, so a 404 is the
	// expected answer — the important part is that it is not a 401.
	authed := get(t, srv, "/api/stream/proxy?media_id=1&type=movie&download=1", token)
	if authed.Code == http.StatusUnauthorized {
		t.Error("an authenticated download was rejected; download must not be treated as anonymous")
	}
}

// TestTimingMiddlewareIsWiredIntoTheRouter is the regression for the header that
// never shipped: the middleware must be registered in the chain, and the header
// must reach a real response.
func TestTimingMiddlewareIsWiredIntoTheRouter(t *testing.T) {
	srv, db, _ := newTestServer(t, nil)
	token := insertTestUser(t, db, "alice", false)

	rec := get(t, srv, "/api/media/genres", token)
	if rec.Header().Get("X-Process-Time-Ms") == "" {
		t.Error("X-Process-Time-Ms is missing; the timing middleware is not in the chain")
	}

	stream := get(t, srv, "/api/stream/proxy?media_id=1&type=movie", token)
	if got := stream.Header().Get("X-Process-Time-Ms"); got != "" {
		t.Errorf("X-Process-Time-Ms = %q on a stream route", got)
	}
	if got := stream.Header().Get("Server-Timing"); !strings.HasPrefix(got, "ttfb;dur=") {
		t.Errorf("Server-Timing = %q on a stream route, want ttfb;dur=...", got)
	}
}

// TestCORSMiddleware exercises all three CORS modes in router.New:
// configured allow-list, wildcard "*" (must disable credentials), and default
// same-origin reflection (must accept matching host and reject cross-origin or malformed Origin).
func TestCORSMiddleware(t *testing.T) {
	cases := []struct {
		name            string
		corsOrigins     string
		host            string
		origin          string
		wantOrigin      string
		wantCredentials bool
	}{
		{
			name:            "configured origin allowed with credentials",
			corsOrigins:     "https://vault.example.com",
			host:            "vault.example.com",
			origin:          "https://vault.example.com",
			wantOrigin:      "https://vault.example.com",
			wantCredentials: true,
		},
		{
			name:            "unconfigured origin rejected",
			corsOrigins:     "https://vault.example.com",
			host:            "vault.example.com",
			origin:          "https://evil.example",
			wantOrigin:      "",
			wantCredentials: false,
		},
		{
			name:            "wildcard disables credentials",
			corsOrigins:     "*",
			host:            "vault.example.com",
			origin:          "https://evil.example",
			wantOrigin:      "*",
			wantCredentials: false,
		},
		{
			name:            "same-origin mode reflects matching host case-insensitively",
			corsOrigins:     "",
			host:            "vault.example.com",
			origin:          "https://VAULT.example.com",
			wantOrigin:      "https://VAULT.example.com",
			wantCredentials: true,
		},
		{
			name:            "same-origin mode rejects cross-origin",
			corsOrigins:     "",
			host:            "vault.example.com",
			origin:          "https://evil.example",
			wantOrigin:      "",
			wantCredentials: false,
		},
		{
			name:            "same-origin mode rejects malformed origin",
			corsOrigins:     "",
			host:            "vault.example.com",
			origin:          "://not-a-url",
			wantOrigin:      "",
			wantCredentials: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv, db, _ := newTestServer(t, func(c *config.Config) { c.CORSOrigins = tc.corsOrigins })
			token := insertTestUser(t, db, "alice", false)

			req := httptest.NewRequest(http.MethodGet, "/api/media/genres", nil)
			req.Host = tc.host
			req.Header.Set("Authorization", "Bearer "+token)
			req.Header.Set("Origin", tc.origin)
			rec := httptest.NewRecorder()
			srv.ServeHTTP(rec, req)

			if got := rec.Header().Get("Access-Control-Allow-Origin"); got != tc.wantOrigin {
				t.Errorf("Access-Control-Allow-Origin = %q, want %q", got, tc.wantOrigin)
			}
			gotCreds := rec.Header().Get("Access-Control-Allow-Credentials") == "true"
			if gotCreds != tc.wantCredentials {
				t.Errorf("Access-Control-Allow-Credentials = %q, want %v", rec.Header().Get("Access-Control-Allow-Credentials"), tc.wantCredentials)
			}
		})
	}
}

// TestSearchRouteIsRateLimited is the amplification guard end to end: search fans
// out to a third party's API, so an unbounded loop would spend someone else's
// quota.
func TestSearchRouteIsRateLimited(t *testing.T) {
	srv, db, _ := newTestServer(t, func(c *config.Config) {
		c.RateLimitSearchPerMinute = 2
		c.RateLimitBurst = 2
	})
	token := insertTestUser(t, db, "alice", false)

	var last *httptest.ResponseRecorder
	for i := 0; i < 5; i++ {
		req := httptest.NewRequest(http.MethodGet, "/api/media/search?q=x", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		req.RemoteAddr = "203.0.113.5:1234"
		last = httptest.NewRecorder()
		srv.ServeHTTP(last, req)
	}
	if last.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429 after exhausting the burst", last.Code)
	}
	if last.Header().Get("Retry-After") == "" {
		t.Error("no Retry-After header on the 429")
	}
	if !strings.Contains(last.Body.String(), "rate_limited") {
		t.Errorf("body = %q, want a machine readable code", last.Body.String())
	}
}

// TestLoginRoutesAreRateLimited covers the OIDC start IP rate-limit guard.
func TestLoginRoutesAreRateLimited(t *testing.T) {
	srv, _, _ := newTestServer(t, func(c *config.Config) {
		c.RateLimitLoginPerMinute = 2
		c.RateLimitBurst = 2
	})

	var last *httptest.ResponseRecorder
	for i := 0; i < 5; i++ {
		req := httptest.NewRequest(http.MethodGet, "/api/auth/oidc/start", nil)
		req.RemoteAddr = "198.51.100.3:1111"
		last = httptest.NewRecorder()
		srv.ServeHTTP(last, req)
	}
	if last.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429", last.Code)
	}
}

// TestFavouriteWritesAreRateLimited closes the ORTA-4 half in router.go.
//
// POST/PUT/DELETE on a favourite each resolve the item's metadata from the upstream
// provider, so an unbounded loop over them spends a third party's API quota from a
// single authenticated session — the same amplification shape as search, which is
// why it gets the same budget.
func TestFavouriteWritesAreRateLimited(t *testing.T) {
	srv, db, _ := newTestServer(t, func(c *config.Config) {
		c.RateLimitSearchPerMinute = 2
		c.RateLimitBurst = 2
	})
	token := insertTestUser(t, db, "alice", false)

	put := func(id int) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPut,
			"/api/favorites/"+catalog.ID{Type: catalog.TypeMovie, TMDBID: id}.String()+"/movie", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		req.RemoteAddr = "203.0.113.9:1234"
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		return rec
	}

	var last *httptest.ResponseRecorder
	for i := 1; i <= 5; i++ {
		last = put(i)
	}
	if last.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429 after exhausting the burst (body: %s)", last.Code, last.Body.String())
	}
	if last.Header().Get("Retry-After") == "" {
		t.Error("no Retry-After header on the 429")
	}
	if !strings.Contains(last.Body.String(), "rate_limited") {
		t.Errorf("body = %q, want a machine readable code", last.Body.String())
	}

	// And the rows really were written before the limit started answering, so the
	// limiter is not short-circuiting the endpoint itself.
	var favs int
	if err := db.Get(&favs, "SELECT COUNT(*) FROM favorites"); err != nil {
		t.Fatal(err)
	}
	if favs != 2 {
		t.Errorf("%d favourite rows written, want 2 (the burst)", favs)
	}
}

// TestFavouriteReadsAreNotRateLimited is the other half: the reads are served from
// the local media cache and SQLite, so throttling them would only stop a user
// scrolling their own list.
func TestFavouriteReadsAreNotRateLimited(t *testing.T) {
	srv, db, _ := newTestServer(t, func(c *config.Config) {
		c.RateLimitSearchPerMinute = 2
		c.RateLimitBurst = 2
	})
	token := insertTestUser(t, db, "alice", false)

	for i := 0; i < 5; i++ {
		if rec := get(t, srv, "/api/favorites/", token); rec.Code == http.StatusTooManyRequests {
			t.Fatalf("reading the favourites list was rate limited on iteration %d", i)
		}
		one := catalog.ID{Type: catalog.TypeMovie, TMDBID: 1}.String()
		if rec := get(t, srv, "/api/favorites/"+one+"/movie", token); rec.Code == http.StatusTooManyRequests {
			t.Fatalf("reading one favourite was rate limited on iteration %d", i)
		}
	}
}

// TestHealthzRouting verifies /healthz is reachable anonymously at the root,
// stays absent under /api, and bypasses every rate limiter even with burst=1.
func TestHealthzRouting(t *testing.T) {
	srv, _, _ := newTestServer(t, func(cfg *config.Config) {
		cfg.RateLimitLoginPerMinute = 1
		cfg.RateLimitSearchPerMinute = 1
		cfg.RateLimitStreamPerMinute = 1
		cfg.RateLimitBurst = 1
	})

	for i := 0; i < 10; i++ {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"status":"ok"`) {
			t.Fatalf("call %d: GET /healthz = %d (%q), want 200 ok", i, rec.Code, rec.Body.String())
		}
	}

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/healthz", nil))
	if rec.Code == http.StatusOK {
		t.Error("GET /api/healthz = 200; probe must stay outside /api")
	}
}

// TestSourcesMountedAtBothPathsAndCarriesProviderQuery verifies both the single
// and doubled /sources paths resolve and forward the `provider` filter query.
func TestSourcesMountedAtBothPathsAndCarriesProviderQuery(t *testing.T) {
	srv, db, _, sources := newTestServerWithSources(t, nil)
	token := insertTestUser(t, db, "alice", false)

	for name, target := range map[string]string{
		"single":  "/api/media/tmdb:movie:1/sources?type=movie&provider=stub",
		"doubled": "/api/media/media/tmdb:movie:1/sources?type=movie&provider=stub",
	} {
		t.Run(name, func(t *testing.T) {
			rec := get(t, srv, target, token)
			if rec.Code != http.StatusOK {
				t.Fatalf("GET %s = %d, want 200 (body: %s)", target, rec.Code, rec.Body.String())
			}
			if got := sources.lastRequest().Filter; !slices.Equal(got, []string{"stub"}) {
				t.Errorf("Filter = %v, want [stub]", got)
			}
		})
	}
}

// TestPercentEncodedMediaIDRoutes verifies chi route matching for both raw
// colons and %3A-encoded catalogue IDs across favorites and tracking routes.
func TestPercentEncodedMediaIDRoutes(t *testing.T) {
	for _, path := range []string{
		"/api/favorites/legacy:113/serie",
		"/api/favorites/legacy%3A113/serie",
	} {
		t.Run(path, func(t *testing.T) {
			srv, db, _ := newTestServer(t, nil)
			token := insertTestUser(t, db, "alice", false)
			insertTestUser(t, db, "bob", false)
			for _, row := range [][]any{{1, "legacy:113", "serie"}, {1, "legacy:113", "movie"}, {2, "legacy:113", "serie"}} {
				if _, err := db.Exec(`INSERT INTO favorites (user_id, media_id, media_type) VALUES (?, ?, ?)`, row...); err != nil {
					t.Fatal(err)
				}
			}

			del := func() int {
				req := httptest.NewRequest(http.MethodDelete, path, nil)
				req.Header.Set("Authorization", "Bearer "+token)
				rec := httptest.NewRecorder()
				srv.ServeHTTP(rec, req)
				return rec.Code
			}
			if code := del(); code != http.StatusOK {
				t.Fatalf("DELETE %s = %d, want 200", path, code)
			}
			var left []string
			if err := db.Select(&left, `SELECT user_id || '/' || media_type FROM favorites ORDER BY user_id`); err != nil {
				t.Fatal(err)
			}
			if len(left) != 2 || left[0] != "1/movie" || left[1] != "2/serie" {
				t.Errorf("rows left = %v, want [1/movie 2/serie]", left)
			}
			if code := del(); code != http.StatusNotFound {
				t.Errorf("second DELETE = %d, want 404", code)
			}
		})
	}

	t.Run("tracking encoded id", func(t *testing.T) {
		srv, db, _ := newTestServer(t, nil)
		token := insertTestUser(t, db, "alice", false)
		if _, err := db.Exec(`INSERT INTO watch_progress (user_id, media_id, media_type) VALUES (1, 'tmdb:movie:603', 'movie')`); err != nil {
			t.Fatal(err)
		}
		for _, path := range []string{
			"/api/user/progress/tmdb%3Amovie%3A603",
			"/api/user/media/tmdb%3Amovie%3A603/status",
		} {
			if rec := get(t, srv, path, token); rec.Code != http.StatusOK {
				t.Errorf("GET %s = %d, want 200 (%s)", path, rec.Code, rec.Body.String())
			}
		}
		req := httptest.NewRequest(http.MethodDelete, "/api/user/progress/tmdb%3Amovie%3A603", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		var left int
		if err := db.Get(&left, `SELECT COUNT(*) FROM watch_progress`); err != nil {
			t.Fatal(err)
		}
		if rec.Code != http.StatusOK || left != 0 {
			t.Errorf("DELETE = %d with %d rows left, want 200 and 0", rec.Code, left)
		}
	})
}

// TestSourcesStreamUsesStreamBucketIndependentlyOfSearch verifies exhausting
// the search rate-limit bucket does not block the NDJSON sources stream.
func TestSourcesStreamUsesStreamBucketIndependentlyOfSearch(t *testing.T) {
	srv, db, _ := newTestServer(t, func(c *config.Config) {
		c.RateLimitSearchPerMinute = 1
		c.RateLimitStreamPerMinute = 10
		c.RateLimitBurst = 1
	})
	token := insertTestUser(t, db, "alice", false)

	// Exhaust the search bucket.
	if rec := get(t, srv, "/api/media/search?q=x", token); rec.Code != http.StatusOK {
		t.Fatalf("first search = %d, want 200", rec.Code)
	}
	if rec := get(t, srv, "/api/media/search?q=x", token); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("second search = %d, want 429", rec.Code)
	}
	// Stream bucket must remain open.
	if rec := get(t, srv, "/api/media/media/tmdb:movie:1/sources/stream?type=movie", token); rec.Code != http.StatusOK {
		t.Fatalf("sources/stream after exhausted search bucket = %d, want 200 (%s)", rec.Code, rec.Body.String())
	}
}

// TestPlaybackRoutesAreMountedAndGated is the route-table guard for the two
// playback routes Task 6 added.
//
// Two properties matter and neither is visible from the handler unit tests:
//
//   - /api/stream/play must be under StreamOptional, so a shareable `?token=`
//     playback link works — that is the whole reason it is not under Required —
//     while an anonymous request still gets 401 from the handler.
//   - /api/stream/hls must be registered at all. Its authentication is the HMAC in
//     `k`, not the session, so a chi-level 404 here would surface to the user as
//     "the video fails after the first frame": the playlist loads, and every
//     variant and segment inside it 404s with no request reaching the handler.
func TestPlaybackRoutesAreMountedAndGated(t *testing.T) {
	srv, db, _ := newTestServer(t, nil)
	token := insertTestUser(t, db, "alice", false)

	t.Run("play is not anonymous", func(t *testing.T) {
		rec := get(t, srv, "/api/stream/play?src=a:b:c&media=tmdb:movie:603&type=movie", "")
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("anonymous /api/stream/play answered %d, want 401", rec.Code)
		}
	})

	t.Run("play accepts a session", func(t *testing.T) {
		rec := get(t, srv, "/api/stream/play?src=a:b:c&media=tmdb:movie:603&type=movie", token)
		if rec.Code == http.StatusNotFound && strings.Contains(rec.Body.String(), "404 page not found") {
			t.Fatal("/api/stream/play is not registered")
		}
		// The id "a:b:c" is well-formed for the validator but names nothing the stub
		// sidecar returns, so this should be a provider-level answer, not a route miss.
		if rec.Code == http.StatusOK {
			t.Errorf("/api/stream/play answered 200 for an id that resolves to nothing")
		}
	})

	t.Run("hls is registered and refuses an unsigned request", func(t *testing.T) {
		rec := get(t, srv, "/api/stream/hls?u=aHR0cHM6Ly9jZG4uZXhhbXBsZS9zLmh0bWw&e=1&p=stub&k=short", "")
		if rec.Code == http.StatusNotFound && strings.Contains(rec.Body.String(), "404 page not found") {
			t.Fatal("/api/stream/hls is not registered; every rewritten playlist URL would 404")
		}
		if rec.Code != http.StatusForbidden {
			t.Errorf("unsigned /api/stream/hls answered %d, want 403", rec.Code)
		}
	})
}

func TestSegmentsRouteSharesSubtitleAuthAndRateLimit(t *testing.T) {
	srv, db, _ := newTestServer(t, func(c *config.Config) {
		c.RateLimitSearchPerMinute = 2
		c.RateLimitBurst = 2
	})
	token := insertTestUser(t, db, "alice", false)
	const segmentsPath = "/api/media/media/tmdb:serie:603/segments"

	if got := get(t, srv, segmentsPath, "").Code; got != http.StatusUnauthorized {
		t.Fatalf("anonymous segments status = %d, want 401", got)
	}
	for i := 0; i < 2; i++ {
		// Incomplete coordinates exercise the routes without contacting providers.
		target := "/api/media/media/tmdb:serie:603/subtitles?season=1"
		if got := get(t, srv, target, token).Code; got != http.StatusBadRequest {
			t.Fatalf("subtitle request %d status = %d, want 400", i+1, got)
		}
	}
	if got := get(t, srv, segmentsPath, token).Code; got != http.StatusTooManyRequests {
		t.Fatalf("segments after exhausting subtitle burst status = %d, want 429", got)
	}
}

func TestIntegrationTriggerLimits(t *testing.T) {
	srv, db, _ := newTestServer(t, func(c *config.Config) { c.RateLimitSearchPerMinute = 1; c.RateLimitBurst = 1 })
	a, b := insertTestUser(t, db, "alice", false), insertTestUser(t, db, "bob", false)
	post := func(token, path string) int {
		req := httptest.NewRequest(http.MethodPost, "/api/user/integrations/"+path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		return rec.Code
	}
	if code := post(a, "touch"); code != 204 {
		t.Fatal(code)
	}
	if code := post(a, "trakt/sync"); code != 429 {
		t.Fatal(code)
	}
	if code := post(a, "touch"); code != 429 {
		t.Fatal(code)
	}
	if code := post(b, "touch"); code != 204 {
		t.Fatal(code)
	}
}

func TestCatalogueLanguageHeader(t *testing.T) {
	_, db, cfg := newTestServer(t, nil)
	token := insertTestUser(t, db, "viewer", false)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"results":[{"id":7,"title":%q}]}`, r.URL.Query().Get("language"))
	}))
	defer upstream.Close()
	client, err := catalog.NewClient(&config.Config{TMDBAPIKey: "fixture"}, catalog.WithBaseURL(upstream.URL))
	if err != nil {
		t.Fatal(err)
	}
	h := &handler.Handler{DB: db, Config: cfg, Auth: middleware.NewOIDCAuthMiddleware(db, cfg.JWTSecret), Catalog: client}
	defer h.Close(context.Background())
	srv := New(h, cfg)
	for lang, tag := range map[string]string{"": "tr-TR", "unknown": "tr-TR", "tr": "tr-TR", "de": "de-DE", "fr": "fr-FR", "pt-BR": "pt-BR", "en": "en-US", "es": "es-ES", "it": "it-IT", "ru": "ru-RU"} {
		req := httptest.NewRequest("GET", "/api/media/search?q=film&type=movie", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		if lang != "" {
			req.Header.Set("X-UI-Language", lang)
		}
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != 200 || !strings.Contains(rec.Body.String(), tag) || !slices.Contains(rec.Header().Values("Vary"), "X-UI-Language") {
			t.Errorf("language %q: status=%d vary=%v body=%s", lang, rec.Code, rec.Header().Values("Vary"), rec.Body.String())
		}
	}
}
