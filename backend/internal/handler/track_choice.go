package handler

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"geekmovievault/internal/catalog"
	"geekmovievault/internal/httputil"
	"geekmovievault/internal/middleware"
)

type trackChoice struct {
	Audio *struct {
		Lang string `json:"lang"`
		Name string `json:"name"`
	} `json:"audio,omitempty"`
	Subtitle *struct {
		Kind    string `json:"kind"`
		Lang    string `json:"lang"`
		Name    string `json:"name"`
		Release string `json:"release"`
		Source  string `json:"source"`
	} `json:"subtitle,omitempty"`
}

func limitRunes(s string, n int) string {
	for i := range s {
		if n == 0 {
			return s[:i]
		}
		n--
	}
	return s
}

func (c *trackChoice) normalize() bool {
	if a := c.Audio; a != nil {
		a.Lang = limitRunes(a.Lang, 32)
		a.Name = limitRunes(a.Name, 255)
	}
	if s := c.Subtitle; s != nil {
		if s.Kind != "off" && s.Kind != "embedded" && s.Kind != "external" {
			return false
		}
		s.Lang = limitRunes(s.Lang, 32)
		s.Name = limitRunes(s.Name, 255)
		s.Release = limitRunes(s.Release, 255)
		s.Source = limitRunes(s.Source, 64)
	}
	return c.Audio != nil || c.Subtitle != nil
}

// Check the switch in the same statement as the read or write. A missing
// preference row means remembering is enabled.
const rememberTracksSQL = `NOT EXISTS (
	SELECT 1 FROM user_preferences WHERE user_id = ?1 AND remember_tracks = 0
)`

func (h *Handler) TrackChoice(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	user := middleware.UserFromContext(r.Context())
	id, ok := h.parseMediaID(w, r.PathValue("mediaID"), "")
	if !ok {
		return
	}
	if id.Type == catalog.TypeAnime {
		id.Type = catalog.TypeSerie
	}
	var row *sql.Row
	if r.Method == http.MethodPut {
		var choice trackChoice
		if err := httputil.ReadJSONWithWriter(w, r, &choice); err != nil {
			httputil.BadRequest(w, r, err)
			return
		}
		if !choice.normalize() {
			httputil.ErrorCode(w, http.StatusBadRequest, httputil.CodeInvalidTrackChoice, "Geçersiz ses veya altyazı seçimi")
			return
		}
		data, err := json.Marshal(choice)
		if err != nil {
			httputil.ErrorCode(w, http.StatusInternalServerError, httputil.CodeDatabaseError, "Veritabanı hatası")
			return
		}
		row = h.DB.QueryRowContext(r.Context(), `
			INSERT INTO track_choices (user_id, media_id, choice, updated_ns)
			SELECT ?1, ?2, ?3, ?4 WHERE `+rememberTracksSQL+`
			ON CONFLICT(user_id, media_id) DO UPDATE SET
				choice = json_patch(choice, excluded.choice), updated_ns = excluded.updated_ns
			RETURNING choice`, user.ID, id.String(), string(data), time.Now().UnixNano())
	} else {
		row = h.DB.QueryRowContext(r.Context(), `
			SELECT choice FROM track_choices WHERE user_id = ?1 AND media_id = ?2 AND `+rememberTracksSQL, user.ID, id.String())
	}
	var data []byte
	if err := row.Scan(&data); err != nil && !errors.Is(err, sql.ErrNoRows) {
		httputil.ErrorCode(w, http.StatusInternalServerError, httputil.CodeDatabaseError, "Veritabanı hatası")
		return
	}
	httputil.JSON(w, http.StatusOK, map[string]json.RawMessage{"choice": data})
}

func (h *Handler) ClearTrackChoices(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserFromContext(r.Context())
	if _, err := h.DB.ExecContext(r.Context(), "DELETE FROM track_choices WHERE user_id = ?", user.ID); err != nil {
		httputil.ErrorCode(w, http.StatusInternalServerError, httputil.CodeDatabaseError, "Veritabanı hatası")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
