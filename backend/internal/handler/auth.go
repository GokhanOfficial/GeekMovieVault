package handler

import (
	"errors"
	"net/http"
	"time"

	"geekmovievault/internal/auth"
	"geekmovievault/internal/httputil"
	"geekmovievault/internal/kratos"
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

// userOutFor describes an account to its owner, or answers 503 and returns nil.
func (h *Handler) userOutFor(w http.ResponseWriter, r *http.Request, u *models.User) *userOut {
	lang, err := h.uiLanguage(r.Context(), u.ID)
	if err != nil {
		httputil.ErrorCode(w, http.StatusServiceUnavailable, httputil.CodeAccountCheckFailed, "Hesap durumu şu anda doğrulanamıyor")
		return nil
	}
	return &userOut{
		UILanguage:     lang,
		ID:             u.ID,
		Username:       u.Username,
		DisplayName:    u.DisplayName,
		IsAdmin:        u.IsAdmin,
		TelegramChatID: u.TelegramChatID,
		CreatedAt:      u.CreatedAt,
	}
}

type authConfigOut struct {
	KratosPublicURL   string  `json:"kratos_public_url"`
	PortalSettingsURL *string `json:"portal_settings_url"`
}

// AuthConfig handles GET /api/auth/config: the public addresses the sign-in page
// needs before anyone is signed in.
func (h *Handler) AuthConfig(w http.ResponseWriter, _ *http.Request) {
	out := authConfigOut{KratosPublicURL: h.Config.Kratos.PublicURL}
	if portal := h.Config.Kratos.PortalSettingsURL; portal != "" {
		out.PortalSettingsURL = &portal
	}
	w.Header().Set("Cache-Control", "no-cache")
	httputil.JSON(w, http.StatusOK, out)
}

// Logout handles POST /api/auth/logout. The browser ends the Kratos session; this
// makes the server stop honouring its cached answer at once.
func (h *Handler) Logout(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if err := h.Auth.Forget(r); err != nil {
		middleware.WriteAuthError(w, err)
		return
	}
	httputil.JSON(w, http.StatusOK, map[string]string{"detail": "Çıkış yapıldı"})
}

// Me handles GET /api/auth/me
func (h *Handler) Me(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	user := middleware.RequireUser(w, r)
	if user == nil {
		return
	}
	if out := h.userOutFor(w, r, user); out != nil {
		httputil.JSON(w, http.StatusOK, out)
	}
}

// sessionResponse always carries "user": null is the answer "signed out".
type sessionResponse struct {
	User                 *userOut `json:"user"`
	PendingApproval      bool     `json:"pending_approval,omitempty"`
	SecondFactorRequired bool     `json:"second_factor_required,omitempty"`
}

// Session handles GET /api/auth/session
//
// It is /me for a caller who does not know yet whether anyone is signed in. An
// anonymous visitor, or one whose session expired, gets 200 with a null user, so
// the first load of the login page is not a 401 in the console. A failed lookup
// is a 503 instead: the session may well be valid.
func (h *Handler) Session(w http.ResponseWriter, r *http.Request) {
	// The answer flips on login and logout under one URL.
	w.Header().Set("Cache-Control", "no-store")
	session, err := h.Auth.Session(r)
	switch {
	case errors.Is(err, kratos.ErrNoSession):
		httputil.JSON(w, http.StatusOK, sessionResponse{})
	case errors.Is(err, kratos.ErrSecondFactor):
		httputil.JSON(w, http.StatusOK, sessionResponse{SecondFactorRequired: true})
	case err != nil:
		middleware.WriteAuthError(w, err)
	default:
		if out := h.userOutFor(w, r, session.User); out != nil {
			httputil.JSON(w, http.StatusOK, sessionResponse{User: out, PendingApproval: !session.Approved})
		}
	}
}

// StreamToken handles GET /api/auth/stream-token?media=…&type=…[&season=…&episode=…]
//
// The token opens that film or episode and nothing else; see resolvePlayTarget.
func (h *Handler) StreamToken(w http.ResponseWriter, r *http.Request) {
	user := middleware.RequireUser(w, r)
	if user == nil {
		return
	}
	id, season, episode, ok := h.parsePlayIdentity(w, r)
	if !ok {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	scope := auth.StreamScope{MediaID: id.String(), Season: season, Episode: episode}
	token, err := auth.CreateStreamToken(user.Username, scope, h.Config.JWTSecret, 24*time.Hour)
	if err != nil {
		httputil.ErrorCode(w, http.StatusInternalServerError, httputil.CodeTokenCreationFailed, "Jeton oluşturulamadı")
		return
	}
	httputil.JSON(w, http.StatusOK, map[string]string{"token": token})
}
