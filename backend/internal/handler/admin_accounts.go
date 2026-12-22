package handler

import (
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	"geekmovievault/internal/httputil"
	"geekmovievault/internal/middleware"
)

// accountOut is one row of the admin account list. IsAdmin is as of the account's
// last sign-in: the role lives in Kratos and is only known from a session.
type accountOut struct {
	ID       int     `json:"id" db:"id"`
	Username string  `json:"username" db:"username"`
	Email    *string `json:"email" db:"email"`
	Approved *bool   `json:"approved" db:"approved"`
	IsAdmin  bool    `json:"is_admin" db:"is_admin"`
}

// ListAccounts handles GET /api/admin/accounts
func (h *Handler) ListAccounts(w http.ResponseWriter, r *http.Request) {
	accounts := []accountOut{}
	err := h.DB.SelectContext(r.Context(), &accounts, `SELECT users.id, users.username, NULLIF(k.email, '') AS email, k.approved,
		COALESCE(k.is_admin AND k.approved, 0) AS is_admin
		FROM users LEFT JOIN kratos_identities k ON k.user_id = users.id
		ORDER BY k.approved ASC NULLS LAST, users.id DESC`)
	if err != nil {
		httputil.ErrorCode(w, http.StatusInternalServerError, httputil.CodeAccountsLoadFailed, "Hesaplar yüklenemedi")
		return
	}
	httputil.JSON(w, http.StatusOK, accounts)
}

// SetAccountApproval handles PUT /api/admin/accounts/{userID}/approval
func (h *Handler) SetAccountApproval(w http.ResponseWriter, r *http.Request) {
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
	result, err := h.DB.ExecContext(r.Context(), "UPDATE kratos_identities SET approved = ? WHERE user_id = ?", *req.Approved, id)
	if err != nil {
		httputil.ErrorCode(w, http.StatusInternalServerError, httputil.CodeApprovalUpdateFailed, "Onay durumu güncellenemedi")
		return
	}
	if count, err := result.RowsAffected(); err != nil || count != 1 {
		httputil.ErrorCode(w, http.StatusNotFound, httputil.CodeAccountNotFound, "Hesap bulunamadı")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
