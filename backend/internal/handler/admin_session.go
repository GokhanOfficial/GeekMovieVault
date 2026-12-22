package handler

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/url"
	"strconv"

	"github.com/go-chi/chi/v5"

	"geekmovievault/internal/httputil"
	"geekmovievault/internal/middleware"
	"geekmovievault/internal/models"
)

func (h *Handler) trustedAdminOrigin(r *http.Request) bool {
	if origin := r.Header.Get("Origin"); origin != "" {
		if h.Config == nil || h.Config.OIDC.RedirectURI == "" {
			return false
		}
		u, err := url.Parse(h.Config.OIDC.RedirectURI)
		return err == nil && u.Scheme != "" && u.Host != "" && origin == u.Scheme+"://"+u.Host
	}
	// CLI clients need no Origin. Browsers send Origin on admin mutations.
	return true
}

// isAdminUser reports whether user has administrator privileges.
//
// In OIDC mode (h.OIDC != nil), admin rights are derived dynamically from
// ADMIN_EMAILS / ADMIN_SUBS against the user's approved Casdoor oidc_accounts
// binding — never from users.is_admin. When both env allowlists are empty this
// fails closed (returns false). In legacy test fixtures (h.OIDC == nil) it
// falls back to user.IsAdmin.
func (h *Handler) isAdminUser(ctx context.Context, user *models.User) (bool, error) {
	if user == nil {
		return false, nil
	}
	if h.OIDC == nil {
		return user.IsAdmin, nil
	}
	if h.Config == nil || !h.Config.OIDC.HasAdmins() {
		return false, nil
	}
	var row struct {
		Issuer   string  `db:"issuer"`
		Subject  *string `db:"subject"`
		Email    string  `db:"email"`
		Approved bool    `db:"approved"`
	}
	err := h.DB.GetContext(ctx, &row,
		`SELECT issuer, subject, email, approved FROM oidc_accounts WHERE user_id = ?`, user.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	issuer := h.oidcIssuer()
	if issuer == "" || row.Issuer != issuer || !row.Approved {
		return false, nil
	}
	sub := ""
	if row.Subject != nil {
		sub = *row.Subject
	}
	return h.Config.OIDC.IsAdmin(row.Email, sub), nil
}

// AdminOIDCRequired protects /api/admin/* using the existing Casdoor OIDC
// session and the ADMIN_EMAILS / ADMIN_SUBS allowlist.
//   - No valid session -> 401 Unauthorized
//   - Unapproved account, non-admin user, empty allowlist (fail-closed),
//     or untrusted Origin on mutation -> 403 Forbidden
func (h *Handler) AdminOIDCRequired(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		user, err := h.Auth.Session(r)
		if err != nil {
			httputil.ErrorCode(w, http.StatusServiceUnavailable, httputil.CodeSessionCheckFailed, "Oturum şu anda doğrulanamıyor")
			return
		}
		if user == nil {
			httputil.ErrorCode(w, http.StatusUnauthorized, httputil.CodeSessionCheckFailed, "Oturum doğrulanamadı")
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions && !h.trustedAdminOrigin(r) {
			httputil.ErrorCode(w, http.StatusForbidden, httputil.CodeAdminRequestRejected, "Yönetim isteği reddedildi")
			return
		}
		approved, err := h.Auth.Approved(r.Context(), user.ID)
		if err != nil {
			httputil.ErrorCode(w, http.StatusServiceUnavailable, httputil.CodeAccountCheckFailed, "Hesap durumu doğrulanamıyor")
			return
		}
		if !approved {
			httputil.ErrorCode(w, http.StatusForbidden, httputil.CodeApprovalRequired, "Yönetici onayı gerekiyor")
			return
		}
		isAdmin, err := h.isAdminUser(r.Context(), user)
		if err != nil {
			httputil.ErrorCode(w, http.StatusServiceUnavailable, httputil.CodeAdminCheckFailed, "Yönetici yetkisi doğrulanamıyor")
			return
		}
		if !isAdmin {
			httputil.ErrorCode(w, http.StatusForbidden, httputil.CodeAdminRequired, "Bu işlem için yönetici yetkisi gerekiyor")
			return
		}
		adminUser := *user
		adminUser.IsAdmin = true
		ctx := context.WithValue(r.Context(), middleware.UserContextKey, &adminUser)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

type oidcAccountOut struct {
	ID       int     `json:"id"`
	Username string  `json:"username"`
	Email    *string `json:"email"`
	Approved *bool   `json:"approved"`
	IsAdmin  bool    `json:"is_admin"`
}

func (h *Handler) ListOIDCAccounts(w http.ResponseWriter, r *http.Request) {
	type accountRow struct {
		ID       int     `db:"id"`
		Username string  `db:"username"`
		Issuer   *string `db:"issuer"`
		Subject  *string `db:"subject"`
		Email    *string `db:"email"`
		Approved *bool   `db:"approved"`
	}
	var rows []accountRow
	err := h.DB.SelectContext(r.Context(), &rows, `SELECT users.id, users.username, issuer, subject, email, approved
		FROM users LEFT JOIN oidc_accounts ON user_id = users.id
		ORDER BY approved ASC NULLS LAST, users.id DESC`)
	if err != nil {
		httputil.ErrorCode(w, http.StatusInternalServerError, httputil.CodeAccountsLoadFailed, "Hesaplar yüklenemedi")
		return
	}
	issuer := h.oidcIssuer()
	accounts := make([]oidcAccountOut, 0, len(rows))
	for _, row := range rows {
		isAdmin := false
		if h.Config != nil && issuer != "" && row.Issuer != nil && *row.Issuer == issuer &&
			row.Approved != nil && *row.Approved {
			email, sub := "", ""
			if row.Email != nil {
				email = *row.Email
			}
			if row.Subject != nil {
				sub = *row.Subject
			}
			isAdmin = h.Config.OIDC.IsAdmin(email, sub)
		}
		accounts = append(accounts, oidcAccountOut{
			ID:       row.ID,
			Username: row.Username,
			Email:    row.Email,
			Approved: row.Approved,
			IsAdmin:  isAdmin,
		})
	}
	httputil.JSON(w, http.StatusOK, accounts)
}

func (h *Handler) SetOIDCApproval(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(chi.URLParam(r, "userID"))
	if err != nil || id < 1 {
		httputil.ErrorCode(w, http.StatusNotFound, httputil.CodeAccountNotFound, "Hesap bulunamadı")
		return
	}
	var req struct {
		Approved *bool `json:"approved"`
	}
	if err := httputil.ReadJSONWithWriter(w, r, &req); err != nil || req.Approved == nil {
		httputil.ErrorCode(w, http.StatusBadRequest, httputil.CodeInvalidApproval, "Geçerli bir onay durumu gerekiyor")
		return
	}
	if !*req.Approved {
		if self := middleware.UserFromContext(r.Context()); self != nil && self.ID == id {
			httputil.ErrorCode(w, http.StatusBadRequest, httputil.CodeSelfRevocationForbidden, "Kendi hesabınızın onayını kaldıramazsınız")
			return
		}
	}
	result, err := h.DB.ExecContext(r.Context(), "UPDATE oidc_accounts SET approved = ? WHERE user_id = ?", *req.Approved, id)
	if err != nil {
		httputil.ErrorCode(w, http.StatusInternalServerError, httputil.CodeApprovalUpdateFailed, "Onay durumu güncellenemedi")
		return
	}
	if count, err := result.RowsAffected(); err != nil || count != 1 {
		httputil.ErrorCode(w, http.StatusNotFound, httputil.CodeOidcAccountNotFound, "Casdoor hesabı bulunamadı")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
