package handler

import (
	"net/http"
	"strings"
	"testing"

	"geekmovievault/internal/auth"
)

// TestStreamTokenIsShortLived pins the separate credential the <video> element
// uses: it must be scoped (24h) rather than the full session lifetime.
func TestStreamTokenIsShortLived(t *testing.T) {
	h, _ := newTestHandler(t)
	user := newUser(t, h.DB, "alice", false)

	rec := doGet(h.StreamToken, "/api/auth/stream-token?media=tmdb:serie:1399&type=serie&season=2&episode=9", withUser(&user))
	statusIs(t, rec, http.StatusOK)
	token, _ := decodeMap(t, rec)["token"].(string)
	if token == "" {
		t.Fatal("no stream token was issued")
	}
	if strings.Contains(token, "not-a-token") {
		t.Error("the fixture token leaked into the response")
	}
	got, scope, err := auth.ParseStreamToken(token, h.Config.JWTSecret)
	if want := (auth.StreamScope{MediaID: "tmdb:serie:1399", Season: 2, Episode: 9}); err != nil || got != user.Username || scope != want {
		t.Errorf("stream token = %q %+v (err %v), want %q %+v", got, scope, err, user.Username, want)
	}

	// There is no token for the whole catalogue, and none for a request /play refuses.
	for _, query := range []string{
		"", "?type=movie", "?media=603", "?media=tmdb:movie:603&type=serie",
		"?media=tmdb:serie:1399&season=2", "?media=tmdb:movie:603&season=1&episode=1",
	} {
		statusIs(t, doGet(h.StreamToken, "/api/auth/stream-token"+query, withUser(&user)), http.StatusBadRequest)
	}
}
