package handler

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"geekmovievault/internal/auth"
	"geekmovievault/internal/config"
	"geekmovievault/internal/database"
	"geekmovievault/internal/middleware"
)

const testOIDCIssuer = "https://auth.example.com"

func TestOIDCMapsVerifiedEmailOnceAndCreatesPendingAccounts(t *testing.T) {
	h, _ := newTestHandler(t)
	h.Config.OIDC.Issuer = testOIDCIssuer
	original := newUser(t, h.DB, "owner", true)
	member := newUser(t, h.DB, "member", false)
	if _, err := h.DB.Exec("INSERT INTO favorites (user_id, media_id, media_type) VALUES (?, 'tmdb:movie:1', 'movie')", original.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := h.DB.Exec("DROP TABLE oidc_accounts; DELETE FROM _migrations WHERE name = '016_casdoor_accounts.sql'"); err != nil {
		t.Fatal(err)
	}
	if err := database.Migrate(h.DB); err != nil {
		t.Fatal(err)
	}
	// Pre-seed unclaimed approved rows to verify first-login email claiming.
	if _, err := h.DB.Exec(`INSERT INTO oidc_accounts (user_id, issuer, email, approved) VALUES
		(?, ?, 'owner@example.com', 1),
		(?, ?, 'member@example.com', 1)`,
		original.ID, testOIDCIssuer, member.ID, testOIDCIssuer); err != nil {
		t.Fatal(err)
	}

	r := httptest.NewRequest(http.MethodGet, config.OIDCCallbackPath, nil)
	identity := auth.OIDCIdentity{Issuer: testOIDCIssuer, Subject: "owner-subject", Email: "Owner@example.com"}
	if _, err := h.resolveOIDCUser(r, identity); err != errVerifiedEmail {
		t.Fatalf("unverified email error = %v", err)
	}
	identity.EmailVerified = true
	bound, err := h.resolveOIDCUser(r, identity)
	if err != nil || bound.ID != original.ID || bound.IsAdmin {
		t.Fatalf("existing account was not preserved and demoted: %+v, %v", bound, err)
	}

	var favoriteCount int
	if err := h.DB.Get(&favoriteCount, "SELECT count(*) FROM favorites WHERE user_id = ?", bound.ID); err != nil || favoriteCount != 1 {
		t.Fatalf("favorite was not preserved: %d, %v", favoriteCount, err)
	}
	other, err := h.resolveOIDCUser(r, auth.OIDCIdentity{
		Issuer: testOIDCIssuer, Subject: "member-subject", Email: "member@example.com", EmailVerified: true,
	})
	if err != nil || other.ID != member.ID {
		t.Fatalf("member account was not preserved: %+v, %v", other, err)
	}

	identity.Subject = "another-subject"
	created, err := h.resolveOIDCUser(r, identity)
	if err != nil || created.ID == original.ID || created.IsAdmin {
		t.Fatalf("replacement identity should get a separate pending account: %+v, %v", created, err)
	}
	var approved bool
	if err := h.DB.Get(&approved, "SELECT approved FROM oidc_accounts WHERE user_id = ?", created.ID); err != nil || approved {
		t.Fatalf("new account approved = %v, err = %v", approved, err)
	}
	identity.Email, identity.EmailVerified = "", false
	again, err := h.resolveOIDCUser(r, identity)
	if err != nil || again.ID != created.ID {
		t.Fatalf("repeated login did not match immutable subject: %+v, %v", again, err)
	}
}

func TestOIDCAutoApprovesAllowlistedAdminOnFirstLogin(t *testing.T) {
	h, _ := newTestHandler(t)
	h.Config.OIDC.Issuer = testOIDCIssuer
	h.Config.OIDC.AdminEmails = "admin@example.com"
	h.Config.OIDC.AdminSubs = "sub-admin-2"

	r := httptest.NewRequest(http.MethodGet, config.OIDCCallbackPath, nil)

	adminByEmail, err := h.resolveOIDCUser(r, auth.OIDCIdentity{
		Issuer: testOIDCIssuer, Subject: "sub-admin-1", Email: "Admin@example.com", EmailVerified: true,
	})
	if err != nil {
		t.Fatalf("resolve admin by email: %v", err)
	}
	var approved bool
	if err := h.DB.Get(&approved, "SELECT approved FROM oidc_accounts WHERE user_id = ?", adminByEmail.ID); err != nil || !approved {
		t.Fatalf("allowlisted email admin should be auto-approved: approved=%v err=%v", approved, err)
	}

	adminBySub, err := h.resolveOIDCUser(r, auth.OIDCIdentity{
		Issuer: testOIDCIssuer, Subject: "sub-admin-2", Email: "other@example.com", EmailVerified: true,
	})
	if err != nil {
		t.Fatalf("resolve admin by sub: %v", err)
	}
	if err := h.DB.Get(&approved, "SELECT approved FROM oidc_accounts WHERE user_id = ?", adminBySub.ID); err != nil || !approved {
		t.Fatalf("allowlisted sub admin should be auto-approved: approved=%v err=%v", approved, err)
	}

	viewer, err := h.resolveOIDCUser(r, auth.OIDCIdentity{
		Issuer: testOIDCIssuer, Subject: "sub-viewer", Email: "viewer@example.com", EmailVerified: true,
	})
	if err != nil {
		t.Fatalf("resolve viewer: %v", err)
	}
	if err := h.DB.Get(&approved, "SELECT approved FROM oidc_accounts WHERE user_id = ?", viewer.ID); err != nil || approved {
		t.Fatalf("non-admin viewer should remain pending: approved=%v err=%v", approved, err)
	}
}

func TestSafeOIDCReturn(t *testing.T) {
	for _, value := range []string{
		"https://elsewhere.test",
		"//elsewhere.test",
		"/%2Felsewhere.test",
		"/\\elsewhere.test",
		"/admin/../api/auth/logout",
		"/api/auth/logout",
	} {
		if got := safeOIDCReturn(value); got != "/home" {
			t.Errorf("safeOIDCReturn(%q) = %q, want /home", value, got)
		}
	}
	for _, valid := range []string{"/library?tab=favorites", "/admin", "/admin/users", "/admin/manifests?tab=1"} {
		if got := safeOIDCReturn(valid); got != valid {
			t.Errorf("safeOIDCReturn(%q) = %q, want %q", valid, got, valid)
		}
	}
}

// TestOIDCStartAndCallbackFlow exercises the HTTP OIDC handlers end-to-end
// against a local OIDC IdP (discovery, JWKS, PKCE S256 token exchange):
// start redirect/cookie/headers, callback rejection modes, and full sign-in.
func TestOIDCStartAndCallbackFlow(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	var (
		mu              sync.Mutex
		lastNonce       string
		lastChallenge   string
		tokenStatus     = http.StatusOK
		emailVerified   = true
		tokenEmail      = "viewer@example.com"
		tokenSubject    = "casdoor-sub-1"
		discoveryStatus = http.StatusOK
	)

	idp := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		issuer := "https://" + r.Host
		w.Header().Set("Content-Type", "application/json")
		mu.Lock()
		defer mu.Unlock()
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			if discoveryStatus != http.StatusOK {
				http.Error(w, "down", discoveryStatus)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"issuer":                 issuer,
				"authorization_endpoint": issuer + "/authorize",
				"token_endpoint":         issuer + "/token",
				"jwks_uri":               issuer + "/keys",
			})
		case "/keys":
			_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{
				"kty": "RSA", "alg": "RS256", "use": "sig",
				"n": base64.RawURLEncoding.EncodeToString(key.N.Bytes()), "e": "AQAB",
			}}})
		case "/token":
			if tokenStatus != http.StatusOK {
				http.Error(w, "exchange failed", tokenStatus)
				return
			}
			sum := sha256.Sum256([]byte(r.FormValue("code_verifier")))
			if base64.RawURLEncoding.EncodeToString(sum[:]) != lastChallenge {
				http.Error(w, "bad pkce verifier", http.StatusBadRequest)
				return
			}
			tok := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{
				"iss": issuer, "sub": tokenSubject, "aud": "client-id",
				"iat": time.Now().Unix(), "exp": time.Now().Add(time.Minute).Unix(),
				"nonce": lastNonce, "email": tokenEmail, "email_verified": emailVerified,
			})
			signed, err := tok.SignedString(key)
			if err != nil {
				http.Error(w, "sign", http.StatusInternalServerError)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]string{
				"access_token": "acc", "token_type": "Bearer", "id_token": signed,
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer idp.Close()

	// OIDCLogin's internal http.Client has a nil Transport (uses http.DefaultTransport);
	// trust the local TLS test server for the duration of this non-parallel test.
	origTransport := http.DefaultTransport
	http.DefaultTransport = idp.Client().Transport
	t.Cleanup(func() { http.DefaultTransport = origTransport })

	h, _ := newTestHandler(t)
	h.OIDC = auth.NewOIDCLogin(idp.URL, "client-id", "client-secret", "https://movie.example/api/auth/oidc/callback")

	startAttempt := func(t *testing.T, returnTo string) (*http.Cookie, string) {
		t.Helper()
		rec := doGet(h.OIDCStart, "/api/auth/oidc/start?return_to="+url.QueryEscape(returnTo))
		statusIs(t, rec, http.StatusSeeOther)
		if rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("Referrer-Policy") != "no-referrer" {
			t.Errorf("missing security headers on OIDCStart: %v", rec.Header())
		}
		var binding *http.Cookie
		for _, c := range rec.Result().Cookies() {
			if c.Name == oidcCookie && c.MaxAge > 0 {
				binding = c
			}
		}
		if binding == nil || !binding.HttpOnly || !binding.Secure {
			t.Fatalf("missing secure HttpOnly OIDC binding cookie (Location=%q): %+v", rec.Header().Get("Location"), rec.Result().Cookies())
		}
		loc, err := url.Parse(rec.Header().Get("Location"))
		if err != nil {
			t.Fatalf("bad redirect location: %v", err)
		}
		q := loc.Query()
		mu.Lock()
		lastNonce = q.Get("nonce")
		lastChallenge = q.Get("code_challenge")
		mu.Unlock()
		return binding, q.Get("state")
	}

	callback := func(rawQuery string, cookie *http.Cookie) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, config.OIDCCallbackPath+"?"+rawQuery, nil)
		if cookie != nil {
			req.AddCookie(cookie)
		}
		rec := httptest.NewRecorder()
		h.OIDCCallback(rec, req)
		return rec
	}

	t.Run("rejects missing cookie and duplicate state", func(t *testing.T) {
		rec := callback("state=abc&code=123", nil)
		statusIs(t, rec, http.StatusSeeOther)
		if got := rec.Header().Get("Location"); got != "/login?oidc=expired" {
			t.Errorf("missing cookie Location = %q, want /login?oidc=expired", got)
		}
		cookie, state := startAttempt(t, "/library")
		rec = callback("state="+state+"&state="+state+"&code=123", cookie)
		if got := rec.Header().Get("Location"); got != "/login?oidc=expired" {
			t.Errorf("duplicate state Location = %q, want /login?oidc=expired", got)
		}
	})

	t.Run("rejects mismatched iss, access_denied, missing code, and exchange error", func(t *testing.T) {
		cases := []struct {
			name        string
			querySuffix string
			tokenCode   int
			wantLoc     string
		}{
			{"wrong issuer", "&iss=https://evil.example&code=ok", http.StatusOK, "/login?oidc=failed"},
			{"access denied", "&error=access_denied", http.StatusOK, "/login?oidc=cancelled"},
			{"duplicate code", "&code=a&code=b", http.StatusOK, "/login?oidc=failed"},
			{"empty code", "&code=", http.StatusOK, "/login?oidc=failed"},
			{"token exchange failure", "&code=ok", http.StatusBadGateway, "/login?oidc=failed"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				mu.Lock()
				tokenStatus = tc.tokenCode
				mu.Unlock()
				cookie, state := startAttempt(t, "/home")
				rec := callback("state="+state+tc.querySuffix, cookie)
				statusIs(t, rec, http.StatusSeeOther)
				if got := rec.Header().Get("Location"); got != tc.wantLoc {
					t.Errorf("Location = %q, want %q", got, tc.wantLoc)
				}
			})
		}
		mu.Lock()
		tokenStatus = http.StatusOK
		mu.Unlock()
	})

	t.Run("rejects unverified email with oidc=email", func(t *testing.T) {
		mu.Lock()
		emailVerified = false
		mu.Unlock()
		cookie, state := startAttempt(t, "/home")
		rec := callback("state="+state+"&code=ok", cookie)
		if got := rec.Header().Get("Location"); got != "/login?oidc=email" {
			t.Errorf("Location = %q, want /login?oidc=email", got)
		}
		mu.Lock()
		emailVerified = true
		mu.Unlock()
	})

	t.Run("issues session cookie, expires binding cookie, and redirects to sanitized return_to", func(t *testing.T) {
		cookie, state := startAttempt(t, "/library?tab=favorites")
		rec := callback("state="+state+"&code=ok", cookie)
		statusIs(t, rec, http.StatusSeeOther)
		if got := rec.Header().Get("Location"); got != "/library?tab=favorites" {
			t.Fatalf("Location = %q, want /library?tab=favorites", got)
		}
		var clearedOIDC, hasSession bool
		for _, c := range rec.Result().Cookies() {
			if c.Name == oidcCookie && c.MaxAge < 0 {
				clearedOIDC = true
			}
			if (c.Name == middleware.SessionCookieName || c.Name == middleware.PrefixedSessionCookieName) && c.Value != "" {
				hasSession = true
			}
		}
		if !clearedOIDC || !hasSession {
			t.Errorf("cookies after login: clearedOIDC=%v hasSession=%v (%+v)", clearedOIDC, hasSession, rec.Result().Cookies())
		}

		// Unsafe return_to on OIDCStart falls back to /home on callback.
		cookie2, state2 := startAttempt(t, "https://evil.example/steal")
		rec2 := callback("state="+state2+"&code=ok", cookie2)
		if got := rec2.Header().Get("Location"); got != "/home" {
			t.Errorf("unsafe return_to Location = %q, want /home", got)
		}
	})

	t.Run("OIDCStart redirects to unavailable when IdP discovery fails", func(t *testing.T) {
		broken := auth.NewOIDCLogin("http://127.0.0.1:1", "client-id", "client-secret", "https://movie.example/api/auth/oidc/callback")
		hBroken, _ := newTestHandler(t)
		hBroken.OIDC = broken
		rec := doGet(hBroken.OIDCStart, "/api/auth/oidc/start")
		statusIs(t, rec, http.StatusSeeOther)
		if got := rec.Header().Get("Location"); !strings.HasPrefix(got, "/login?oidc=unavailable") {
			t.Errorf("Location = %q, want /login?oidc=unavailable", got)
		}
	})
}
