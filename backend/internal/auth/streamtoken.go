// Package auth signs what this server hands out itself: playback links, HLS
// segment URLs, subtitle URLs and add-on cards. Browser sessions are not among
// them; those belong to Ory Kratos (see internal/kratos).
package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// ErrInvalidToken covers every reason a stream token is refused.
var ErrInvalidToken = errors.New("invalid or expired stream token")

const (
	// streamTokenType marks the playback-only credential. Session JWTs of earlier
	// releases were signed with the same key and carry no type, so checking it is
	// what keeps those from working here.
	streamTokenType = "stream"
	// streamKeyPurpose separates this key from the other uses of JWT_SECRET. The
	// value is historical; changing it would break links already shared.
	streamKeyPurpose = "casdoor-session"
)

type streamClaims struct {
	jwt.RegisteredClaims
	Type string `json:"type,omitempty"`
}

func streamKey(secret string) []byte {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(streamKeyPurpose))
	return []byte(hex.EncodeToString(mac.Sum(nil)))
}

// CreateStreamToken generates a shareable, playback-only token.
//
// It ends up in a ?token= query parameter, i.e. in a link the user pastes into
// VLC or a chat app, and anything in a URL eventually leaks through history,
// proxy logs and Referer headers. It is therefore accepted by the streaming
// routes and nowhere else.
func CreateStreamToken(username, secret string, dur time.Duration) (string, error) {
	now := time.Now().UTC()
	return jwt.NewWithClaims(jwt.SigningMethodHS256, streamClaims{
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   username,
			ExpiresAt: jwt.NewNumericDate(now.Add(dur)),
			IssuedAt:  jwt.NewNumericDate(now),
		},
		Type: streamTokenType,
	}).SignedString(streamKey(secret))
}

// ParseStreamToken returns the username a valid stream token was issued to.
func ParseStreamToken(token, secret string) (string, error) {
	var claims streamClaims
	_, err := jwt.ParseWithClaims(token, &claims, func(*jwt.Token) (any, error) { return streamKey(secret), nil },
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}), jwt.WithExpirationRequired())
	if err != nil || claims.Type != streamTokenType || claims.Subject == "" {
		return "", ErrInvalidToken
	}
	return claims.Subject, nil
}
