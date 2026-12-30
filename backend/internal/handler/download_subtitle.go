package handler

import (
	"fmt"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"geekmovievault/internal/catalog"
	"geekmovievault/internal/httputil"
	"geekmovievault/internal/remux"
)

type downloadSubtitleKey struct {
	userID          int
	mediaID         catalog.ID
	season, episode int
	trackID         string
}
type downloadSubtitleInfo struct{ language, title string }

func writeDownloadSubtitleError(w http.ResponseWriter) {
	httputil.ErrorCode(w, http.StatusUnprocessableEntity, httputil.CodeDownloadSubtitleFailed, "Seçilen altyazı indirilemedi")
}

func (h *Handler) downloadSubtitle(r *http.Request, userID int, target playTarget) (*remux.HLSSubtitleInput, []byte) {
	q := r.URL.Query()
	key := downloadSubtitleKey{userID, target.id, target.title.season, target.title.episode, q.Get("subtitle")}
	info, ok := h.downloadSubtitles.Get(key)
	if !ok {
		return nil, nil
	}
	offset := 0
	if value := q.Get("subtitleOffset"); value != "" {
		seconds, err := strconv.ParseFloat(value, 64)
		if err != nil || math.IsNaN(seconds) || math.Abs(seconds) > 10 {
			return nil, nil
		}
		offset = int(math.Round(seconds * 1000))
	}
	vtt, err := h.subtitleBody(r.Context(), key.trackID)
	if err != nil || len(vtt) == 0 {
		return nil, nil
	}
	if offset != 0 {
		vtt = shiftSubtitleCues(vtt, offset)
	}
	return &remux.HLSSubtitleInput{Language: info.language, Title: info.title}, vtt
}

// WebVTT permits MM:SS.mmm and HH:MM:SS.mmm. Keep cue settings and
// text untouched. Positive offsets delay playback, as in ArtPlayer.
var cueTiming = regexp.MustCompile(`(?m)^[ \t]*((?:[0-9]{1,6}:)?[0-5]?[0-9]:[0-5][0-9]\.[0-9]{3})[ \t]*-->[ \t]*((?:[0-9]{1,6}:)?[0-5]?[0-9]:[0-5][0-9]\.[0-9]{3})`)

func shiftSubtitleCues(vtt []byte, offset int) []byte {
	shift := func(stamp string) string {
		parts := strings.Split(stamp[:len(stamp)-4], ":")
		sec := 0
		for _, part := range parts {
			n, _ := strconv.Atoi(part)
			sec = sec*60 + n
		}
		ms, _ := strconv.Atoi(stamp[len(stamp)-3:])
		total := max(0, sec*1000+ms+offset)
		return fmt.Sprintf("%02d:%02d:%02d.%03d", total/3600000, total/60000%60, total/1000%60, total%1000)
	}
	return cueTiming.ReplaceAllFunc(vtt, func(line []byte) []byte {
		times := cueTiming.FindSubmatch(line)
		return []byte(shift(string(times[1])) + " --> " + shift(string(times[2])))
	})
}
