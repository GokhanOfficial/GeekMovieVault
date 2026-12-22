package handler

import (
	"log"
	"net/http"
	"time"

	"geekmovievault/internal/auth"
	"geekmovievault/internal/config"
	"geekmovievault/internal/httputil"
	"geekmovievault/internal/middleware"
	"geekmovievault/internal/models"
)

type userOut struct {
	UILanguage     *string   `json:"ui_language" db:"-"`
	ID             int       `json:"id" db:"id"`
	Username       string    `json:"username" db:"username"`
	DisplayName    *string   `json:"display_name" db:"display_name"`
	IsAdmin        bool      `json:"is_admin" db:"is_admin"`
	TelegramChatID *string   `json:"telegram_chat_id" db:"telegram_chat_id"`
	CreatedAt      time.Time `json:"created_at" db:"created_at"`
}

func toUserOut(u *models.User) userOut {
	return userOut{
		ID:             u.ID,
		Username:       u.Username,
		DisplayName:    u.DisplayName,
		IsAdmin:        u.IsAdmin,
		TelegramChatID: u.TelegramChatID,
		CreatedAt:      u.CreatedAt,
	}
}

// --- Handlers ---

// Logout handles POST /api/auth/logout
func (h *Handler) Logout(w http.ResponseWriter, r *http.Request) {
	// Clear under BOTH names, not just the one currently being issued.
	//
	// extractToken reads the prefixed name first and then the bare one, and it
	// has to: that is what lets a deployment turn COOKIE_SECURE on without
	// logging everybody out. The consequence is that a browser can legitimately
	// be holding either one -- or both, during the changeover. Clearing only the
	// issued name means a session started before the switch survives a logout:
	// the request returns 200, the UI says signed out, and the next navigation
	// is authenticated again.
	//
	// A browser matches a cookie for deletion on (name, domain, path), so the
	// Secure attribute does not have to match what was set; sending both is
	// simply the only way to cover both. The Secure flag on the bare-name cookie
	// is deliberately left at the current setting, because a __Host- cookie
	// requires Secure and the plain one must stay settable over plain HTTP for
	// the local-LAN deployment this branch exists for.
	for _, name := range []string{middleware.SessionCookieName, middleware.PrefixedSessionCookieName} {
		http.SetCookie(w, &http.Cookie{
			Name:     name,
			Value:    "",
			Path:     "/",
			MaxAge:   -1,
			HttpOnly: true,
			SameSite: http.SameSiteLaxMode,
			Secure:   h.Config.CookieSecure,
		})
	}
	response := map[string]string{"detail": "Çıkış yapıldı"}
	if h.OIDC != nil {
		oidcHeaders(w)
		h.cancelOIDC(w, r)
		if user, _ := h.Auth.Session(r); user != nil {
			response["redirect_to"] = h.OIDC.EndSessionURL(r.Context())
		}
	}
	httputil.JSON(w, http.StatusOK, response)
}

// Me handles GET /api/auth/me
func (h *Handler) Me(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	user := middleware.UserFromContext(r.Context())
	if user == nil {
		httputil.ErrorCode(w, http.StatusUnauthorized, httputil.CodeAuthenticationRequired, "Oturum açılmamış")
		return
	}
	out := toUserOut(user)
	lang, langErr := h.uiLanguage(r.Context(), user.ID)
	if langErr != nil {
		httputil.ErrorCode(w, http.StatusServiceUnavailable, httputil.CodeAccountCheckFailed, "Hesap durumu şu anda doğrulanamıyor")
		return
	}
	out.UILanguage = lang
	isAdmin, err := h.isAdminUser(r.Context(), user)
	if err != nil {
		httputil.ErrorCode(w, http.StatusServiceUnavailable, httputil.CodeAccountCheckFailed, "Hesap durumu şu anda doğrulanamıyor")
		return
	}
	out.IsAdmin = isAdmin
	httputil.JSON(w, http.StatusOK, out)
}

// sessionResponse always carries "user": null is the answer "signed out".
type sessionResponse struct {
	User            *userOut `json:"user"`
	PendingApproval bool     `json:"pending_approval,omitempty"`
}

// Session handles GET /api/auth/session
//
// It is /me for a caller who does not know yet whether anyone is signed in. An
// anonymous visitor, or one whose cookie expired, gets 200 with a null user, so
// the first load of the login page is not a 401 in the console. A failed lookup
// is a 503 instead: the session may well be valid.
func (h *Handler) Session(w http.ResponseWriter, r *http.Request) {
	// The answer flips on login and logout under one URL.
	w.Header().Set("Cache-Control", "no-store")
	user, err := h.Auth.Session(r)
	if err != nil {
		log.Printf("auth: session lookup failed: %v", err)
		httputil.ErrorCode(w, http.StatusServiceUnavailable, httputil.CodeSessionCheckFailed, "Oturum şu anda doğrulanamıyor")
		return
	}
	var resp sessionResponse
	if user != nil {
		out := toUserOut(user)
		lang, langErr := h.uiLanguage(r.Context(), user.ID)
		if langErr != nil {
			httputil.ErrorCode(w, http.StatusServiceUnavailable, httputil.CodeAccountCheckFailed, "Hesap durumu şu anda doğrulanamıyor")
			return
		}
		out.UILanguage = lang
		if h.OIDC != nil {
			approved, err := h.Auth.Approved(r.Context(), user.ID)
			if err != nil {
				httputil.ErrorCode(w, http.StatusServiceUnavailable, httputil.CodeAccountCheckFailed, "Hesap durumu şu anda doğrulanamıyor")
				return
			}
			resp.PendingApproval = !approved
			if approved {
				isAdmin, err := h.isAdminUser(r.Context(), user)
				if err != nil {
					httputil.ErrorCode(w, http.StatusServiceUnavailable, httputil.CodeAccountCheckFailed, "Hesap durumu şu anda doğrulanamıyor")
					return
				}
				out.IsAdmin = isAdmin
			} else {
				out.IsAdmin = false
			}
		}
		resp.User = &out
	}
	httputil.JSON(w, http.StatusOK, resp)
}

// StreamToken handles GET /api/auth/stream-token
func (h *Handler) StreamToken(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserFromContext(r.Context())
	if user == nil {
		httputil.ErrorCode(w, http.StatusUnauthorized, httputil.CodeAuthenticationRequired, "Oturum açılmamış")
		return
	}
	key := h.Config.JWTSecret
	if h.OIDC != nil {
		key = auth.SessionKey(key, "casdoor-session")
	}
	token, err := auth.CreateStreamToken(user.Username, key, 24*time.Hour)
	if err != nil {
		httputil.ErrorCode(w, http.StatusInternalServerError, httputil.CodeTokenCreationFailed, "Jeton oluşturulamadı")
		return
	}
	httputil.JSON(w, http.StatusOK, map[string]string{"token": token})
}

// --- Cookie helper ---

// sessionCookieName is the name the session cookie is issued under. When the
// cookie is marked Secure, the "__Host-" prefix is applied.
//
// The __Host- prefix is enforced by browsers: a cookie carrying it is only
// accepted if it is Secure, has Path=/ and has no Domain attribute. That turns
// the browser itself into a guarantee that our session cookie cannot be
// re-scoped to a sibling subdomain by a vulnerable/hostile vhost (session
// fixation via a subdomain) and cannot be set over plain HTTP.
//
// It is only used when Secure is true, because a __Host- cookie is silently
// dropped by the browser over plain HTTP — which would break every existing
// local-LAN / http://localhost deployment.
//
// The other half of the contract lives in middleware, which reads the cookie
// back: the name is derived from the same middleware.SessionCookieName
// constant rather than spelled out here, because the two sides drifting apart is
// exactly what made every HTTPS login 401 while the bearer header kept working.
func sessionCookieName(secure bool) string {
	if secure {
		return middleware.PrefixedSessionCookieName
	}
	return "access_token"
}

func setSessionCookie(w http.ResponseWriter, user *models.User, cfg *config.Config, secret string) bool {
	token, err := auth.CreateToken(user.Username, secret, cfg.JWTExpiryDays)
	if err != nil {
		log.Printf("auth: failed to create session token for %q: %v", user.Username, err)
		return false
	}
	http.SetCookie(w, &http.Cookie{
		// Secure must not stay hardcoded to false: with the default deployment
		// (plain HTTP on a LAN, or HTTP in front of the app) the session token
		// would be sent in cleartext, so anyone on the same network can replay
		// it and become that user. cfg.CookieSecure is driven by COOKIE_SECURE
		// and auto-derives to true when CORS is restricted to https origins.
		Name: sessionCookieName(cfg.CookieSecure),
		// __Host- requires Path=/ exactly.
		Path:     "/",
		Value:    token,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   cfg.CookieSecure,
	})
	return true
}
