package middleware

import (
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// buildNoneToken crafts an unsigned {"alg":"none"} token. It is the classic JWT
// forgery payload: if the verifier honours it, anybody can become any user,
// including an admin, without ever knowing the signing secret.
func buildNoneToken(t *testing.T, subject string) string {
	t.Helper()
	tok, err := jwt.NewWithClaims(jwt.SigningMethodNone, jwt.RegisteredClaims{
		Subject:   subject,
		ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
	}).SignedString(jwt.UnsafeAllowNoneSignatureType)
	if err != nil {
		t.Fatalf("build alg=none token: %v", err)
	}
	return tok
}
