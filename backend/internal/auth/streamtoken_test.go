package auth

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const jwtSecret = "a-sufficiently-long-test-secret-value-0123456789"

func TestStreamTokenRoundTrip(t *testing.T) {
	for _, scope := range []StreamScope{
		{MediaID: "tmdb:movie:603"},
		{MediaID: "tmdb:serie:1399", Season: 2, Episode: 9},
	} {
		token, err := CreateStreamToken("alice", scope, jwtSecret, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		if user, got, err := ParseStreamToken(token, jwtSecret); err != nil || user != "alice" || got != scope {
			t.Fatalf("ParseStreamToken = %q, %+v, %v, want alice and %+v", user, got, err, scope)
		}
	}
}

// The key is derived from a fixed string: changing it breaks every link in circulation.
func TestStreamKeyIsStable(t *testing.T) {
	const want = "09efa64efb17ed4d1436f4fe4bf2b4a47676641516c0c5c7918a7c7c7bb68a10"
	if got := string(streamKey(jwtSecret)); got != want {
		t.Fatalf("stream key changed: %s", got)
	}
}

func TestStreamTokenRefusals(t *testing.T) {
	claims := func(subject, kind string, expires time.Duration) streamClaims {
		c := streamClaims{
			RegisteredClaims: jwt.RegisteredClaims{Subject: subject},
			StreamScope:      StreamScope{MediaID: "tmdb:movie:603"},
			Type:             kind,
		}
		if expires != 0 {
			c.ExpiresAt = jwt.NewNumericDate(time.Now().Add(expires))
		}
		return c
	}
	sign := func(method jwt.SigningMethod, key any, c streamClaims) string {
		t.Helper()
		token, err := jwt.NewWithClaims(method, c).SignedString(key)
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
	ec, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	good := claims("alice", streamTokenType, time.Hour)
	valid := sign(jwt.SigningMethodHS256, streamKey(jwtSecret), good)
	unscoped := good
	unscoped.StreamScope = StreamScope{}

	for name, token := range map[string]string{
		"empty":                    "",
		"garbage":                  "a.b.c",
		"long garbage":             strings.Repeat("x", 500),
		"tampered":                 valid[:len(valid)-4] + "AAAA",
		"expired":                  sign(jwt.SigningMethodHS256, streamKey(jwtSecret), claims("alice", streamTokenType, -time.Hour)),
		"no expiry":                sign(jwt.SigningMethodHS256, streamKey(jwtSecret), claims("alice", streamTokenType, 0)),
		"no title, older release":  sign(jwt.SigningMethodHS256, streamKey(jwtSecret), unscoped),
		"no subject":               sign(jwt.SigningMethodHS256, streamKey(jwtSecret), claims("", streamTokenType, time.Hour)),
		"session of an old build":  sign(jwt.SigningMethodHS256, streamKey(jwtSecret), claims("alice", "", time.Hour)),
		"signed with the raw key":  sign(jwt.SigningMethodHS256, []byte(jwtSecret), good),
		"signed with another key":  sign(jwt.SigningMethodHS256, streamKey("another-"+jwtSecret), good),
		"another HMAC algorithm":   sign(jwt.SigningMethodHS512, streamKey(jwtSecret), good),
		"alg none":                 sign(jwt.SigningMethodNone, jwt.UnsafeAllowNoneSignatureType, good),
		"asymmetric key confusion": sign(jwt.SigningMethodES256, ec, good),
	} {
		if user, _, err := ParseStreamToken(token, jwtSecret); err == nil {
			t.Errorf("%s: accepted as %q", name, user)
		}
	}
}
