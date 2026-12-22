package handler

import (
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"geekmovievault/internal/catalog"
	"geekmovievault/internal/httputil"
)

// --- Small helpers ---

// parseMediaID parses a path or query id and, when a type was also supplied,
// insists the two agree.
//
// It writes the response itself on failure and returns false, because every caller
// needs the same three answers (malformed id, legacy id, type mismatch) with the
// same status codes, and repeating that block in each handler is how the messages
// drift apart.
func (h *Handler) parseMediaID(w http.ResponseWriter, rawID, rawType string) (catalog.ID, bool) {
	rawID = strings.TrimSpace(rawID)
	if rawID == "" {
		httputil.ErrorCode(w, http.StatusBadRequest, httputil.CodeInvalidMediaId, "Invalid media ID")
		return catalog.ID{}, false
	}
	if catalog.IsLegacy(rawID) {
		// A row migrated from the old integer ids. It is real data — a favourite the
		// user saved — and it has no catalogue counterpart, so the answer is a 410
		// with an explanation rather than a 400 that reads as a client bug.
		httputil.ErrorCode(w, http.StatusGone, httputil.CodeLegacyMediaUnavailable, "Bu öğe eski sağlayıcıya ait ve artık çözümlenemiyor")
		return catalog.ID{}, false
	}
	id, ok := catalog.ParseID(rawID)
	if !ok {
		httputil.ErrorCode(w, http.StatusBadRequest, httputil.CodeInvalidMediaId, "Invalid media ID")
		return catalog.ID{}, false
	}
	if strings.TrimSpace(rawType) != "" {
		t, valid := parseMediaType(rawType)
		if !valid || t == "" {
			httputil.ErrorCode(w, http.StatusBadRequest, httputil.CodeInvalidMediaType, "type değeri movie, serie veya anime olmalıdır")
			return catalog.ID{}, false
		}
		if catalog.MediaType(t) != id.Type {
			// The two disagree, and picking one would answer a question the client
			// did not ask: a series page for a film id is a client bug the status code
			// should surface, not something to paper over.
			httputil.ErrorCode(w, http.StatusBadRequest, httputil.CodeMediaTypeMismatch, "type ile medya kimliği uyuşmuyor")
			return catalog.ID{}, false
		}
	}
	return id, true
}

// Media types. These three values are the project's kinds; they map onto TMDB's
// two endpoints through catalog.MediaType.TMDBPath and nowhere else.
const (
	typeMovie = "movie"
	typeSerie = "serie"
	typeAnime = "anime"
)

// parseMediaType validates a media type. An empty value is returned as "" and is
// not an error; anything outside movie|serie|anime is rejected.
func parseMediaType(raw string) (string, bool) {
	v := strings.ToLower(strings.TrimSpace(raw))
	if v == "" {
		return "", true
	}
	if _, ok := catalog.ParseMediaType(v); !ok {
		return "", false
	}
	return v, true
}

// splitCSV splits a comma-separated query parameter into normalized keys.
func splitCSV(v string) []string {
	if strings.TrimSpace(v) == "" {
		return nil
	}
	var out []string
	for _, part := range strings.Split(v, ",") {
		part = strings.ToLower(strings.TrimSpace(part))
		if part == "" {
			continue
		}
		out = append(out, part)
	}
	return out
}

// parseIntParam reads a query parameter, logging a malformed value instead of
// silently defaulting to 0.
func parseIntParam(r *http.Request, name string, def int) int {
	raw := r.URL.Query().Get(name)
	if raw == "" {
		return def
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		slog.Debug("ignoring malformed query parameter", "param", name, "value", raw, "err", err)
		return def
	}
	return n
}

// parseFloatParam reads a query parameter, logging a malformed value instead of
// quietly returning the default.
//
// NaN and ±Inf parse successfully in Go, which is why they need their own check.
// Both are silent filter failures rather than malformed input: `min_vote=NaN` is
// dropped by the `minVote > 0` test, so the filter the caller asked for is not
// applied — while applied_filters still echoes min_vote, claiming it was — and
// `min_vote=Inf` passes that test and then matches nothing, so the caller gets a
// silent empty page. And because the value is echoed back inside applied_filters,
// NaN also makes json.Marshal fail *after* the status line has been written: a 200
// with a truncated body.
func parseFloatParam(r *http.Request, name string, def float64) float64 {
	raw := r.URL.Query().Get(name)
	if raw == "" {
		return def
	}
	f, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		slog.Debug("ignoring malformed query parameter", "param", name, "value", raw, "err", err)
		return def
	}
	if math.IsNaN(f) || math.IsInf(f, 0) {
		slog.Warn("ignoring non-finite query parameter",
			"param", name, "value", raw)
		return def
	}
	return f
}

func clampInt(v, lo, hi, def int) int {
	if v == 0 {
		return def
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// yearInt parses the four-digit year a catalogue row carries, or 0.
func yearInt(s string) int {
	if len(s) < 4 {
		return 0
	}
	n, err := strconv.Atoi(s[:4])
	if err != nil {
		return 0
	}
	return n
}

func millisOf(d time.Duration) float64 {
	return float64(d.Microseconds()) / 1000.0
}
