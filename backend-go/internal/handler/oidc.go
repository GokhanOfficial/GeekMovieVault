package handler

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"log"
	"net/http"
	"net/mail"
	"net/url"
	"path"
	"strings"

	"geekmovievault/internal/auth"
	"geekmovievault/internal/models"
)

const oidcCookie = "__Host-geekmovie_oidc"

func setOIDCCookie(w http.ResponseWriter, binding string, age int) {
	http.SetCookie(w, &http.Cookie{
		Name: oidcCookie, Value: binding, Path: "/", MaxAge: age,
		HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode,
	})
}

func safeOIDCReturn(raw string) string {
	if len(raw) > 2048 || !strings.HasPrefix(raw, "/") {
		return "/home"
	}
	u, err := url.ParseRequestURI(raw)
	if err != nil || u.IsAbs() || u.Host != "" || strings.HasPrefix(u.Path, "//") ||
		path.Clean(u.Path) != u.Path || strings.Contains(u.Path, "\\") || strings.ContainsAny(u.Path, "\r\n\t") {
		return "/home"
	}
	switch {
	case u.Path == "/home", u.Path == "/search", u.Path == "/discover", u.Path == "/library",
		u.Path == "/favorites", u.Path == "/settings", u.Path == "/admin",
		strings.HasPrefix(u.Path, "/admin/"),
		strings.HasPrefix(u.Path, "/media/"), strings.HasPrefix(u.Path, "/addon/"):
		return u.RequestURI()
	default:
		return "/home"
	}
}

func oidcHeaders(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
}

func (h *Handler) cancelOIDC(w http.ResponseWriter, r *http.Request) {
	if cookie, err := r.Cookie(oidcCookie); err == nil {
		h.OIDC.Cancel(cookie.Value)
		setOIDCCookie(w, "", -1)
	}
}

func (h *Handler) OIDCStart(w http.ResponseWriter, r *http.Request) {
	oidcHeaders(w)
	h.cancelOIDC(w, r)
	binding, location, err := h.OIDC.Start(r.Context(), safeOIDCReturn(r.URL.Query().Get("return_to")))
	if err != nil {
		http.Redirect(w, r, "/login?oidc=unavailable", http.StatusSeeOther)
		return
	}
	setOIDCCookie(w, binding, 300)
	http.Redirect(w, r, location, http.StatusSeeOther)
}

// oidcIssuer returns the configured OIDC issuer URL, preferring the active
// OIDCLogin instance and falling back to Config.OIDC. Returns empty string if
// unconfigured so issuer checks fail closed.
func (h *Handler) oidcIssuer() string {
	if h.OIDC != nil {
		if iss := h.OIDC.Issuer(); iss != "" {
			return iss
		}
	}
	if h.Config != nil {
		return h.Config.OIDC.EffectiveIssuer()
	}
	return ""
}

func (h *Handler) OIDCCallback(w http.ResponseWriter, r *http.Request) {
	oidcHeaders(w)
	fail := func(reason string) {
		http.Redirect(w, r, "/login?oidc="+reason, http.StatusSeeOther)
	}
	cookie, err := r.Cookie(oidcCookie)
	q := r.URL.Query()
	if err != nil || len(q["state"]) != 1 {
		fail("expired")
		return
	}
	attempt, ok := h.OIDC.Consume(cookie.Value, q.Get("state"))
	if !ok {
		fail("expired")
		return
	}
	setOIDCCookie(w, "", -1)
	if values, present := q["iss"]; present && (len(values) != 1 || values[0] != h.oidcIssuer()) {
		fail("failed")
		return
	}
	if q.Get("error") == "access_denied" {
		fail("cancelled")
		return
	}
	if q.Has("error") || len(q["code"]) != 1 || q.Get("code") == "" {
		fail("failed")
		return
	}

	identity, err := h.OIDC.Exchange(r.Context(), q.Get("code"), attempt)
	if err != nil {
		// Provider responses can contain credentials. The stage is sufficient for
		// operators to identify failed exchanges in aggregate.
		log.Print("oidc: code exchange or identity validation failed")
		fail("failed")
		return
	}
	user, err := h.resolveOIDCUser(r, identity)
	if errors.Is(err, errVerifiedEmail) {
		fail("email")
		return
	}
	if err != nil {
		log.Printf("oidc: could not resolve account: %v", err)
		fail("unavailable")
		return
	}
	if !setSessionCookie(w, user, h.Config, auth.SessionKey(h.Config.JWTSecret, "casdoor-session")) {
		fail("unavailable")
		return
	}
	http.Redirect(w, r, attempt.ReturnTo, http.StatusSeeOther)
}

var errVerifiedEmail = errors.New("a verified Casdoor email is required")

func (h *Handler) resolveOIDCUser(r *http.Request, identity auth.OIDCIdentity) (*models.User, error) {
	ctx := r.Context()
	email := strings.ToLower(strings.TrimSpace(identity.Email))
	address, parseErr := mail.ParseAddress(email)
	verified := identity.EmailVerified && parseErr == nil && address.Address == email && len(email) <= 254

	tx, err := h.DB.BeginTxx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	// Make the first operation a write so SQLite serializes simultaneous first
	// logins. The subject stays bound if an address changes or is reassigned.
	if _, err := tx.ExecContext(ctx, `UPDATE oidc_accounts SET subject = ?
		WHERE issuer = ? AND email = ? AND subject IS NULL AND ?
		AND NOT EXISTS (SELECT 1 FROM oidc_accounts WHERE issuer = ? AND subject = ?)`,
		identity.Subject, identity.Issuer, email, verified, identity.Issuer, identity.Subject); err != nil {
		return nil, err
	}
	var user models.User
	err = tx.GetContext(ctx, &user, `SELECT users.* FROM users JOIN oidc_accounts ON user_id = users.id
		WHERE issuer = ? AND subject = ?`, identity.Issuer, identity.Subject)
	if errors.Is(err, sql.ErrNoRows) {
		if !verified {
			return nil, errVerifiedEmail
		}
		key := sha256.Sum256([]byte(identity.Issuer + "\x00" + identity.Subject))
		username := "casdoor-" + hex.EncodeToString(key[:])
		if err := tx.GetContext(ctx, &user, `INSERT INTO users (username, password_hash, display_name, created_at)
			VALUES (?, '', ?, CURRENT_TIMESTAMP) RETURNING *`, username, email); err != nil {
			return nil, err
		}
		approved := h.Config != nil && h.Config.OIDC.IsAdmin(email, identity.Subject)
		if _, err := tx.ExecContext(ctx, `INSERT INTO oidc_accounts (user_id, issuer, subject, email, approved)
			VALUES (?, ?, ?, ?, ?)`, user.ID, identity.Issuer, identity.Subject, email, approved); err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &user, nil
}
