package integrations

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	oauthStateTTL               = 10 * time.Minute
	oauthStateMaxEntries        = 2048
	oauthRandomBytes            = 32
	tokenProactiveRefreshWindow = 15 * time.Minute

	simklDefaultTokenTTL = 7 * 24 * time.Hour // 604800s per SIMKL Auth V2 spec
	traktDefaultTokenTTL = 24 * time.Hour     // 86400s per Trakt API v2 spec
)

// OAuthPendingState binds a single-use OAuth2 state token to the initiating
// user, provider, callback redirect_uri, and optional PKCE code_verifier.
type OAuthPendingState struct {
	clientID     string
	UserID       int
	Provider     string
	RedirectURI  string
	CodeVerifier string
	ExpiresAt    time.Time
}

// OAuthStateStore stores pending OAuth2 state tokens in memory with a bounded
// capacity, TTL expiration, and strict single-use consumption.
type OAuthStateStore struct {
	mu         sync.Mutex
	entries    map[string]OAuthPendingState
	ttl        time.Duration
	maxEntries int
	nowFn      func() time.Time
}

// NewOAuthStateStore creates a thread-safe OAuthStateStore.
func NewOAuthStateStore(ttl time.Duration, maxEntries int) *OAuthStateStore {
	if ttl <= 0 {
		ttl = oauthStateTTL
	}
	if maxEntries <= 0 {
		maxEntries = oauthStateMaxEntries
	}
	return &OAuthStateStore{
		entries:    make(map[string]OAuthPendingState),
		ttl:        ttl,
		maxEntries: maxEntries,
		nowFn:      func() time.Time { return time.Now().UTC() },
	}
}

func (s *OAuthStateStore) now() time.Time {
	if s != nil && s.nowFn != nil {
		return s.nowFn()
	}
	return time.Now().UTC()
}

// Create generates a cryptographically random state token (and optional PKCE
// S256 verifier/challenge), binds it to (userID, provider, redirectURI), and
// returns (state, codeChallenge, nil).
func (s *OAuthStateStore) Create(userID int, provider, redirectURI string, withPKCE bool) (state string, codeChallenge string, err error) {
	return s.create(userID, provider, redirectURI, withPKCE, "")
}
func (s *OAuthStateStore) create(userID int, provider, redirectURI string, withPKCE bool, clientID string) (state, codeChallenge string, err error) {
	state, err = randomBase64URL(oauthRandomBytes)
	if err != nil {
		return "", "", fmt.Errorf("generate oauth state: %w", err)
	}

	var codeVerifier string
	if withPKCE {
		codeVerifier, err = randomBase64URL(oauthRandomBytes)
		if err != nil {
			return "", "", fmt.Errorf("generate pkce verifier: %w", err)
		}
		codeChallenge = pkceCodeChallengeS256(codeVerifier)
	}

	now := s.now()
	entry := OAuthPendingState{clientID: clientID,
		UserID:       userID,
		Provider:     provider,
		RedirectURI:  redirectURI,
		CodeVerifier: codeVerifier,
		ExpiresAt:    now.Add(s.ttl),
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.entries == nil {
		s.entries = make(map[string]OAuthPendingState)
	}

	// Sweep expired entries before checking capacity.
	for k, v := range s.entries {
		if !now.Before(v.ExpiresAt) {
			delete(s.entries, k)
		}
	}

	// Evict oldest entries if still at or over capacity.
	for len(s.entries) >= s.maxEntries {
		var oldestKey string
		var oldestExp time.Time
		first := true
		for k, v := range s.entries {
			if first || v.ExpiresAt.Before(oldestExp) {
				oldestKey = k
				oldestExp = v.ExpiresAt
				first = false
			}
		}
		if oldestKey == "" {
			break
		}
		delete(s.entries, oldestKey)
	}

	s.entries[state] = entry
	return state, codeChallenge, nil
}

// Consume atomically removes and validates state. Any replay of a consumed,
// expired, or provider-mismatched state returns ErrInvalidOAuthState.
func (s *OAuthStateStore) Consume(state, expectedProvider string) (OAuthPendingState, error) {
	if state == "" {
		return OAuthPendingState{}, ErrInvalidOAuthState
	}

	now := s.now()

	s.mu.Lock()
	entry, ok := s.entries[state]
	if ok {
		// Delete immediately for strict single-use semantics even if expired or mismatched.
		delete(s.entries, state)
	}
	s.mu.Unlock()

	if !ok {
		return OAuthPendingState{}, ErrInvalidOAuthState
	}
	if now.After(entry.ExpiresAt) {
		return OAuthPendingState{}, ErrInvalidOAuthState
	}
	if expectedProvider != "" && entry.Provider != expectedProvider {
		return OAuthPendingState{}, ErrInvalidOAuthState
	}
	return entry, nil
}

func randomBase64URL(numBytes int) (string, error) {
	buf := make([]byte, numBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func pkceCodeChallengeS256(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// tokenRefreshLocker serializes token refreshes per (userID, provider) so
// concurrent requests never race and double-spend Trakt's rotating refresh tokens.
type tokenLockKey struct {
	userID   int
	provider string
}

type tokenRefreshLocker struct {
	mu    sync.Mutex
	locks map[tokenLockKey]*sync.Mutex
}

func newTokenRefreshLocker() *tokenRefreshLocker {
	return &tokenRefreshLocker{
		locks: make(map[tokenLockKey]*sync.Mutex),
	}
}

func (l *tokenRefreshLocker) Lock(userID int, provider string) func() {
	key := tokenLockKey{userID: userID, provider: provider}

	l.mu.Lock()
	if l.locks == nil {
		l.locks = make(map[tokenLockKey]*sync.Mutex)
	}
	m, ok := l.locks[key]
	if !ok {
		m = &sync.Mutex{}
		l.locks[key] = m
	}
	l.mu.Unlock()

	m.Lock()
	return m.Unlock
}

// Package-level defaults shared across Service instances built per HTTP request.
var (
	defaultOAuthStateStore    = NewOAuthStateStore(oauthStateTTL, oauthStateMaxEntries)
	defaultTokenRefreshLocker = newTokenRefreshLocker()
)

type rawOAuthTokenResponse struct {
	AccessToken      string `json:"access_token"`
	RefreshToken     string `json:"refresh_token"`
	TokenType        string `json:"token_type"`
	ExpiresIn        int    `json:"expires_in"`
	CreatedAt        int64  `json:"created_at"`
	Error            string `json:"error"`
	ErrorDescription string `json:"error_description"`
}

// parseOAuthTokenResponse normalizes OAuth2 token endpoint responses and error
// envelopes shared by Trakt and SIMKL.
func parseOAuthTokenResponse(label string, status int, body []byte, resp rawOAuthTokenResponse, defaultTTL time.Duration, secrets ...string) (OAuthTokenResponse, error) {
	if status < 200 || status >= 300 {
		_ = json.Unmarshal(body, &resp)
		detail := strings.TrimSpace(resp.ErrorDescription)
		if detail == "" {
			detail = strings.TrimSpace(resp.Error)
		}
		if detail != "" {
			safe := SanitizeError(errors.New(detail), secrets...)
			if status == http.StatusUnauthorized {
				return OAuthTokenResponse{}, fmt.Errorf("%w: %s HTTP 401: %s", ErrUnauthorized, label, safe)
			}
			return OAuthTokenResponse{}, fmt.Errorf("%s HTTP %d: %s", label, status, safe)
		}
		if status == http.StatusUnauthorized {
			return OAuthTokenResponse{}, fmt.Errorf("%w: %s HTTP 401", ErrUnauthorized, label)
		}
		return OAuthTokenResponse{}, fmt.Errorf("%s HTTP %d", label, status)
	}
	if strings.TrimSpace(resp.AccessToken) == "" {
		return OAuthTokenResponse{}, fmt.Errorf("%s boş access_token döndürdü", label)
	}

	expiresIn := resp.ExpiresIn
	if expiresIn <= 0 {
		expiresIn = int(defaultTTL.Seconds())
	}
	base := time.Now().UTC()
	if resp.CreatedAt > 0 {
		base = time.Unix(resp.CreatedAt, 0).UTC()
	}
	exp := base.Add(time.Duration(expiresIn) * time.Second)
	return OAuthTokenResponse{
		AccessToken:  strings.TrimSpace(resp.AccessToken),
		RefreshToken: strings.TrimSpace(resp.RefreshToken),
		TokenType:    strings.TrimSpace(resp.TokenType),
		ExpiresIn:    expiresIn,
		ExpiresAt:    &exp,
	}, nil
}
