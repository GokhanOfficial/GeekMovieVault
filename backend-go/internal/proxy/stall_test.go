package proxy

import (
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"geekmovievault/internal/config"
)

// stalledUpstream sends a first chunk, flushes it, and then goes silent without
// closing the connection — the "provider stopped delivering" case, where the copy
// loop is parked in Read and nothing ever wakes it.
func stalledUpstream(t *testing.T, firstChunk string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, firstChunk)
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		<-r.Context().Done()
	}))
	t.Cleanup(srv.Close)
	return srv
}

// TestStalledUpstreamDoesNotHoldTheSemaphoreSlot is the capacity guard.
//
// The slot is held for the whole copy and nothing bounded the copy, so an upstream
// that stopped mid-transfer kept the slot — plus the upstream connection and the
// 256 KB buffer — for as long as it liked. Once the slots are gone, every other
// viewer gets a 503.
func TestStalledUpstreamDoesNotHoldTheSemaphoreSlot(t *testing.T) {
	upstream := stalledUpstream(t, "FIRST-CHUNK")

	s := newTestStreamer(t, func(c *config.Config) {
		c.ProxyMaxConcurrentStreams = 1
		c.ProxyChunkSize = 1024
	})
	s.stallTimeout = 250 * time.Millisecond

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = s.ProxyStream(w, r, upstream.URL+"/movie.mkv", StreamOptions{Filename: "m.mkv"})
	}))
	defer srv.Close()

	resp, err := http.Get(srv.URL + "/api/stream/proxy")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	defer resp.Body.Close()

	// Read until the transfer dies. Without the watchdog this read never returns:
	// the upstream holds the connection open and never sends another byte.
	readDone := make(chan error, 1)
	go func() {
		_, err := io.Copy(io.Discard, resp.Body)
		readDone <- err
	}()
	select {
	case err := <-readDone:
		t.Logf("transfer ended with: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("the stalled transfer is still running; the stream slot is still held")
	}

	deadline := time.Now().Add(5 * time.Second)
	for s.ActiveSessions.Load() != 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if got := s.ActiveSessions.Load(); got != 0 {
		t.Fatalf("ActiveSessions = %d after the transfer was killed; the slot leaked", got)
	}

	// A healthy second stream must still be served, so the kill did not take the
	// semaphore with it.
	healthy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "payload")
	}))
	defer healthy.Close()

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/stream/proxy", nil)
	if err := s.ProxyStream(rec, req, healthy.URL+"/ok.mkv", StreamOptions{Filename: "ok.mkv"}); err != nil {
		t.Fatalf("second stream: %v", err)
	}
	if rec.Code != http.StatusOK || rec.Body.String() != "payload" {
		t.Errorf("second stream: status %d body %q, want 200/payload", rec.Code, rec.Body.String())
	}
}

// TestSlowReaderDoesNotHoldTheSemaphoreSlot is the reported reproduction.
//
// `curl --limit-rate 1` reads about a byte per second. The proxy still has a whole
// transfer to push, so its writes fill the socket and then park in Write: the copy
// loop stops reading *and* stops writing, i.e. it makes no progress at all, and the
// slot stays taken for hours. 64 such clients take every slot and every later
// request gets a 503.
//
// This is also the case a read-only watchdog cannot see: the upstream is healthy and
// has bytes to give, the copy is simply parked on the *write* side.
func TestSlowReaderDoesNotHoldTheSemaphoreSlot(t *testing.T) {
	// A payload far larger than any socket buffer, delivered fast, so the only
	// thing that can stop the transfer is the viewer.
	payload := strings.Repeat("v", 8<<20)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, payload)
	}))
	defer upstream.Close()

	s := newTestStreamer(t, func(c *config.Config) {
		c.ProxyMaxConcurrentStreams = 1
		c.ProxyChunkSize = 1024
	})
	s.stallTimeout = 300 * time.Millisecond

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = s.ProxyStream(w, r, upstream.URL+"/movie.mkv", StreamOptions{Filename: "m.mkv"})
	}))
	defer srv.Close()

	resp, err := http.Get(srv.URL + "/api/stream/proxy")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	buf := make([]byte, 16)
	if _, err := io.ReadFull(resp.Body, buf); err != nil {
		resp.Body.Close()
		t.Fatalf("first bytes: %v", err)
	}
	// From here on: no more reads until the transfer is over. That is what
	// --limit-rate 1 looks like once its socket buffer has drained.

	started := time.Now()
	deadline := time.Now().Add(20 * time.Second)
	for s.ActiveSessions.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if s.ActiveSessions.Load() == 0 {
		resp.Body.Close()
		t.Fatal("the stream never started")
	}
	for s.ActiveSessions.Load() != 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	elapsed := time.Since(started)
	resp.Body.Close()

	if s.ActiveSessions.Load() != 0 {
		t.Fatalf("ActiveSessions = %d after %v: a client that stopped reading still owns the slot "+
			"(%d bytes were never read)", s.ActiveSessions.Load(), elapsed, len(payload))
	}
	if elapsed > 15*time.Second {
		t.Errorf("the slot was held for %v, want the stall window plus slack", elapsed)
	}

	// The slot is usable again.
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/stream/proxy", nil)
	if err := s.ProxyStream(rec, req, upstream.URL+"/next.mkv", StreamOptions{Filename: "next.mkv"}); err != nil {
		t.Fatalf("stream after the slow reader: %v", err)
	}
	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want 200", rec.Code)
	}
}

// TestStallGuardDoesNotKillAHealthySlowStream is the false-positive guard.
//
// A transfer that keeps moving — even at a few hundred kB/s, even with a gap
// between chunks — is a transfer in progress. If this one gets cut, the watchdog
// is measuring the wrong thing.
func TestStallGuardDoesNotKillAHealthySlowStream(t *testing.T) {
	const chunk = "0123456789abcdef"
	const chunks = 200
	want := strings.Repeat(chunk, chunks)

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for i := 0; i < chunks; i++ {
			if _, err := io.WriteString(w, chunk); err != nil {
				return
			}
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			time.Sleep(5 * time.Millisecond)
		}
	}))
	defer upstream.Close()

	s := newTestStreamer(t, nil)
	// Comfortably above the 5ms inter-chunk gap, far below the production window.
	s.stallTimeout = 2 * time.Second

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = s.ProxyStream(w, r, upstream.URL+"/movie.mkv", StreamOptions{Filename: "m.mkv"})
	}))
	defer srv.Close()

	resp, err := http.Get(srv.URL + "/api/stream/proxy")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	defer resp.Body.Close()

	got, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if string(got) != want {
		t.Errorf("body = %d bytes, want %d: a healthy slow transfer was cut short", len(got), len(want))
	}
}

// TestStallErrorNamesTheStall keeps the log diagnosable: a bare "read on closed
// response body" says nothing about why the connection died, and it would be
// filed against the wrong party.
func TestStallErrorNamesTheStall(t *testing.T) {
	inner := errors.New("http: read on closed response body")
	e := &stallError{timeout: 30 * time.Second, written: 4096, err: inner}

	msg := e.Error()
	for _, want := range []string{"30s", "4096", "read on closed response body"} {
		if !strings.Contains(msg, want) {
			t.Errorf("Error() = %q, want it to mention %q", msg, want)
		}
	}
	if !errors.Is(e, inner) {
		t.Error("Unwrap does not expose the underlying error, so the disconnect classifier cannot see it")
	}
	// A stalled *client* must still be classified as a client problem, or every
	// viewer closing a tab would fill the error log.
	clientErr := &stallError{timeout: time.Second, written: 1, err: &net.OpError{Op: "write", Err: syscall.EPIPE}}
	if !isClientDisconnect(clientErr) {
		t.Error("a write-side stall is not classified as a client disconnect")
	}
	// A stalled upstream must reach the error log.
	if isClientDisconnect(&stallError{timeout: time.Second, written: 1, err: inner}) {
		t.Error("a read-side stall is classified as a client disconnect; a provider fault would be hidden")
	}
}

// TestCopyStreamJoinsItsWatchdog is the no-leak guard: a goroutine per stream that
// outlives the stream would be an unbounded leak on the busiest endpoint.
func TestCopyStreamJoinsItsWatchdog(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, strings.Repeat("a", 4096))
	}))
	defer upstream.Close()

	s := newTestStreamer(t, nil)
	s.stallTimeout = time.Second

	before := runtime.NumGoroutine()
	for i := 0; i < 25; i++ {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/stream/proxy", nil)
		if err := s.ProxyStream(rec, req, upstream.URL+"/m.mkv", StreamOptions{Filename: "m.mkv"}); err != nil {
			t.Fatalf("stream %d: %v", i, err)
		}
	}
	deadline := time.Now().Add(5 * time.Second)
	for runtime.NumGoroutine() > before && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if after := runtime.NumGoroutine(); after > before {
		t.Errorf("goroutines = %d after 25 streams, want <= %d; the stall watchdog is not joined", after, before)
	}
}
