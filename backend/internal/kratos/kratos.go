// Package kratos resolves browser sessions through Ory Kratos.
//
// Kratos is the only identity and session system for browser requests. This
// server never sees a password: it forwards the browser's Cookie header to
// /sessions/whoami and trusts nothing but an `active: true` answer.
package kratos

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"
)

const (
	// CacheTTL bounds how long a positive whoami answer is reused, and therefore
	// how long a session revoked in Kratos itself can outlive the revocation.
	CacheTTL = 20 * time.Second

	whoamiTimeout   = 3 * time.Second
	maxCacheEntries = 1024
	maxWhoamiBytes  = 1 << 20

	// slowFailure and failurePause keep an unreachable Kratos from adding its full
	// timeout to every request: after one slow failure, callers fail at once for a
	// moment. Playback segments pass through here too.
	slowFailure  = time.Second
	failurePause = 2 * time.Second
)

var (
	// ErrNoSession means nobody is signed in with this cookie.
	ErrNoSession = errors.New("no active kratos session")
	// ErrSecondFactor means the session exists but the account's second factor
	// (TOTP or a recovery code) has not been presented yet.
	ErrSecondFactor = errors.New("kratos session needs a second factor")
	// ErrUnavailable means Kratos gave no usable answer. Callers fail closed, but
	// must not report the visitor as signed out.
	ErrUnavailable = errors.New("kratos is unavailable")
)

// Identity is the part of a Kratos session this application uses.
type Identity struct {
	ID            string
	SessionID     string
	Email         string
	EmailVerified bool
	Username      string
	Name          string
	// Role and LegacyID come from metadata_public, which only the Kratos admin API
	// can write.
	Role      string
	LegacyID  string
	ExpiresAt time.Time
}

type cacheKey [sha256.Size]byte

type cacheEntry struct {
	identity *Identity
	until    time.Time
}

// Client talks to the Kratos public API over the internal network.
type Client struct {
	whoamiURL string
	http      *http.Client
	now       func() time.Time
	group     singleflight.Group

	mu          sync.Mutex
	cache       map[cacheKey]cacheEntry
	revoked     map[string]time.Time // session id -> refuse until
	pausedUntil time.Time
}

// NewClient returns a client for the Kratos public API at internalURL.
func NewClient(internalURL string) *Client {
	return &Client{
		whoamiURL: strings.TrimRight(strings.TrimSpace(internalURL), "/") + "/sessions/whoami",
		http: &http.Client{
			Timeout: whoamiTimeout,
			// No proxy: session cookies must never travel through HTTP_PROXY.
			Transport:     &http.Transport{MaxIdleConnsPerHost: 8, IdleConnTimeout: 90 * time.Second},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		now:     time.Now,
		cache:   make(map[cacheKey]cacheEntry),
		revoked: make(map[string]time.Time),
	}
}

// Whoami returns the identity behind the request's cookies.
//
// Positive answers are cached for CacheTTL under the SHA-256 of the Cookie
// header, and concurrent requests share one call. Failures are never cached.
func (c *Client) Whoami(r *http.Request) (*Identity, error) {
	cookie := strings.Join(r.Header.Values("Cookie"), "; ")
	if cookie == "" {
		return nil, ErrNoSession
	}
	key := cacheKey(sha256.Sum256([]byte(cookie)))

	c.mu.Lock()
	now := c.now()
	entry, cached := c.cache[key]
	paused := now.Before(c.pausedUntil)
	c.mu.Unlock()
	if cached && now.Before(entry.until) {
		return entry.identity, nil
	}
	if paused {
		return nil, ErrUnavailable
	}

	// Detached from the request: one visitor closing a tab must not fail the
	// others waiting for the same answer. The client timeout still bounds it.
	result := c.group.DoChan(string(key[:]), func() (any, error) { return c.fetch(cookie, key) })
	select {
	case <-r.Context().Done():
		return nil, fmt.Errorf("%w: %w", ErrUnavailable, r.Context().Err())
	case res := <-result:
		if res.Err != nil {
			return nil, res.Err
		}
		return res.Val.(*Identity), nil
	}
}

// Forget drops the caller's session from the cache and refuses it until every
// answer that could already be in flight has expired. It is the server half of
// a logout; the browser ends the Kratos session itself.
func (c *Client) Forget(r *http.Request) error {
	identity, err := c.Whoami(r)
	if errors.Is(err, ErrNoSession) || errors.Is(err, ErrSecondFactor) {
		return nil // nothing is cached for this cookie
	}
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	for id, until := range c.revoked {
		if !now.Before(until) {
			delete(c.revoked, id)
		}
	}
	c.revoked[identity.SessionID] = now.Add(CacheTTL + 2*whoamiTimeout)
	// The same session can be cached under several Cookie headers.
	for key, entry := range c.cache {
		if entry.identity.SessionID == identity.SessionID {
			delete(c.cache, key)
		}
	}
	return nil
}

func (c *Client) fetch(cookie string, key cacheKey) (*Identity, error) {
	started := c.now()
	identity, err := c.whoami(cookie)

	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	if err != nil {
		if errors.Is(err, ErrUnavailable) && now.Sub(started) >= slowFailure {
			c.pausedUntil = now.Add(failurePause)
		}
		return nil, err
	}
	if now.Before(c.revoked[identity.SessionID]) || !now.Before(identity.ExpiresAt) {
		return nil, ErrNoSession
	}
	if len(c.cache) >= maxCacheEntries {
		for k, entry := range c.cache {
			if !now.Before(entry.until) {
				delete(c.cache, k)
			}
		}
		for k := range c.cache {
			if len(c.cache) < maxCacheEntries {
				break
			}
			delete(c.cache, k)
		}
	}
	until := now.Add(CacheTTL)
	if identity.ExpiresAt.Before(until) {
		until = identity.ExpiresAt
	}
	c.cache[key] = cacheEntry{identity: identity, until: until}
	return identity, nil
}

type whoamiResponse struct {
	ID        string    `json:"id"`
	Active    bool      `json:"active"`
	ExpiresAt time.Time `json:"expires_at"`
	Identity  *struct {
		ID     string `json:"id"`
		State  string `json:"state"`
		Traits struct {
			Email    string `json:"email"`
			Username string `json:"username"`
			Name     any    `json:"name"`
		} `json:"traits"`
		MetadataPublic map[string]any `json:"metadata_public"`
		Addresses      []struct {
			Value    string `json:"value"`
			Verified bool   `json:"verified"`
		} `json:"verifiable_addresses"`
	} `json:"identity"`
}

func (c *Client) whoami(cookie string) (*Identity, error) {
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, c.whoamiURL, nil)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	req.Header.Set("Cookie", cookie)
	req.Header.Set("Accept", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxWhoamiBytes))
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}

	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized:
		return nil, ErrNoSession
	case http.StatusForbidden:
		var refusal struct {
			Error struct {
				ID string `json:"id"`
			} `json:"error"`
		}
		if json.Unmarshal(body, &refusal) == nil && refusal.Error.ID == "session_aal2_required" {
			return nil, ErrSecondFactor
		}
		return nil, ErrNoSession
	default:
		return nil, fmt.Errorf("%w: whoami answered HTTP %d", ErrUnavailable, resp.StatusCode)
	}

	var session whoamiResponse
	if err := json.Unmarshal(body, &session); err != nil {
		// The error text of a decode failure can quote the body, i.e. personal data.
		return nil, fmt.Errorf("%w: unreadable whoami answer", ErrUnavailable)
	}
	id := session.Identity
	if !session.Active || session.ID == "" || id == nil || id.ID == "" || (id.State != "" && id.State != "active") {
		return nil, ErrNoSession
	}
	email := strings.ToLower(strings.TrimSpace(id.Traits.Email))
	identity := &Identity{
		ID:        id.ID,
		SessionID: session.ID,
		Email:     email,
		Username:  strings.TrimSpace(id.Traits.Username),
		Name:      displayName(id.Traits.Name),
		Role:      metadataString(id.MetadataPublic, "role"),
		LegacyID:  strings.TrimSpace(metadataString(id.MetadataPublic, "legacy_casdoor_id")),
		ExpiresAt: session.ExpiresAt,
	}
	for _, address := range id.Addresses {
		if address.Verified && email != "" && strings.EqualFold(strings.TrimSpace(address.Value), email) {
			identity.EmailVerified = true
		}
	}
	return identity, nil
}

func metadataString(metadata map[string]any, key string) string {
	value, _ := metadata[key].(string)
	return value
}

// displayName accepts both common trait shapes: a string, or {first, last}.
func displayName(value any) string {
	switch name := value.(type) {
	case string:
		return strings.TrimSpace(name)
	case map[string]any:
		return strings.TrimSpace(metadataString(name, "first") + " " + metadataString(name, "last"))
	}
	return ""
}
