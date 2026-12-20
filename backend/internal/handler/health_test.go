package handler

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestHealthzReportsOKWithADatabase is the whole point of the endpoint: a
// reachable process AND a reachable database answers 200.
func TestHealthzReportsOKWithADatabase(t *testing.T) {
	h, _ := newTestHandler(t)

	rec := httptest.NewRecorder()
	h.Healthz(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d (body %q)", rec.Code, http.StatusOK, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("Content-Type = %q, want application/json", ct)
	}
	if !strings.Contains(rec.Body.String(), `"status":"ok"`) {
		t.Errorf("body = %q, want it to report status ok", rec.Body.String())
	}
}

// TestHealthzAnswers503WhenTheDatabaseIsGoneAndLeaksNothing verifies a closed DB
// returns 503 with a fixed message that never leaks driver or path internals.
func TestHealthzAnswers503WhenTheDatabaseIsGoneAndLeaksNothing(t *testing.T) {
	h, _ := newTestHandler(t)
	if err := h.DB.Close(); err != nil {
		t.Fatalf("close db: %v", err)
	}

	rec := httptest.NewRecorder()
	h.Healthz(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusServiceUnavailable)
	}
	body := rec.Body.String()
	for _, leak := range []string{"sqlite", ".db", "/app/data", "sql.Open", "sql: ", "geekmovie"} {
		if strings.Contains(strings.ToLower(body), strings.ToLower(leak)) {
			t.Errorf("error body leaks %q: %s", leak, body)
		}
	}
}

// TestHealthzHonoursRequestCancellation proves the probe cannot outlive its
// caller: once the client is gone the context is cancelled, and the handler
// returns rather than holding a database connection open forever.
func TestHealthzHonoursRequestCancellation(t *testing.T) {
	h, _ := newTestHandler(t)

	ctx, cancel := context.WithCancel(context.Background())
	cancel() // cancelled before the request is even made

	req := httptest.NewRequest(http.MethodGet, "/healthz", nil).WithContext(ctx)
	rec := httptest.NewRecorder()
	h.Healthz(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d for an already-cancelled context", rec.Code, http.StatusServiceUnavailable)
	}
}

// TestHealthzStaysBoundedWhenSaturatedAndRecovers verifies a saturated pool fails
// within healthzTimeout (503) and immediately recovers to 200 once freed.
func TestHealthzStaysBoundedWhenSaturatedAndRecovers(t *testing.T) {
	h, _ := newTestHandler(t)

	blocked := make([]*sql.Conn, 0, 6)
	release := func() {
		for _, c := range blocked {
			_ = c.Close()
		}
		blocked = nil
	}
	defer release()
	for h.DB.Stats().OpenConnections < 6 {
		conn, err := h.DB.Conn(context.Background())
		if err != nil {
			break
		}
		blocked = append(blocked, conn)
	}
	if h.DB.Stats().OpenConnections < 6 {
		t.Skipf("could not saturate the pool (open=%d)", h.DB.Stats().OpenConnections)
	}

	rec := httptest.NewRecorder()
	start := time.Now()
	h.Healthz(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	elapsed := time.Since(start)

	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("saturated status = %d, want %d", rec.Code, http.StatusServiceUnavailable)
	}
	if limit := healthzTimeout + 2*time.Second; elapsed > limit {
		t.Errorf("took %s with a saturated pool, want < %s", elapsed, limit)
	}

	release()
	recovered := httptest.NewRecorder()
	h.Healthz(recovered, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if recovered.Code != http.StatusOK {
		t.Fatalf("status after pool drained = %d, want 200", recovered.Code)
	}
}
