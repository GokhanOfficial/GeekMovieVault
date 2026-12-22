package handler

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"slices"

	"geekmovievault/internal/catalog"
	"geekmovievault/internal/httputil"
	"geekmovievault/internal/middleware"
)

// Read outside the authentication cache so changes are visible on the next request.
func (h *Handler) uiLanguage(ctx context.Context, id int) (*string, error) {
	var lang *string
	err := h.DB.QueryRowContext(ctx, "SELECT (SELECT ui_language FROM user_preferences WHERE user_id = ?)", id).Scan(&lang)
	return lang, err
}

var trackLanguages = []string{"tr", "en", "de", "fr", "es", "it", "pt", "ru", "ja", "ko", "ar"}

type playbackGroup struct {
	Audio    [2]string `json:"audio"`
	Subtitle [2]string `json:"subtitle"`
}

type preferences struct {
	UILanguage     *string `json:"ui_language"`
	RememberTracks bool    `json:"remember_tracks"`
	Playback       struct {
		Movie  playbackGroup `json:"movie"`
		Series playbackGroup `json:"series"`
	} `json:"playback"`
}

type preferencesPatch struct {
	UILanguage     json.RawMessage `json:"ui_language"`
	RememberTracks json.RawMessage `json:"remember_tracks"`
	Playback       json.RawMessage `json:"playback"`
}

// Decode into slices first: decoding directly into [2]string would silently
// truncate extra entries and fill missing or null entries with "".
func normalizePlayback(raw json.RawMessage) (string, bool) {
	var groups map[string]map[string][]*string
	if raw != nil && (json.Unmarshal(raw, &groups) != nil || groups == nil) {
		return "", false
	}
	if groups == nil {
		return "{}", true
	}
	for key, group := range groups {
		if (key != "movie" && key != "series") || len(group) != 2 {
			return "", false
		}
		if !normalizePair(group["audio"]) || !normalizePair(group["subtitle"]) {
			return "", false
		}
	}
	data, err := json.Marshal(groups)
	return string(data), err == nil
}

func normalizePair(pair []*string) bool {
	if len(pair) != 2 {
		return false
	}
	for _, lang := range pair {
		if lang == nil || (*lang != "" && !slices.Contains(trackLanguages, *lang)) {
			return false
		}
	}
	if *pair[0] == "" {
		pair[0], pair[1] = pair[1], pair[0]
	} else if *pair[0] == *pair[1] {
		*pair[1] = ""
	}
	return true
}

func (h *Handler) Preferences(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	user := middleware.UserFromContext(r.Context())
	if user == nil {
		httputil.ErrorCode(w, http.StatusUnauthorized, httputil.CodeAuthenticationRequired, "Oturum açılmamış")
		return
	}
	var row *sql.Row
	if r.Method == http.MethodPut {
		var patch *preferencesPatch
		if err := httputil.ReadJSONWithWriter(w, r, &patch); err != nil {
			httputil.BadRequest(w, r, err)
			return
		}
		if patch == nil {
			httputil.BadRequest(w, r, httputil.ErrInvalidBody)
			return
		}
		var lang *string
		if patch.UILanguage != nil && (json.Unmarshal(patch.UILanguage, &lang) != nil || lang == nil || !catalog.ValidLanguage(*lang)) {
			httputil.ErrorCode(w, http.StatusBadRequest, httputil.CodeInvalidLanguage, "Geçersiz arayüz dili")
			return
		}
		var remember *bool
		if patch.RememberTracks != nil && (json.Unmarshal(patch.RememberTracks, &remember) != nil || remember == nil) {
			httputil.BadRequest(w, r, httputil.ErrInvalidBody)
			return
		}
		playback, ok := normalizePlayback(patch.Playback)
		if !ok {
			httputil.ErrorCode(w, http.StatusBadRequest, httputil.CodeInvalidTrackLanguage, "Geçersiz ses veya altyazı dili")
			return
		}
		// Merge against the current row in SQLite so simultaneous patches
		// cannot overwrite fields omitted by the caller.
		row = h.DB.QueryRowContext(r.Context(), `
			INSERT INTO user_preferences(user_id, ui_language, remember_tracks, playback)
			VALUES (?1, ?2, coalesce(?3, 1), ?4)
			ON CONFLICT(user_id) DO UPDATE SET
				ui_language = coalesce(?2, ui_language),
				remember_tracks = coalesce(?3, remember_tracks),
				playback = json_patch(playback, excluded.playback),
				updated_at = CURRENT_TIMESTAMP
			RETURNING ui_language, remember_tracks, playback`, user.ID, lang, remember, playback)
	} else {
		row = h.DB.QueryRowContext(r.Context(), "SELECT ui_language, remember_tracks, playback FROM user_preferences WHERE user_id = ?", user.ID)
	}
	out := preferences{RememberTracks: true}
	var playback string
	err := row.Scan(&out.UILanguage, &out.RememberTracks, &playback)
	if err == nil {
		err = json.Unmarshal([]byte(playback), &out.Playback)
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		httputil.ErrorCode(w, http.StatusInternalServerError, httputil.CodeDatabaseError, "Veritabanı hatası")
		return
	}
	httputil.JSON(w, http.StatusOK, out)
}
