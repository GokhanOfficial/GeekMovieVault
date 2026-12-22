package handler

import (
	"net/http"
	"strconv"

	"geekmovievault/internal/catalog"
	"geekmovievault/internal/httputil"
	"geekmovievault/internal/middleware"
	"geekmovievault/internal/segments"
)

func (h *Handler) segmentsClient() *segments.Client {
	if h.SegmentsClient != nil {
		return h.SegmentsClient
	}
	h.segmentsOnce.Do(func() {
		var apiKey string
		if h.Config != nil {
			apiKey = h.Config.TheIntroDBAPIKey
		}
		h.builtSegmentsClient = segments.NewClient(apiKey, h.resolveIMDbID, nil)
	})
	return h.builtSegmentsClient
}

// Segments handles GET /api/media/media/{mediaID}/segments.
func (h *Handler) Segments(w http.ResponseWriter, r *http.Request) {
	if middleware.UserFromContext(r.Context()) == nil {
		httputil.ErrorCode(w, http.StatusUnauthorized, httputil.CodeAuthenticationRequired, "Oynatma bölümlerini görmek için giriş yapmalısınız")
		return
	}
	params := r.URL.Query()
	id, ok := h.parseMediaID(w, r.PathValue("mediaID"), params.Get("type"))
	if !ok {
		return
	}

	query := segments.Query{ID: id}
	if id.Type != catalog.TypeMovie {
		season, seasonErr := strconv.Atoi(params.Get("season"))
		episode, episodeErr := strconv.Atoi(params.Get("episode"))
		if seasonErr != nil || episodeErr != nil || season < 0 || episode < 1 {
			httputil.ErrorCode(w, http.StatusBadRequest, httputil.CodeInvalidEpisodeCoordinates, "season en az 0, episode en az 1 olan tam sayılar olmalıdır")
			return
		}
		query.Season, query.Episode = season, episode
	}

	httputil.JSON(w, http.StatusOK, h.segmentsClient().Fetch(r.Context(), query))
}
