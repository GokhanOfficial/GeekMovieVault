package auth

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

func TestOIDCCodeFlow(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var nonce, challenge string
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		issuer := "https://" + r.Host
		w.Header().Set("Content-Type", "application/json")
		var payload any
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			payload = map[string]any{
				"issuer": issuer, "authorization_endpoint": issuer + "/authorize",
				"token_endpoint": issuer + "/token", "jwks_uri": issuer + "/keys",
				"end_session_endpoint": issuer + "/logout",
			}
		case "/keys":
			payload = map[string]any{"keys": []map[string]string{{
				"kty": "RSA", "alg": "RS256", "use": "sig",
				"n": base64.RawURLEncoding.EncodeToString(key.N.Bytes()), "e": "AQAB",
			}}}
		case "/token":
			clientID, secret, ok := r.BasicAuth()
			if !ok || clientID != "geekmovie" || secret != "client-secret" || r.FormValue("redirect_uri") != "https://movie.example/api/auth/oidc/callback" {
				http.Error(w, "bad client", http.StatusUnauthorized)
				return
			}
			mu.Lock()
			defer mu.Unlock()
			sum := sha256.Sum256([]byte(r.FormValue("code_verifier")))
			if base64.RawURLEncoding.EncodeToString(sum[:]) != challenge {
				http.Error(w, "bad verifier", http.StatusBadRequest)
				return
			}
			tokenNonce := nonce
			if r.FormValue("code") == "wrong-nonce" {
				tokenNonce = "other-nonce"
			}
			id := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{
				"iss": issuer, "sub": "casdoor-id", "aud": clientID,
				"iat": time.Now().Unix(), "exp": time.Now().Add(time.Minute).Unix(),
				"nonce": tokenNonce, "email": "viewer@example.com", "email_verified": true,
			})
			signed, err := id.SignedString(key)
			if err != nil {
				t.Error(err)
				http.Error(w, "sign", http.StatusInternalServerError)
				return
			}
			payload = map[string]string{"access_token": "access", "token_type": "Bearer", "id_token": signed}
		default:
			http.NotFound(w, r)
			return
		}
		if err := json.NewEncoder(w).Encode(payload); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()

	ctx := context.Background()
	login := NewOIDCLogin(server.URL, "geekmovie", "client-secret", "https://movie.example/api/auth/oidc/callback")
	login.client = server.Client()
	binding, location, err := login.Start(ctx, "/library")
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(location)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	state := q.Get("state")
	mu.Lock()
	nonce, challenge = q.Get("nonce"), q.Get("code_challenge")
	mu.Unlock()
	if state == "" || nonce == "" || challenge == "" || q.Get("code_challenge_method") != "S256" || q.Get("response_type") != "code" {
		t.Fatalf("authorization parameters: %s", location)
	}
	if _, ok := login.Consume(binding, "invalid"); ok {
		t.Fatal("incorrect state accepted")
	}
	attempt, ok := login.Consume(binding, state)
	if !ok || attempt.ReturnTo != "/library" {
		t.Fatal("valid attempt rejected")
	}
	if _, ok := login.Consume(binding, state); ok {
		t.Fatal("replay accepted")
	}
	identity, err := login.Exchange(ctx, "valid", attempt)
	if err != nil || identity.Subject != "casdoor-id" || !identity.EmailVerified {
		t.Fatalf("identity = %+v, err = %v", identity, err)
	}
	if _, err := login.Exchange(ctx, "wrong-nonce", attempt); err == nil {
		t.Fatal("incorrect nonce accepted")
	}
	if logout, err := url.Parse(login.EndSessionURL(ctx)); err != nil || logout.Query().Get("post_logout_redirect_uri") != "https://movie.example/login" {
		t.Fatalf("invalid logout URL: %v, %v", logout, err)
	}
}
