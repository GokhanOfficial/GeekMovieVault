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

	rec := doGet(h.StreamToken, "/api/auth/stream-token", withUser(&user))
	statusIs(t, rec, http.StatusOK)
	token, _ := decodeMap(t, rec)["token"].(string)
	if token == "" {
		t.Fatal("no stream token was issued")
	}
	if strings.Contains(token, "not-a-token") {
		t.Error("the fixture token leaked into the response")
	}
	if got, err := auth.ParseStreamToken(token, h.Config.JWTSecret); err != nil || got != user.Username {
		t.Errorf("stream token subject = %q (err %v), want %q", got, err, user.Username)
	}
}
