package auth

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const jwtSecret = "a-sufficiently-long-test-secret-value-0123456789"

// TestExpiredTokenIsRejected is the session-lifetime guard. A JWT is a bearer
// credential: if an expired one still works, "log out everywhere / rotate the
// secret" means nothing and a stolen token is valid forever.
func TestExpiredTokenIsRejected(t *testing.T) {
	token, err := CreateStreamToken("alice", jwtSecret, -1*time.Hour)
	if err != nil {
		t.Fatalf("CreateTokenWithDuration: %v", err)
	}
	if _, err := ParseToken(token, jwtSecret); err == nil {
		t.Fatal("an expired token was accepted")
	}
	if _, err := ExtractUsername(token, jwtSecret); err == nil {
		t.Fatal("ExtractUsername accepted an expired token")
	}
}

// ecdsaTestKey builds a throwaway P-256 key for the algorithm-confusion case.
func ecdsaTestKey(t *testing.T) *ecdsa.PrivateKey {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate ECDSA key: %v", err)
	}
	return key
}

// TestValidTokenRoundTrips keeps the happy path honest.
func TestValidTokenRoundTrips(t *testing.T) {
	token, err := CreateToken("alice", jwtSecret, 7)
	if err != nil {
		t.Fatalf("CreateToken: %v", err)
	}
	claims, err := ParseToken(token, jwtSecret)
	if err != nil {
		t.Fatalf("ParseToken: %v", err)
	}
	sub, err := claims.GetSubject()
	if err != nil || sub != "alice" {
		t.Fatalf("subject = %q, err = %v, want alice", sub, err)
	}
	if claims.Type != "" {
		t.Errorf("session token carries type %q; only pre_auth tokens may have one", claims.Type)
	}
	if user, err := ExtractUsername(token, jwtSecret); err != nil || user != "alice" {
		t.Fatalf("ExtractUsername = %q, %v", user, err)
	}
}

// TestAlgNoneIsRejected is the classic JWT vulnerability: a token with
// {"alg":"none"} and no signature must never be trusted, otherwise anyone can
// mint an admin session. The parser also pins the *family* of algorithm
// (HMAC) rather than a single method, so an RSA-signed token cannot be forced
// through either.
func TestAlgNoneIsRejected(t *testing.T) {
	claims := Claims{RegisteredClaims: jwt.RegisteredClaims{
		Subject:   "admin",
		ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
	}}
	unsigned, err := jwt.NewWithClaims(jwt.SigningMethodNone, claims).
		SignedString(jwt.UnsafeAllowNoneSignatureType)
	if err != nil {
		t.Fatalf("build unsigned token: %v", err)
	}
	if _, err := ParseToken(unsigned, jwtSecret); err == nil {
		t.Fatal(`a token signed with alg=none was accepted — anyone could forge an admin session`)
	}
	if _, err := ExtractUsername(unsigned, jwtSecret); err == nil {
		t.Fatal("ExtractUsername accepted an alg=none token")
	}
}

// TestAlgorithmConfusionIsRejected covers the other half of the same attack: a
// token whose alg header claims something our verifier does not implement must
// fail closed, and a token signed with a *different* secret must fail too.
func TestAlgorithmConfusionIsRejected(t *testing.T) {
	// Signed with the right key but the wrong algorithm family.
	other, err := CreateStreamToken("admin", jwtSecret, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ParseToken(other, "a-completely-different-secret-value-9876543210"); err == nil {
		t.Fatal("a token signed with another secret was accepted")
	}

	// Same key, ES256 instead of HS256: the keyfunc must refuse it.
	ecdsaKey := ecdsaTestKey(t)
	esToken, err := jwt.NewWithClaims(jwt.SigningMethodES256, Claims{
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   "admin",
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
		},
	}).SignedString(ecdsaKey)
	if err != nil {
		t.Fatalf("build ES256 token: %v", err)
	}
	if _, err := ParseToken(esToken, jwtSecret); err == nil {
		t.Fatal("an ES256 token was accepted by the HS256 verifier (algorithm confusion)")
	}
}

// TestMissingSubjectIsRejected protects ExtractUsername: a token with no `sub`
// resolves to an empty username, and an empty username must never be treated as
// a valid identity (it would collide with a lookup that returns nothing).
func TestMissingSubjectIsRejected(t *testing.T) {
	noSub, err := jwt.NewWithClaims(jwt.SigningMethodHS256, Claims{
		RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
		},
	}).SignedString([]byte(jwtSecret))
	if err != nil {
		t.Fatal(err)
	}
	// ParseToken succeeds (the signature is valid) but there is no identity.
	if _, err := ExtractUsername(noSub, jwtSecret); err == nil {
		t.Fatal("ExtractUsername accepted a token with no sub claim")
	}

	emptySub, err := jwt.NewWithClaims(jwt.SigningMethodHS256, Claims{
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   "",
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
		},
	}).SignedString([]byte(jwtSecret))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ExtractUsername(emptySub, jwtSecret); err == nil {
		t.Fatal("ExtractUsername accepted a token with an empty sub claim")
	}
}

// TestMalformedTokensAreRejected sweeps the garbage a client can send.
func TestMalformedTokensAreRejected(t *testing.T) {
	for _, token := range []string{
		"",
		"not-a-jwt",
		"a.b.c",
		"eyJhbGciOiJIUzI1NiJ9",
		strings.Repeat("x", 500),
	} {
		if _, err := ParseToken(token, jwtSecret); err == nil {
			t.Errorf("ParseToken(%q) = nil error", token)
		}
		if _, err := ExtractUsername(token, jwtSecret); err == nil {
			t.Errorf("ExtractUsername(%q) = nil error", token)
		}
	}
}

// TestStreamTokenDoesNotVerifyAsASession is the regression test for the finding
// that a "player link" was indistinguishable from a login.
//
// StreamToken used to call CreateTokenWithDuration, which left Claims.Type
// empty — and empty means session. The token handed out by
// /api/auth/stream-token was therefore accepted by Required and everything else,
// so a link copied out of the UI and pasted into a chat app granted 24 hours of
// full access including /api/admin.
func TestStreamTokenDoesNotVerifyAsASession(t *testing.T) {
	stream, err := CreateStreamToken("admin", jwtSecret, time.Hour)
	if err != nil {
		t.Fatalf("CreateStreamToken: %v", err)
	}

	if _, err := ParseSessionToken(stream, jwtSecret); err == nil {
		t.Error("a stream token verified as a session token")
	} else if !errors.Is(err, ErrStreamToken) {
		t.Errorf("error = %v, want ErrStreamToken", err)
	}

	if _, err := ExtractSessionUsername(stream, jwtSecret); err == nil {
		t.Error("ExtractSessionUsername accepted a stream token")
	}

	// It must still be a valid, parseable token: the stream route relies on it.
	claims, err := ParseToken(stream, jwtSecret)
	if err != nil {
		t.Fatalf("ParseToken rejected a stream token: %v", err)
	}
	if !claims.IsStream() {
		t.Error("IsStream() = false for a stream token")
	}
	if claims.IsSession() {
		t.Error("IsSession() = true for a stream token")
	}
	if claims.Subject != "admin" {
		t.Errorf("Subject = %q, want it preserved so playback can be attributed", claims.Subject)
	}
}

// TestTokenTypesAreMutuallyExclusive keeps session and stream tokens apart.
func TestTokenTypesAreMutuallyExclusive(t *testing.T) {
	session, err := CreateToken("alice", jwtSecret, 1)
	if err != nil {
		t.Fatal(err)
	}
	stream, err := CreateStreamToken("alice", jwtSecret, time.Hour)
	if err != nil {
		t.Fatal(err)
	}

	for name, tok := range map[string]string{"session": session, "stream": stream} {
		claims, err := ParseToken(tok, jwtSecret)
		if err != nil {
			t.Fatalf("%s: ParseToken: %v", name, err)
		}
		if claims.IsSession() == claims.IsStream() {
			t.Errorf("%s: session=%v stream=%v, want mutually exclusive", name, claims.IsSession(), claims.IsStream())
		}
	}

	if _, err := ParseSessionToken(stream, jwtSecret); !errors.Is(err, ErrStreamToken) {
		t.Errorf("stream: error = %v, want ErrStreamToken", err)
	}
	if _, err := ParseSessionToken(session, jwtSecret); err != nil {
		t.Errorf("session: error = %v, want it accepted", err)
	}
}
