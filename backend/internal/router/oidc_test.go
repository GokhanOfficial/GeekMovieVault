package router

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"geekmovievault/internal/auth"
	"geekmovievault/internal/config"
	"geekmovievault/internal/handler"
	"geekmovievault/internal/middleware"
)

func TestCasdoorRoutesRequireApprovalAndAllowlistedOIDCAdmin(t *testing.T) {
	_, db, cfg := newTestServer(t, nil)
	// Viewer has users.is_admin = 1 in SQLite to prove DB column is ignored in OIDC mode.
	for _, u := range []struct {
		name  string
		admin int
	}{{"viewer", 1}, {"boss", 0}, {"subadmin", 0}} {
		if _, err := db.Exec("INSERT INTO users (username, password_hash, is_admin, created_at) VALUES (?, 'oidc', ?, CURRENT_TIMESTAMP)", u.name, u.admin); err != nil {
			t.Fatal(err)
		}
	}
	oldToken, err := auth.CreateToken("viewer", testSecret, 1)
	if err != nil {
		t.Fatal(err)
	}

	const testIssuer = "https://auth.example.com"
	if _, err := db.Exec(`INSERT INTO oidc_accounts (user_id, issuer, subject, email, approved)
		SELECT id, ?, 'viewer-sub', 'viewer@example.com', 0 FROM users WHERE username = 'viewer'`, testIssuer); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO oidc_accounts (user_id, issuer, subject, email, approved)
		SELECT id, ?, 'boss-sub', 'admin@example.com', 1 FROM users WHERE username = 'boss'`, testIssuer); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO oidc_accounts (user_id, issuer, subject, email, approved)
		SELECT id, ?, 'Casdoor-Sub-99', 'subadmin@example.com', 1 FROM users WHERE username = 'subadmin'`, testIssuer); err != nil {
		t.Fatal(err)
	}

	var viewerID, bossID int
	if err := db.Get(&viewerID, "SELECT id FROM users WHERE username = 'viewer'"); err != nil {
		t.Fatal(err)
	}
	if err := db.Get(&bossID, "SELECT id FROM users WHERE username = 'boss'"); err != nil {
		t.Fatal(err)
	}

	cfg.OIDC.Issuer = testIssuer
	cfg.OIDC.RedirectURI = "https://app.example.com" + config.OIDCCallbackPath
	// Start fail-closed: both ADMIN_EMAILS and ADMIN_SUBS empty.
	cfg.OIDC.AdminEmails = ""
	cfg.OIDC.AdminSubs = ""
	h := &handler.Handler{
		DB: db, Config: cfg, Catalog: stubCatalog{},
		OIDC: auth.NewOIDCLogin(testIssuer, "client", "secret", cfg.OIDC.RedirectURI),
		Auth: middleware.NewOIDCAuthMiddleware(db, cfg.JWTSecret),
	}
	srv := New(h, cfg)

	casdoorKey := auth.SessionKey(cfg.JWTSecret, "casdoor-session")
	viewerToken, err := auth.CreateTimedSession("viewer", casdoorKey, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	bossToken, err := auth.CreateTimedSession("boss", casdoorKey, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	subAdminToken, err := auth.CreateTimedSession("subadmin", casdoorKey, time.Hour)
	if err != nil {
		t.Fatal(err)
	}

	// Unauthenticated admin access -> 401 Unauthorized.
	for _, path := range []string{"/api/admin/accounts", "/api/admin/overview"} {
		if rec := get(t, srv, path, ""); rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s without session: %d, want 401", path, rec.Code)
		}
	}

	// Retired token-based admin endpoints must return 404.
	post := func(path, body, token string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		return rec
	}
	if rec := post("/api/admin/login", `{"token":"any"}`, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("retired /api/admin/login status = %d, want 404", rec.Code)
	}
	if rec := get(t, srv, "/api/admin/session", bossToken); rec.Code != http.StatusNotFound {
		t.Fatalf("retired /api/admin/session status = %d, want 404", rec.Code)
	}
	if rec := post("/api/admin/logout", "{}", bossToken); rec.Code != http.StatusNotFound {
		t.Fatalf("retired /api/admin/logout status = %d, want 404", rec.Code)
	}

	// Fail-closed when both ADMIN_EMAILS and ADMIN_SUBS are empty.
	if rec := get(t, srv, "/api/admin/accounts", bossToken); rec.Code != http.StatusForbidden {
		t.Fatalf("empty allowlist must fail closed with 403, got %d", rec.Code)
	}
	{
		rec := get(t, srv, "/api/auth/me", bossToken)
		var me struct {
			IsAdmin bool `json:"is_admin"`
		}
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &me) != nil || me.IsAdmin {
			t.Fatalf("fail-closed /api/auth/me: %d %s", rec.Code, rec.Body.String())
		}
	}

	// Configure allowlist (case-insensitive email + exact sub).
	cfg.OIDC.AdminEmails = "  Admin@Example.COM "
	cfg.OIDC.AdminSubs = "Casdoor-Sub-99"

	// Pending viewer session reports pending_approval=true, is_admin=false, and gets 403 everywhere.
	session := get(t, srv, "/api/auth/session", viewerToken)
	var sessionBody struct {
		User struct {
			IsAdmin bool `json:"is_admin"`
		} `json:"user"`
		PendingApproval bool `json:"pending_approval"`
	}
	if err := json.Unmarshal(session.Body.Bytes(), &sessionBody); session.Code != 200 || err != nil || !sessionBody.PendingApproval || sessionBody.User.IsAdmin {
		t.Fatalf("pending session: %d %s", session.Code, session.Body.String())
	}
	for _, path := range []string{"/api/media/home", "/api/addons/token", "/api/auth/stream-token", "/api/stream/direct", "/api/admin/accounts"} {
		if rec := get(t, srv, path, viewerToken); rec.Code != http.StatusForbidden {
			t.Errorf("%s: %d, expected 403 for pending viewer", path, rec.Code)
		}
	}

	// Retired local session token is rejected.
	if rec := get(t, srv, "/api/auth/me", oldToken); rec.Code != http.StatusUnauthorized {
		t.Fatal("retired local session still works")
	}
	if rec := get(t, srv, "/api/admin/accounts", oldToken); rec.Code != http.StatusUnauthorized {
		t.Fatal("retired local session accessed /api/admin/accounts")
	}

	// Playback-only stream token for an admin must never work on /api/admin/*.
	streamTok, err := auth.CreateStreamToken("boss", casdoorKey, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if rec := get(t, srv, "/api/admin/accounts", streamTok); rec.Code != http.StatusUnauthorized {
		t.Fatalf("stream token on /api/admin/accounts = %d, want 401", rec.Code)
	}

	if rec := post("/api/auth/login/step1", "{}", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("local login route status = %d", rec.Code)
	}
	callback := get(t, srv, "/api/auth/oidc/callback?code=unexpected", "")
	if callback.Code != http.StatusSeeOther || callback.Header().Get("Location") != "/login?oidc=expired" {
		t.Fatalf("callback without browser binding: %d %s", callback.Code, callback.Header().Get("Location"))
	}

	// Admin by ADMIN_EMAILS gets is_admin=true in /api/auth/session and /api/auth/me.
	{
		rec := get(t, srv, "/api/auth/session", bossToken)
		var body struct {
			User struct {
				IsAdmin bool `json:"is_admin"`
			} `json:"user"`
			PendingApproval bool `json:"pending_approval"`
		}
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &body) != nil || !body.User.IsAdmin || body.PendingApproval {
			t.Fatalf("admin /api/auth/session: %d %s", rec.Code, rec.Body.String())
		}
	}
	{
		rec := get(t, srv, "/api/auth/me", bossToken)
		var me struct {
			IsAdmin bool `json:"is_admin"`
		}
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &me) != nil || !me.IsAdmin {
			t.Fatalf("admin /api/auth/me: %d %s", rec.Code, rec.Body.String())
		}
	}

	// Admin by ADMIN_SUBS also gets is_admin=true and can reach /api/admin/accounts.
	if rec := get(t, srv, "/api/admin/accounts", subAdminToken); rec.Code != http.StatusOK {
		t.Fatalf("ADMIN_SUBS user denied on /api/admin/accounts: %d %s", rec.Code, rec.Body.String())
	}
	// Wrong-case ADMIN_SUBS must fail.
	cfg.OIDC.AdminSubs = "casdoor-sub-99"
	if rec := get(t, srv, "/api/admin/accounts", subAdminToken); rec.Code != http.StatusForbidden {
		t.Fatalf("case-mismatched ADMIN_SUBS allowed: %d", rec.Code)
	}
	cfg.OIDC.AdminSubs = "Casdoor-Sub-99"

	// /api/admin/overview dynamically counts allowlisted admins.
	{
		rec := get(t, srv, "/api/admin/overview", bossToken)
		var ov struct {
			AdminCount int `json:"admin_count"`
		}
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &ov) != nil || ov.AdminCount != 2 {
			t.Fatalf("admin overview: %d %s", rec.Code, rec.Body.String())
		}
	}

	putApproval := func(targetID int, value, token, origin string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodPut, "/api/admin/accounts/"+strconv.Itoa(targetID)+"/approval", strings.NewReader(`{"approved":`+value+`}`))
		req.Header.Set("Content-Type", "application/json")
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		return rec
	}

	// Cross-origin mutation with untrusted Origin is rejected with 403.
	if rec := putApproval(viewerID, "true", bossToken, "https://evil.example"); rec.Code != http.StatusForbidden {
		t.Fatalf("untrusted Origin status = %d, want 403", rec.Code)
	}

	// Self-guard: admin cannot revoke their own approval.
	if rec := putApproval(bossID, "false", bossToken, "https://app.example.com"); rec.Code != http.StatusBadRequest {
		t.Fatalf("self-unapproval status = %d, want 400: %s", rec.Code, rec.Body.String())
	}
	if rec := get(t, srv, "/api/auth/me", bossToken); rec.Code != http.StatusOK {
		t.Fatalf("admin session broken after refused self-unapproval: %d", rec.Code)
	}

	// Admin approves viewer -> viewer gets /api/auth/me (is_admin=false) and still 403 on /api/admin/*.
	if rec := putApproval(viewerID, "true", bossToken, "https://app.example.com"); rec.Code != http.StatusNoContent {
		t.Fatalf("approve viewer: %d %s", rec.Code, rec.Body.String())
	}
	{
		rec := get(t, srv, "/api/auth/me", viewerToken)
		var me struct {
			IsAdmin bool `json:"is_admin"`
		}
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &me) != nil || me.IsAdmin {
			t.Fatalf("approved non-admin /api/auth/me: %d %s", rec.Code, rec.Body.String())
		}
	}
	if rec := get(t, srv, "/api/admin/accounts", viewerToken); rec.Code != http.StatusForbidden {
		t.Fatalf("approved non-admin on /api/admin/accounts = %d, want 403", rec.Code)
	}

	// Admin revokes viewer -> viewer loses access immediately.
	if rec := putApproval(viewerID, "false", bossToken, "https://app.example.com"); rec.Code != http.StatusNoContent {
		t.Fatalf("revoke viewer: %d %s", rec.Code, rec.Body.String())
	}
	if rec := get(t, srv, "/api/auth/me", viewerToken); rec.Code != http.StatusForbidden {
		t.Fatalf("revocation did not apply to existing session: %d", rec.Code)
	}
}
