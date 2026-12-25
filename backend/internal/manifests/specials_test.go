package manifests

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"geekmovievault/internal/config"
)

// A special is asked for as season 0; the bare id would answer for the whole show.
func TestSubtitlesOfASpecialNameTheEpisode(t *testing.T) {
	asked := make(chan string, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked <- r.URL.Path
		_, _ = w.Write([]byte(`{"subtitles":[]}`))
	}))
	defer srv.Close()

	NewSubtitleClient(&config.Config{ManifestHosts: "127.0.0.1"}).FetchProgress(context.Background(),
		[]Entry{{ID: "1", URL: srv.URL + "/addon/manifest.json", Enabled: true, HasSubtitles: true}},
		SubtitleQuery{MediaType: "serie", IMDbID: "tt0000001", Season: 0, Episode: 3}, 0, nil)

	select {
	case path := <-asked:
		if want := "/addon/subtitles/series/tt0000001:0:3.json"; path != want {
			t.Errorf("asked for %s, want %s", path, want)
		}
	default:
		t.Error("the addon was not asked")
	}
}
