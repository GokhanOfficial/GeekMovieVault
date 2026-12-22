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
	token, err := CreateStreamToken("alice", jwtSecret, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if user, err := ParseStreamToken(token, jwtSecret); err != nil || user != "alice" {
		t.Fatalf("ParseStreamToken = %q, %v", user, err)
	}
}

// Links shared before the move to Kratos were signed with this exact key and
// must keep playing until they expire.
func TestStreamKeyIsStable(t *testing.T) {
	const want = "09efa64efb17ed4d1436f4fe4bf2b4a47676641516c0c5c7918a7c7c7bb68a10"
	if got := string(streamKey(jwtSecret)); got != want {
		t.Fatalf("stream key changed: %s", got)
	}
}

func TestStreamTokenRefusals(t *testing.T) {
	claims := func(subject, kind string, expires time.Duration) streamClaims {
		c := streamClaims{RegisteredClaims: jwt.RegisteredClaims{Subject: subject}, Type: kind}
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

	for name, token := range map[string]string{
		"empty":                    "",
		"garbage":                  "a.b.c",
		"long garbage":             strings.Repeat("x", 500),
		"tampered":                 valid[:len(valid)-4] + "AAAA",
		"expired":                  sign(jwt.SigningMethodHS256, streamKey(jwtSecret), claims("alice", streamTokenType, -time.Hour)),
		"no expiry":                sign(jwt.SigningMethodHS256, streamKey(jwtSecret), claims("alice", streamTokenType, 0)),
		"no subject":               sign(jwt.SigningMethodHS256, streamKey(jwtSecret), claims("", streamTokenType, time.Hour)),
		"session of an old build":  sign(jwt.SigningMethodHS256, streamKey(jwtSecret), claims("alice", "", time.Hour)),
		"signed with the raw key":  sign(jwt.SigningMethodHS256, []byte(jwtSecret), good),
		"signed with another key":  sign(jwt.SigningMethodHS256, streamKey("another-"+jwtSecret), good),
		"another HMAC algorithm":   sign(jwt.SigningMethodHS512, streamKey(jwtSecret), good),
		"alg none":                 sign(jwt.SigningMethodNone, jwt.UnsafeAllowNoneSignatureType, good),
		"asymmetric key confusion": sign(jwt.SigningMethodES256, ec, good),
	} {
		if user, err := ParseStreamToken(token, jwtSecret); err == nil {
			t.Errorf("%s: accepted as %q", name, user)
		}
	}
}
