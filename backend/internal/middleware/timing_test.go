package middleware

import (
	"bufio"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestXProcessTimeMsIsActuallyOnTheWire is the header fix.
//
// The previous version set X-Process-Time-Ms *after* next.ServeHTTP returned.
// By then the response head is already flushed, so the Set was a silent no-op and
// the header never left the process. Every dashboard, alert and client-side
// profiler depending on it was reading nothing. The header has to be injected
// from inside WriteHeader/Write, and this test asserts the real wire value.
func TestXProcessTimeMsIsActuallyOnTheWire(t *testing.T) {
	h := Timing(time.Hour)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(20 * time.Millisecond)
		w.WriteHeader(http.StatusTeapot)
		_, _ = io.WriteString(w, "body")
	}))

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/media/home", nil))

	raw := rec.Header().Get("X-Process-Time-Ms")
	if raw == "" {
		t.Fatal("X-Process-Time-Ms is missing; the previous implementation set it after the head was flushed, which is a no-op")
	}
	ms, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		t.Fatalf("X-Process-Time-Ms = %q, not a number: %v", raw, err)
	}
	if ms < 15 {
		t.Errorf("X-Process-Time-Ms = %v, want >= ~20ms (the handler slept 20ms)", ms)
	}
	if ct := rec.Header().Get("Server-Timing"); !strings.HasPrefix(ct, "app;dur=") {
		t.Errorf("Server-Timing = %q, want app;dur=...", ct)
	}
}

// TestTimingHeadersAreInjectedOnImplicitWrite covers the paths that never call
// WriteHeader explicitly: a handler that only writes bytes, and one that writes
// nothing at all. In the second case net/http's implicit 200 must still carry the
// headers.
func TestTimingHeadersAreInjectedOnImplicitWrite(t *testing.T) {
	t.Run("write only", func(t *testing.T) {
		h := Timing(time.Hour)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, "hello")
		}))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/x", nil))
		if rec.Header().Get("X-Process-Time-Ms") == "" {
			t.Error("no X-Process-Time-Ms on an implicit-200 response")
		}
		if rec.Code != http.StatusOK {
			t.Errorf("status = %d", rec.Code)
		}
	})

	t.Run("no write at all", func(t *testing.T) {
		// Regression guard: a handler that returns without calling WriteHeader or
		// Write used to get no X-Process-Time-Ms at all, because net/http writes the
		// implicit 200 on the *original* writer after the middleware has returned.
		// 405s, empty 204s and chi's NotFound all take that path, so the slowest and
		// most interesting responses were exactly the ones without timing.
		h := Timing(time.Hour)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/x", nil))
		if rec.Header().Get("X-Process-Time-Ms") == "" {
			t.Error("no X-Process-Time-Ms on a handler that never writes")
		}
		if rec.Code != http.StatusOK {
			t.Errorf("status = %d, want 200 (the status net/http would have written itself)", rec.Code)
		}
	})

	t.Run("no write at all, over a real connection", func(t *testing.T) {
		// Same guarantee on the wire, where a header only set on the recorder would
		// not show up.
		srv := httptest.NewServer(Timing(time.Hour)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {})))
		defer srv.Close()

		resp, err := http.Get(srv.URL + "/api/media/nope")
		if err != nil {
			t.Fatalf("get: %v", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("status = %d, want 200", resp.StatusCode)
		}
		if got := resp.Header.Get("X-Process-Time-Ms"); got == "" {
			t.Error("X-Process-Time-Ms is missing on an empty response")
		}
	})
}

// TestOnlyTheFirstWriteHeaderCounts mirrors net/http semantics; a second call must
// not overwrite the status nor re-inject the timing (which would restart the
// measurement and report a meaningless number).
func TestOnlyTheFirstWriteHeaderCounts(t *testing.T) {
	h := Timing(time.Hour)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusCreated)
		time.Sleep(10 * time.Millisecond)
		w.WriteHeader(http.StatusTeapot) // must be ignored, like net/http
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/x", nil))
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201 (the first WriteHeader wins)", rec.Code)
	}
}

// TestStreamPathsGetOnlyServerTiming is the log-flood fix.
//
// A stream stays open for as long as the video plays. Reporting its wall-clock
// duration in X-Process-Time-Ms is meaningless to any client-side profiler (the
// number grows for an hour), and logging it produced one "slow_request" line per
// video segment, drowning out the real slow requests.
func TestStreamPathsGetOnlyServerTiming(t *testing.T) {
	for _, path := range []string{
		"/api/stream/proxy",
		"/api/stream/proxy/Batman%20Begins.mkv",
		"/api/stream/anything",
	} {
		t.Run(path, func(t *testing.T) {
			rec := httptest.NewRecorder()
			tw := &timingWriter{
				ResponseWriter: rec,
				start:          time.Now(),
				isStream:       isStreamRequest(path),
			}
			if !tw.isStream {
				t.Fatalf("%q was not classified as a stream", path)
			}
			tw.WriteHeader(http.StatusOK)

			if got := rec.Header().Get("X-Process-Time-Ms"); got != "" {
				t.Errorf("X-Process-Time-Ms = %q on a stream; it would grow for as long as the video plays", got)
			}
			st := rec.Header().Get("Server-Timing")
			if !strings.HasPrefix(st, "ttfb;dur=") {
				t.Errorf("Server-Timing = %q, want ttfb;dur=...", st)
			}
		})
	}

	// A normal API path must NOT be treated as a stream.
	for _, path := range []string{"/api/media/home", "/api/favorites", "/"} {
		if isStreamRequest(path) {
			t.Errorf("%q was misclassified as a stream and lost its X-Process-Time-Ms", path)
		}
	}
}

// TestStreamMatchingIsSegmentAware is the regression guard for the prefix
// over-match: isStreamRequest used to use strings.HasPrefix, so any route that
// merely *started* with "/api/stream" was silently treated as a long-lived
// stream. /api/streaming-ui and /api/stream-stats would have lost
// X-Process-Time-Ms and their slow-request log line — a bug that could only
// appear once the route was added, i.e. in production.
func TestStreamMatchingIsSegmentAware(t *testing.T) {
	for _, path := range []string{"/api/streaming-ui", "/api/stream-stats", "/api/streamx"} {
		if isStreamRequest(path) {
			t.Errorf("%q was classified as a stream and lost its X-Process-Time-Ms", path)
		}
	}
	// The real stream routes must keep their classification.
	for _, path := range []string{"/api/stream", "/api/stream/proxy", "/api/stream/proxy/Movie.mkv"} {
		if !isStreamRequest(path) {
			t.Errorf("%q was not classified as a stream; it would flood the log with a slow_request line per video request", path)
		}
	}
}

// TestSourcesStreamIsAStreamWithoutSilencingMedia is the regression guard for the
// obvious wrong edit to this file: adding "/api/media" to streamPathPrefixes, which
// would classify EVERY media route as a stream and take X-Process-Time-Ms and the
// slow-request log away from detail, home, search and browse.
//
// Both halves matter. The stream itself must be excluded (it is open for up to
// 120 s, so every view would log slow_request and carry a duration that keeps
// growing while the client reads), and its siblings must not be.
func TestSourcesStreamIsAStreamWithoutSilencingMedia(t *testing.T) {
	streams := []string{
		"/api/media/media/tmdb:movie:603/sources/stream",
		"/api/media/media/tmdb:serie:1396/sources/stream",
	}
	for _, path := range streams {
		if !isStreamRequest(path) {
			t.Errorf("%q was not classified as a stream; every detail view would log slow_request and "+
				"carry an X-Process-Time-Ms that grows for the length of the scan", path)
		}
	}

	// The JSON source route is the rollback path and answers in one body: it must
	// keep its timing.
	siblings := []string{
		"/api/media/media/tmdb:movie:603/sources",
		"/api/media/media/tmdb:movie:603",
		"/api/media/home",
		"/api/media/search",
		"/api/media/browse",
		"/api/media/genres",
		// Near-misses: a suffix that merely ends in "stream", and a segment count
		// that does not match the live route.
		"/api/media/media/x/sources/streamy",
		"/api/media/media/x/sources/stream/extra",
		"/api/media/x/sources/stream",
	}
	for _, path := range siblings {
		if isStreamRequest(path) {
			t.Errorf("%q was misclassified as a stream and lost its X-Process-Time-Ms and slow-request log", path)
		}
	}
}

// TestTimingPreservesFlusherAndUnwrap keeps streaming handlers working.
//
// proxy.Streamer relies on http.Flusher to push segments, and
// http.ResponseController reaches the underlying writer through Unwrap. Wrapping
// the ResponseWriter without forwarding those methods silently degrades every
// stream to buffered delivery (or panics inside ResponseController).
func TestTimingPreservesFlusherAndUnwrap(t *testing.T) {
	rec := httptest.NewRecorder()
	h := Timing(time.Hour)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := w.(http.Flusher); !ok {
			t.Error("the wrapped writer is not an http.Flusher; buffered stream delivery")
		}
		rc := http.NewResponseController(w)
		if err := rc.Flush(); err != nil {
			t.Errorf("ResponseController.Flush() = %v, want nil", err)
		}
		unwrapper, ok := w.(interface{ Unwrap() http.ResponseWriter })
		if !ok {
			t.Fatal("the wrapped writer has no Unwrap method")
		}
		if unwrapper.Unwrap() != http.ResponseWriter(rec) {
			t.Error("Unwrap did not return the original writer")
		}
	}))
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/stream/proxy", nil))
}

// TestFlushIsForwardedToTheUnderlyingFlusher is the concrete streaming check: a
// chunk written and flushed must be visible in the wire-level response, which is
// what a <video> element needs to start playing before the transfer completes.
func TestFlushIsForwardedToTheUnderlyingFlusher(t *testing.T) {
	rec := httptest.NewRecorder()
	tw := &timingWriter{ResponseWriter: rec, start: time.Now()}
	tw.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(tw, "first-chunk")
	tw.Flush()
	_, _ = io.WriteString(tw, "second-chunk")

	if !rec.Flushed {
		t.Error("Flush() did not reach the recorder")
	}
	if got := rec.Body.String(); got != "first-chunksecond-chunk" {
		t.Errorf("body = %q", got)
	}
}

// TestStatusAndByteCountAreTrackedForSlowRequestLogging keeps the operator signal
// useful: a slow request has to be logged with the status it actually returned and
// the number of bytes it actually sent.
func TestStatusAndByteCountAreTrackedForSlowRequestLogging(t *testing.T) {
	tw := &timingWriter{ResponseWriter: httptest.NewRecorder(), start: time.Now()}
	if got := tw.statusCode(); got != http.StatusOK {
		t.Errorf("implicit status = %d, want 200 (net/http's own default)", got)
	}

	tw.WriteHeader(http.StatusNotFound)
	_, _ = tw.Write([]byte("12345"))
	if got := tw.statusCode(); got != http.StatusNotFound {
		t.Errorf("status = %d, want 404", got)
	}
	if tw.bytes != 5 {
		t.Errorf("bytes = %d, want 5", tw.bytes)
	}
}

// TestTimingIsSafeWithoutAThreshold keeps the zero-value configuration usable
// (the middleware must never divide by zero or skip the header injection).
func TestTimingIsSafeWithoutAThreshold(t *testing.T) {
	h := Timing(0)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/x", nil))
	if rec.Header().Get("X-Process-Time-Ms") == "" {
		t.Error("no X-Process-Time-Ms with a zero threshold")
	}
}

// TestTimingWorksOverARealConnection is the end-to-end version of the header
// test: it goes through a real net/http server, so it cannot be satisfied by a
// header that only exists on a ResponseRecorder.
func TestTimingWorksOverARealConnection(t *testing.T) {
	srv := httptest.NewServer(Timing(time.Hour)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"ok":true}`)
	})))
	defer srv.Close()

	conn, err := net.Dial("tcp", strings.TrimPrefix(srv.URL, "http://"))
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()
	if _, err := io.WriteString(conn, "GET /api/media/home HTTP/1.1\r\nHost: x\r\nConnection: close\r\n\r\n"); err != nil {
		t.Fatalf("write request: %v", err)
	}

	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatalf("read response: %v", err)
	}
	defer resp.Body.Close()
	if got := resp.Header.Get("X-Process-Time-Ms"); got == "" {
		t.Fatal("X-Process-Time-Ms did not reach a real client")
	}
	if _, err := strconv.ParseFloat(resp.Header.Get("X-Process-Time-Ms"), 64); err != nil {
		t.Fatalf("X-Process-Time-Ms is not numeric: %v", err)
	}
}
