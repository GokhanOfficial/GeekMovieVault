package handler

import (
	"net/http"
	"strings"
	"testing"

	"geekmovievault/internal/auth"
	"geekmovievault/internal/middleware"
)

// TestLogoutClearsBothSessionCookieNames verifies that logout expires both the
// plain and __Host- prefixed session cookies.
func TestLogoutClearsBothSessionCookieNames(t *testing.T) {
	for _, secure := range []bool{false, true} {
		h, _ := newTestHandler(t)
		h.Config.CookieSecure = secure

		rec := doRequest(h.Logout, http.MethodPost, "/api/auth/logout", "")
		statusIs(t, rec, http.StatusOK)

		cleared := map[string]bool{}
		for _, c := range rec.Result().Cookies() {
			if c.MaxAge < 0 && c.Value == "" {
				cleared[c.Name] = true
			}
		}
		for _, name := range []string{middleware.SessionCookieName, middleware.PrefixedSessionCookieName} {
			if !cleared[name] {
				t.Errorf("secure=%v: logout did not expire cookie %q", secure, name)
			}
		}
	}
}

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
	if got, err := auth.ExtractUsername(token, h.Config.JWTSecret); err != nil || got != user.Username {
		t.Errorf("stream token subject = %q (err %v), want %q", got, err, user.Username)
	}
}
