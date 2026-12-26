// Package middleware provides HTTP middleware for the application.
package middleware

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"net/http"
	"strings"

	"github.com/jmoiron/sqlx"

	"geekmovievault/internal/accounts"
	"geekmovievault/internal/auth"
	"geekmovievault/internal/config"
	"geekmovievault/internal/httputil"
	"geekmovievault/internal/kratos"
	"geekmovievault/internal/models"
)

type contextKey string

const (
	UserContextKey contextKey = "user"
	// authErrorKey carries why StreamOptional could not identify the caller.
	authErrorKey contextKey = "auth_error"
	// sharedLinkKey carries the sharedLink of a request that came with a stream token.
	sharedLinkKey contextKey = "shared_link"
)

// sharedLink is the account that shared a playback link, and the title it opens.
type sharedLink struct {
	user  *models.User
	scope *auth.StreamScope
}

// Session is a signed-in browser. User.IsAdmin is the live decision, never the
// users.is_admin column.
type Session struct {
	User     *models.User
	Approved bool
}

// AuthMiddleware authenticates browsers through Kratos and playback links through
// signed stream tokens.
type AuthMiddleware struct {
	db     *sqlx.DB
	kratos *kratos.Client
	cfg    *config.Config
}

func NewAuthMiddleware(db *sqlx.DB, client *kratos.Client, cfg *config.Config) *AuthMiddleware {
	return &AuthMiddleware{db: db, kratos: client, cfg: cfg}
}

// Session resolves the caller. The error is one of kratos.ErrNoSession,
// kratos.ErrSecondFactor, or anything else for "could not check".
//
// The identity can come from the short whoami cache, but approval is read from
// SQLite every time so that a revocation takes effect at once.
func (a *AuthMiddleware) Session(r *http.Request) (*Session, error) {
	identity, err := a.kratos.Whoami(r)
	if err != nil {
		return nil, err
	}
	user, approved, err := accounts.Resolve(r.Context(), a.db, identity, a.cfg.Kratos.IsAdmin(identity))
	if err != nil {
		return nil, err
	}
	return &Session{User: user, Approved: approved}, nil
}

// Forget drops the caller's session from the whoami cache.
func (a *AuthMiddleware) Forget(r *http.Request) error {
	return a.kratos.Forget(r)
}

// WriteAuthError answers a request whose session could not be accepted. An
// unreachable Kratos is a 503: the visitor may well be signed in.
func WriteAuthError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, kratos.ErrNoSession):
		httputil.ErrorCode(w, http.StatusUnauthorized, httputil.CodeAuthenticationRequired, "Oturum açılmamış")
	case errors.Is(err, kratos.ErrSecondFactor):
		httputil.ErrorCode(w, http.StatusUnauthorized, httputil.CodeSecondFactorRequired, "İkinci doğrulama adımı gerekiyor")
	default:
		log.Printf("auth: session lookup failed: %v", err)
		w.Header().Set("Retry-After", "5")
		httputil.ErrorCode(w, http.StatusServiceUnavailable, httputil.CodeSessionCheckFailed, "Oturum şu anda doğrulanamıyor")
	}
}

func isSafeMethod(method string) bool {
	return method == http.MethodGet || method == http.MethodHead || method == http.MethodOptions
}

// SameOrigin refuses state-changing requests that another site's page sends.
func (a *AuthMiddleware) SameOrigin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isSafeMethod(r.Method) && !a.cfg.TrustedOrigin(r) {
			httputil.ErrorCode(w, http.StatusForbidden, httputil.CodeCrossOriginRejected, "Bu istek başka bir siteden geldiği için reddedildi")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// Required admits approved accounts with a live Kratos session.
func (a *AuthMiddleware) Required(next http.Handler) http.Handler {
	return a.require(next, false)
}

// AdminRequired additionally needs the Kratos admin role or a verified address in
// ADMIN_EMAILS. It fails closed.
func (a *AuthMiddleware) AdminRequired(next http.Handler) http.Handler {
	return a.require(next, true)
}

func (a *AuthMiddleware) require(next http.Handler, admin bool) http.Handler {
	next = a.SameOrigin(next)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Authenticated JSON routes carry per-user state or live operator configuration;
		// prevent browser and proxy caching from serving stale lists or flags.
		w.Header().Set("Cache-Control", "no-store")
		session, err := a.Session(r)
		switch {
		case err != nil:
			WriteAuthError(w, err)
		case !session.Approved:
			httputil.ErrorCode(w, http.StatusForbidden, httputil.CodeApprovalRequired, "Yönetici onayı gerekiyor")
		case admin && !session.User.IsAdmin:
			httputil.ErrorCode(w, http.StatusForbidden, httputil.CodeAdminRequired, "Bu işlem için yönetici yetkisi gerekiyor")
		default:
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), UserContextKey, session.User)))
		}
	})
}

// StreamOptional identifies the caller of a streaming route by the browser
// session or by a playback-only stream token (`Authorization: Bearer` or ?token=,
// because VLC and friends have no cookie).
//
// It is the ONLY middleware that accepts the token: a credential in a URL is
// logged by every proxy in the path, so it must never open the rest of the API.
// The token's owner is kept apart from a signed-in user: only a handler that calls
// RequireViewer, and so receives the token's scope, ever sees them.
//
// An unidentified caller is passed on, since signed segment URLs authenticate
// themselves; handlers that need a user call RequireUser or RequireViewer.
func (a *AuthMiddleware) StreamOptional(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		session, err := a.Session(r)
		var scope *auth.StreamScope
		if err != nil {
			shared, sharedScope, tokenErr := a.streamTokenSession(r)
			switch {
			case tokenErr != nil:
				err = tokenErr
			case shared != nil:
				session, scope, err = shared, sharedScope, nil
			}
		}
		ctx := r.Context()
		switch {
		case err != nil:
			ctx = context.WithValue(ctx, authErrorKey, err)
		case !session.Approved:
			httputil.ErrorCode(w, http.StatusForbidden, httputil.CodeApprovalRequired, "Yönetici onayı gerekiyor")
			return
		case scope != nil:
			ctx = context.WithValue(ctx, sharedLinkKey, sharedLink{session.User, scope})
		default:
			ctx = context.WithValue(ctx, UserContextKey, session.User)
		}
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// streamTokenSession resolves the request's stream token; no valid token, or one
// whose account is gone, is (nil, nil, nil).
func (a *AuthMiddleware) streamTokenSession(r *http.Request) (*Session, *auth.StreamScope, error) {
	username, scope, err := auth.ParseStreamToken(streamToken(r), a.cfg.JWTSecret)
	if err != nil {
		return nil, nil, nil
	}
	var row struct {
		models.User
		Approved bool `db:"approved"`
	}
	err = a.db.GetContext(r.Context(), &row, `SELECT users.*, COALESCE(k.approved, 0) AS approved
		FROM users LEFT JOIN kratos_identities k ON k.user_id = users.id WHERE users.username = ?`, username)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	row.IsAdmin = false // a shared link never carries admin rights
	return &Session{User: &row.User, Approved: row.Approved}, &scope, nil
}

func streamToken(r *http.Request) string {
	if header := r.Header.Get("Authorization"); len(header) > 7 && strings.EqualFold(header[:7], "bearer ") {
		return header[7:]
	}
	return r.URL.Query().Get("token")
}

// UserFromContext extracts the authenticated user from the request context.
func UserFromContext(ctx context.Context) *models.User {
	user, _ := ctx.Value(UserContextKey).(*models.User)
	return user
}

// RequireViewer returns the signed-in user, or the owner of the shared link the
// request carries. A non-nil scope means the latter: the handler must refuse anything
// but that title. With neither, it answers for the handler and returns a nil user.
func RequireViewer(w http.ResponseWriter, r *http.Request) (*models.User, *auth.StreamScope) {
	if link, ok := r.Context().Value(sharedLinkKey).(sharedLink); ok {
		return link.user, link.scope
	}
	return RequireUser(w, r), nil
}

// RequireUser returns the signed-in user, or answers for the handler and returns nil.
// A shared link is not enough.
func RequireUser(w http.ResponseWriter, r *http.Request) *models.User {
	if user := UserFromContext(r.Context()); user != nil {
		return user
	}
	if _, ok := r.Context().Value(sharedLinkKey).(sharedLink); ok {
		WriteLinkForbidden(w)
		return nil
	}
	err, _ := r.Context().Value(authErrorKey).(error)
	if err == nil {
		err = kratos.ErrNoSession
	}
	WriteAuthError(w, err)
	return nil
}

// WriteLinkForbidden answers a shared link used for something it was not made for.
func WriteLinkForbidden(w http.ResponseWriter) {
	httputil.ErrorCode(w, http.StatusForbidden, httputil.CodeLinkForbidden, "Bu bağlantı yalnızca paylaşılan içeriği açar")
}
