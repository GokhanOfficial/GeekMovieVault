// Package middleware provides HTTP middleware for the application.
package middleware

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/jmoiron/sqlx"

	"geekmovievault/internal/auth"
	"geekmovievault/internal/httputil"
	"geekmovievault/internal/models"
)

type contextKey string

const UserContextKey contextKey = "user"

// cached user entry for the in-memory auth cache.
type cachedUser struct {
	user      *models.User
	expiresAt time.Time
}

// AuthMiddleware validates JWT tokens from Bearer header, cookie, or query param.
// On success, it stores the *models.User in the request context.
// Session cookie names.
//
// The two sides of authentication must agree on these, and they used not to: the
// handler issued the cookie as "__Host-access_token" whenever COOKIE_SECURE was
// on, while this package looked for "access_token". On an HTTPS deployment that
// is not a partial failure but a total one — login returns 200 with a valid
// Set-Cookie, the browser stores it, and every subsequent request is 401 because
// the name never matches. The bearer header worked throughout, which is exactly
// what made it look like a proxy or CORS problem.
//
// The __Host- prefix is not decoration. A browser only accepts such a cookie
// when it is Secure, has Path=/ and carries no Domain attribute, which makes the
// browser itself guarantee the session cookie cannot be re-scoped to a sibling
// subdomain and cannot be set over plain HTTP. That guarantee is worth having,
// so the name stays; the reader just has to look for it.
const (
	sessionCookieName         = "access_token"
	prefixedSessionCookieName = "__Host-" + sessionCookieName
)

// SessionCookieName and PrefixedSessionCookieName are the two names the session
// cookie may be issued under, and are exported because the handlers issue the
// cookie and this package reads it back. Both sides must use these constants: an
// earlier version spelled the prefixed name out in one file and looked up only
// the bare one in the other, which made every authenticated request 401 on any
// deployment with COOKIE_SECURE=true.
const (
	// SessionCookieName is the plain cookie name, used when the cookie is not
	// marked Secure.
	SessionCookieName = sessionCookieName
	// PrefixedSessionCookieName is the __Host- form, used when it is.
	PrefixedSessionCookieName = prefixedSessionCookieName
)

type AuthMiddleware struct {
	db              *sqlx.DB
	jwtSecret       string
	cacheTTL        time.Duration
	requireApproval bool

	mu    sync.RWMutex
	cache map[string]cachedUser
}

// NewAuthMiddleware creates a new auth middleware instance.
func NewAuthMiddleware(db *sqlx.DB, jwtSecret string, cacheTTL time.Duration) *AuthMiddleware {
	return &AuthMiddleware{
		db:        db,
		jwtSecret: jwtSecret,
		cacheTTL:  cacheTTL,
		cache:     make(map[string]cachedUser),
	}
}

// NewOIDCAuthMiddleware isolates Casdoor sessions from old local sessions and
// checks account approval against SQLite on each protected request.
func NewOIDCAuthMiddleware(db *sqlx.DB, jwtSecret string) *AuthMiddleware {
	a := NewAuthMiddleware(db, auth.SessionKey(jwtSecret, "casdoor-session"), 0)
	a.requireApproval = true
	return a
}

func (a *AuthMiddleware) Approved(ctx context.Context, userID int) (bool, error) {
	if !a.requireApproval {
		return true, nil
	}
	var approved bool
	err := a.db.GetContext(ctx, &approved, "SELECT approved FROM oidc_accounts WHERE user_id = ?", userID)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return approved, err
}

// Required returns middleware that rejects unauthenticated requests with 401.
func (a *AuthMiddleware) Required(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user := a.authenticate(r)
		if user == nil {
			httputil.ErrorCode(w, http.StatusUnauthorized, httputil.CodeSessionCheckFailed, "Oturum doğrulanamadı")
			return
		}
		approved, err := a.Approved(r.Context(), user.ID)
		if err != nil {
			httputil.ErrorCode(w, http.StatusServiceUnavailable, httputil.CodeAccountCheckFailed, "Hesap durumu doğrulanamıyor")
			return
		}
		if !approved {
			httputil.ErrorCode(w, http.StatusForbidden, httputil.CodeApprovalRequired, "Yönetici onayı gerekiyor")
			return
		}
		ctx := context.WithValue(r.Context(), UserContextKey, user)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// StreamOptional is Optional for the streaming proxy: it also accepts the
// ?token= query parameter and the playback-only stream token.
//
// It is the ONLY middleware that does so. A ?token= credential is logged by
// every proxy in the path and echoed in Referer headers, so the token it
// accepts is scoped to playback and is rejected by Required — otherwise
// "copy the player link" would hand out a credential that works on /api/admin
// for the token's whole lifetime.
func (a *AuthMiddleware) StreamOptional(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if user := a.authenticateStream(r); user != nil {
			approved, err := a.Approved(r.Context(), user.ID)
			if err != nil {
				httputil.ErrorCode(w, http.StatusServiceUnavailable, httputil.CodeAccountCheckFailed, "Hesap durumu doğrulanamıyor")
				return
			}
			if !approved {
				httputil.ErrorCode(w, http.StatusForbidden, httputil.CodeApprovalRequired, "Yönetici onayı gerekiyor")
				return
			}
			ctx := context.WithValue(r.Context(), UserContextKey, user)
			r = r.WithContext(ctx)
		}
		next.ServeHTTP(w, r)
	})
}

// Session resolves the caller's session under the same rules as Required, but
// keeps "nobody is signed in" (nil, nil) apart from "could not check" (an
// error), which Required folds into one 401.
func (a *AuthMiddleware) Session(r *http.Request) (*models.User, error) {
	username := a.sessionUsername(extractToken(r))
	if username == "" {
		return nil, nil
	}
	return a.findUser(username)
}

// authenticate extracts and validates a JWT token from the request.
//
// Only full session tokens are accepted. The 2FA step-1 ticket is signed with
// the same secret and carries a valid username, so parsing it as a session
// would let anyone who knows a password skip the Telegram code entirely. The
// playback-only stream token is rejected here too, for the same reason: it is
// minted to be pasted into a URL and must not be usable as a session.
func (a *AuthMiddleware) authenticate(r *http.Request) *models.User {
	return a.authenticateWith(r, extractToken(r))
}

// authenticateStream is authenticate, but it also accepts the ?token= query
// parameter and permits the playback-only stream token. It exists for the
// streaming proxy and nothing else.
func (a *AuthMiddleware) authenticateStream(r *http.Request) *models.User {
	token := extractTokenAllowQuery(r)
	if token == "" {
		return nil
	}

	// A stream token may only be used for playback. Resolve it without the
	// session check, then confirm its type here, so the rule lives in one
	// place instead of depending on which parse function each caller picked.
	username, err := auth.ExtractUsername(token, a.jwtSecret)
	if err != nil || username == "" {
		return nil
	}
	claims, err := auth.ParseToken(token, a.jwtSecret)
	if err != nil {
		return nil
	}
	if claims.IsSession() || claims.IsStream() {
		return a.lookupUser(username)
	}
	return nil // pre_auth and anything unknown
}

// authenticateWith resolves a token to a user, accepting session tokens only.
func (a *AuthMiddleware) authenticateWith(r *http.Request, token string) *models.User {
	username := a.sessionUsername(token)
	if username == "" {
		return nil
	}
	return a.lookupUser(username)
}

// sessionUsername returns the account a session token names, or "" for anything
// that is not a valid session token.
func (a *AuthMiddleware) sessionUsername(token string) string {
	if token == "" {
		return ""
	}
	username, err := auth.ExtractSessionUsername(token, a.jwtSecret)
	if err != nil {
		return ""
	}
	return username
}

// lookupUser resolves a username to a user, via the short-lived cache first.
//
// It does not check the token, only that the account still exists: a deleted
// or renamed user must stop working immediately, and the cache is only ever
// populated from a successful read.
func (a *AuthMiddleware) lookupUser(username string) *models.User {
	user, err := a.findUser(username)
	if err != nil {
		return nil
	}
	return user
}

// findUser is lookupUser with the database failure still visible. A missing
// account is (nil, nil).
func (a *AuthMiddleware) findUser(username string) (*models.User, error) {
	// Check cache first.
	if user := a.getCached(username); user != nil {
		return user, nil
	}

	// DB lookup.
	var user models.User
	if err := a.db.Get(&user, "SELECT * FROM users WHERE username = ?", username); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}

	a.setCache(username, &user)
	return &user, nil
}

// extractToken tries Bearer header → cookie.
//
// The ?token= query parameter is deliberately NOT consulted here. Stream links
// need it — VLC and friends cannot send an Authorization header — but a token
// in a URL is a credential that ends up in browser history, proxy access logs
// and Referer headers, so it is accepted on the streaming route and nowhere
// else. See StreamOptional.
func extractToken(r *http.Request) string {
	// 1. Authorization: Bearer <token>
	if ah := r.Header.Get("Authorization"); strings.HasPrefix(strings.ToLower(ah), "bearer ") {
		return ah[7:]
	}
	// 2. Cookie
	//
	// Both names are checked, and the prefixed one first. When the cookie is
	// marked Secure it is issued as __Host-access_token, and looking for the bare
	// name only is what made every authenticated request 401 on a correctly
	// configured HTTPS deployment: the login response really did set a valid
	// cookie, the browser really did store it, and the lookup simply never
	// matched. The bare name is still read so that flipping COOKIE_SECURE on an
	// existing deployment does not log everybody out until the cookie expires.
	if c, err := r.Cookie(prefixedSessionCookieName); err == nil && c.Value != "" {
		return c.Value
	}
	if c, err := r.Cookie(sessionCookieName); err == nil && c.Value != "" {
		return c.Value
	}
	return ""
}

// extractTokenAllowQuery additionally accepts ?token=.
//
// Only the stream proxy may use this. A query-string token is bearer material
// in a place that gets logged and forwarded automatically, so widening it to
// other routes turns "a shareable playback link" into "a 24-hour admin session
// pasted into a chat app" — the stream token is not a session token, but it is
// signed with the same secret and was, until the token types were split,
// indistinguishable from one.
func extractTokenAllowQuery(r *http.Request) string {
	if t := extractToken(r); t != "" {
		return t
	}
	return r.URL.Query().Get("token")
}

func (a *AuthMiddleware) getCached(username string) *models.User {
	if a.cacheTTL <= 0 {
		return nil
	}
	a.mu.RLock()
	entry, ok := a.cache[username]
	a.mu.RUnlock()
	if !ok || time.Now().After(entry.expiresAt) {
		if ok {
			a.mu.Lock()
			delete(a.cache, username)
			a.mu.Unlock()
		}
		return nil
	}
	return entry.user
}

func (a *AuthMiddleware) setCache(username string, user *models.User) {
	if a.cacheTTL <= 0 {
		return
	}
	a.mu.Lock()
	a.cache[username] = cachedUser{
		user:      user,
		expiresAt: time.Now().Add(a.cacheTTL),
	}
	a.mu.Unlock()
}

// InvalidateCache removes a user from the auth cache.
func (a *AuthMiddleware) InvalidateCache(username string) {
	a.mu.Lock()
	delete(a.cache, username)
	a.mu.Unlock()
}

// InvalidateAllCache clears the entire auth cache.
func (a *AuthMiddleware) InvalidateAllCache() {
	a.mu.Lock()
	a.cache = make(map[string]cachedUser)
	a.mu.Unlock()
}

// UserFromContext extracts the authenticated user from the request context.
func UserFromContext(ctx context.Context) *models.User {
	user, _ := ctx.Value(UserContextKey).(*models.User)
	return user
}
