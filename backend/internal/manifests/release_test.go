package manifests

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestFullSubtitleRelease(t *testing.T) {
	name := strings.Repeat("Film.", 25) + "tr"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"subtitles": []map[string]string{{"id": "track-1", "lang": "tur", "label": "[provider-a] ✓ Free | " + name, "url": "https://media.example.test/sub.vtt"}}})
	}))
	defer srv.Close()
	client := SubtitleClient{http: srv.Client(), urlOK: func(string) error { return nil }}
	tracks := client.fetchOne(t.Context(), srv.URL, "provider-a", "movie", "1")
	if len(tracks) != 1 || tracks[0].Release != name || tracks[0].SrcLang != "tr" || !strings.HasSuffix(tracks[0].Label, "...") {
		t.Fatal(tracks)
	}
	if subtitleRelease("", "", "track-1") != "" || subtitleRelease("", strings.Repeat("ş", 260), "") != strings.Repeat("ş", 255) {
		t.Fatal("invalid release fallback or cap")
	}
}
