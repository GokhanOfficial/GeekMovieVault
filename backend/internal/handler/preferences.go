package handler

import (
	"context"
	"net/http"

	"geekmovievault/internal/httputil"
	"geekmovievault/internal/middleware"
)

type preferences struct {
	UILanguage *string `json:"ui_language"`
}

// Read outside the authentication cache so changes are visible on the next request.
func (h *Handler) uiLanguage(ctx context.Context, id int) (*string, error) {
	var lang *string
	err := h.DB.QueryRowContext(ctx, "SELECT (SELECT ui_language FROM user_preferences WHERE user_id = ?)", id).Scan(&lang)
	return lang, err
}

func (h *Handler) Preferences(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	user := middleware.UserFromContext(r.Context())
	if user == nil {
		httputil.ErrorCode(w, http.StatusUnauthorized, httputil.CodeAuthenticationRequired, "Oturum açılmamış")
		return
	}
	var out preferences
	var err error
	if r.Method == http.MethodPut {
		if err := httputil.ReadJSONWithWriter(w, r, &out); err != nil {
			httputil.BadRequest(w, r, err)
			return
		}
		var lang string
		if out.UILanguage != nil {
			lang = *out.UILanguage
		}
		switch lang {
		case "tr", "en", "de", "fr", "es", "pt-BR", "it", "ru":
			_, err = h.DB.ExecContext(r.Context(), `INSERT INTO user_preferences(user_id,ui_language) VALUES(?,?)
 ON CONFLICT(user_id) DO UPDATE SET ui_language=excluded.ui_language, updated_at=CURRENT_TIMESTAMP`, user.ID, lang)
		default:
			httputil.ErrorCode(w, http.StatusBadRequest, httputil.CodeInvalidLanguage, "Geçersiz arayüz dili")
			return
		}
	} else {
		out.UILanguage, err = h.uiLanguage(r.Context(), user.ID)
	}
	if err != nil {
		httputil.ErrorCode(w, http.StatusInternalServerError, httputil.CodeDatabaseError, "Veritabanı hatası")
		return
	}
	httputil.JSON(w, http.StatusOK, out)
}
