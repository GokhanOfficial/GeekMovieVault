// Package kratostest is a stand-in for the Kratos public API in tests.
package kratostest

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

// CookieName is the session cookie Kratos sets by default.
const CookieName = "ory_kratos_session"

// Session is what the fake answers for one cookie value.
type Session struct {
	IdentityID string
	Email      string
	Unverified bool
	Username   string
	Name       string
	Metadata   map[string]any
	Inactive   bool // answers 200 with active: false
	NeedsAAL2  bool // answers 403 session_aal2_required
	ExpiresAt  time.Time
}

// Server is a fake Kratos. The zero number of sessions means every cookie is 401.
type Server struct {
	URL string

	mu       sync.Mutex
	sessions map[string]Session
	calls    int
	status   int
}

// New starts a fake that is closed with the test.
func New(t testing.TB) *Server {
	t.Helper()
	s := &Server{sessions: make(map[string]Session)}
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	s.URL = srv.URL
	return s
}

// Set makes token a valid session cookie value.
func (s *Server) Set(token string, session Session) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sessions[token] = session
}

// Remove ends the session, as a Kratos logout does.
func (s *Server) Remove(token string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.sessions, token)
}

// FailWith makes every whoami call answer with status; 0 restores normal answers.
func (s *Server) FailWith(status int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.status = status
}

// Calls counts the whoami requests received so far.
func (s *Server) Calls() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls
}

// AddCookie signs the request in with token.
func AddCookie(r *http.Request, token string) {
	r.AddCookie(&http.Cookie{Name: CookieName, Value: token})
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet || r.URL.Path != "/sessions/whoami" {
		http.NotFound(w, r)
		return
	}
	token := ""
	if cookie, err := r.Cookie(CookieName); err == nil {
		token = cookie.Value
	}
	s.mu.Lock()
	s.calls++
	session, ok := s.sessions[token]
	status := s.status
	s.mu.Unlock()

	w.Header().Set("Content-Type", "application/json")
	reply := func(status int, body any) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(body)
	}
	switch {
	case status != 0:
		reply(status, map[string]any{"error": map[string]any{"code": status}})
	case !ok:
		reply(http.StatusUnauthorized, map[string]any{"error": map[string]any{"id": "session_inactive"}})
	case session.NeedsAAL2:
		reply(http.StatusForbidden, map[string]any{"error": map[string]any{"id": "session_aal2_required"}})
	default:
		expires := session.ExpiresAt
		if expires.IsZero() {
			expires = time.Now().Add(time.Hour)
		}
		reply(http.StatusOK, map[string]any{
			"id":         "session-" + token,
			"active":     !session.Inactive,
			"expires_at": expires.UTC().Format(time.RFC3339Nano),
			"identity": map[string]any{
				"id":              session.IdentityID,
				"state":           "active",
				"traits":          map[string]any{"email": session.Email, "username": session.Username, "name": session.Name},
				"metadata_public": session.Metadata,
				"verifiable_addresses": []map[string]any{
					{"value": session.Email, "verified": !session.Unverified, "via": "email"},
				},
			},
		})
	}
}
