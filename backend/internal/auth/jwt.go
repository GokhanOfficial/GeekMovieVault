// Package auth provides JWT token creation and validation.
//
// The signing algorithm is fixed here, on purpose, and is not configurable.
//
// Config used to carry a JWTAlgorithm field that nothing read while every one of
// the Create* functions below hardcoded jwt.SigningMethodHS256. That combination
// is worse than having no knob at all: an operator who set JWT_ALGORITHM=HS512 got
// no error, no HS512, and a config file that claimed the deployment was stronger
// than it is. One constant, used by every signer, is the version that cannot lie.
package auth

import (
	"errors"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// signingMethod is a var, not a const: jwt.SigningMethodHS256 is a pointer, and a
// const of pointer type is not valid Go. It is unexported and never reassigned, so
// the "one algorithm, not configuration" property still holds.
var signingMethod = jwt.SigningMethodHS256

var (
	ErrInvalidToken = errors.New("invalid or expired token")
	ErrNoClaims     = errors.New("no claims in token")
)

// Claims represents the JWT payload.
type Claims struct {
	jwt.RegisteredClaims
	// Type is TokenTypeSession for a login token and TokenTypePreAuth for the
	// 2FA step-1 ticket. Empty is a session, so tokens minted before this field
	// existed keep working.
	Type string `json:"type,omitempty"`
}

// CreateToken generates a signed JWT for the given username.
func CreateToken(username, secret string, expiryDays int) (string, error) {
	return CreateTimedSession(username, secret, time.Duration(expiryDays)*24*time.Hour)
}

func CreateTimedSession(username, secret string, duration time.Duration) (string, error) {
	claims := Claims{
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   username,
			ExpiresAt: jwt.NewNumericDate(time.Now().UTC().Add(duration)),
			IssuedAt:  jwt.NewNumericDate(time.Now().UTC()),
		},
	}
	token := jwt.NewWithClaims(signingMethod, claims)
	return token.SignedString([]byte(secret))
}

// CreateStreamToken generates a shareable, playback-only JWT.
//
// It is deliberately not a session token: the result is meant to end up in a
// ?token= query parameter, i.e. in a link the user pastes into a chat app, and
// anything copied into a URL eventually leaks through browser history, proxy
// access logs and Referer headers. Marking it keeps the blast radius to
// "someone can play this one title until it expires" instead of "someone is an
// administrator for 24 hours".
func CreateStreamToken(username, secret string, dur time.Duration) (string, error) {
	claims := Claims{
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   username,
			ExpiresAt: jwt.NewNumericDate(time.Now().UTC().Add(dur)),
			IssuedAt:  jwt.NewNumericDate(time.Now().UTC()),
		},
		Type: TokenTypeStream,
	}
	token := jwt.NewWithClaims(signingMethod, claims)
	return token.SignedString([]byte(secret))
}

// Token types. A blank Type is a full session token; stream is the shareable
// playback token.
const (
	// TokenTypeSession marks a token that grants full authenticated access.
	TokenTypeSession = ""
	// TokenTypeStream marks a token that may only be presented to the streaming
	// proxy.
	//
	// This exists because the stream token has to travel in a URL (?token=) so
	// that VLC and friends can play a link. It is signed with the same secret as
	// a session token and carries the same username, so without a distinct type
	// it *is* a session token: anyone the URL is forwarded to gets full access
	// for its whole lifetime, including /api/admin. Marking it lets the
	// middleware refuse it everywhere else.
	TokenTypeStream = "stream"
)

// ErrStreamToken is returned when a stream-scoped token is presented anywhere
// other than the streaming proxy.
var ErrStreamToken = errors.New("stream token is only valid for playback")

// ParseToken validates a JWT and returns the claims.
//
// It accepts tokens of any Type. Callers that require a full session must use
// ParseSessionToken, which rejects pre_auth tickets: a pre_auth token is signed
// with the same secret as a session token and carries a valid username, so
// without an explicit type check it is indistinguishable from a login and the
// second factor can be skipped entirely.
func ParseToken(tokenString, secret string) (*Claims, error) {
	token, err := jwt.ParseWithClaims(tokenString, &Claims{}, func(t *jwt.Token) (any, error) {
		if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, ErrInvalidToken
		}
		return []byte(secret), nil
	})
	if err != nil {
		return nil, ErrInvalidToken
	}

	claims, ok := token.Claims.(*Claims)
	if !ok || !token.Valid {
		return nil, ErrNoClaims
	}
	return claims, nil
}

// IsSession reports whether the claims represent a full session token, as
// opposed to a pre-authentication ticket or a playback-only stream token.
func (c *Claims) IsSession() bool {
	return c.Type == TokenTypeSession
}

// IsStream reports whether the claims are a playback-only token.
func (c *Claims) IsStream() bool {
	return c.Type == TokenTypeStream
}

// ParseSessionToken validates a JWT and rejects anything that is not a full
// session: pre_auth tickets (which would skip the second factor) and stream
// tokens (which are meant to travel in shareable URLs). This is what
// authenticating middleware must use.
func ParseSessionToken(tokenString, secret string) (*Claims, error) {
	claims, err := ParseToken(tokenString, secret)
	if err != nil {
		return nil, err
	}
	switch {
	case claims.IsStream():
		return nil, ErrStreamToken
	case !claims.IsSession():
		return nil, ErrInvalidToken
	}
	return claims, nil
}

// ExtractUsername is a convenience function that parses and returns just the username.
//
// It accepts pre_auth tokens; use ExtractSessionUsername whenever the result
// grants access.
func ExtractUsername(tokenString, secret string) (string, error) {
	claims, err := ParseToken(tokenString, secret)
	if err != nil {
		return "", err
	}
	sub, err := claims.GetSubject()
	if err != nil || sub == "" {
		return "", ErrNoClaims
	}
	return sub, nil
}

// ExtractSessionUsername is ExtractUsername restricted to session tokens. Use it
// for anything that authenticates a bearer token.
func ExtractSessionUsername(tokenString, secret string) (string, error) {
	claims, err := ParseSessionToken(tokenString, secret)
	if err != nil {
		return "", err
	}
	sub, err := claims.GetSubject()
	if err != nil || sub == "" {
		return "", ErrNoClaims
	}
	return sub, nil
}
