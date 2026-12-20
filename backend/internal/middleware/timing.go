// Package middleware provides HTTP middleware for the application.
package middleware

import (
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// streamPathPrefixes lists the route prefixes whose responses stay open for
// minutes (video segments, downloads).
//
// Streams must be excluded from the slow-request log and from
// X-Process-Time-Ms: the wall-clock duration of a stream is the length of the
// video, not the cost of producing a response, so logging them flooded the log
// with one "slow_request" line per video request.
var streamPathPrefixes = []string{"/api/stream"}

// isSourcesStreamPath reports whether the path is the progressive source stream,
// /api/media/media/{mediaID}/sources/stream.
//
// It needs its own predicate, and it must NOT be expressed by adding "/api/media"
// to streamPathPrefixes. That is the obvious wrong edit and it would silence timing
// for EVERY media route — detail, home, search, browse — because they all share the
// prefix. The stream is one route under it.
//
// What goes wrong without this: the route holds its response open for up to 120 s,
// so every detail view would log a slow_request line and every response would carry
// an X-Process-Time-Ms that keeps growing while the client reads. The ttfb metric is
// the honest number here, exactly as for a video stream.
func isSourcesStreamPath(path string) bool {
	const marker = "/sources/stream"
	if !strings.HasSuffix(path, marker) {
		return false
	}
	// A segment bound, matching isStreamRequest's reasoning: "/api/media/media/x/sources/streamy"
	// must not qualify, and the doubled `media` segment is the live route (see
	// router.go), so the prefix is checked as well. Six slashes is
	// /api / media / media / {id} / sources / stream — the count is what rejects
	// /api/media/{id}/sources/stream, a shape no client calls.
	return strings.HasPrefix(path, "/api/media/") && strings.Count(path, "/") == 6
}

// Timing logs slow requests and emits the X-Process-Time-Ms / Server-Timing
// headers.
//
// The header is injected from inside WriteHeader/Write — i.e. immediately before
// net/http flushes the response head — because that is the last moment at which
// a header can still be set. The previous version called w.Header().Set after
// next.ServeHTTP returned, which is a silent no-op: the header map is already on
// the wire by then. (proxy/streamer.go documented the opposite, which is why the
// assumption was never caught.) Handlers that commit nothing at all are covered
// by the same rule, see the tail of this function.
func Timing(threshold time.Duration) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			isStream := isStreamRequest(r.URL.Path)

			tw := &timingWriter{
				ResponseWriter: w,
				start:          time.Now(),
				isStream:       isStream,
			}
			next.ServeHTTP(tw, r)

			// A handler that returns without writing anything (a 405, an empty
			// 204, a chi NotFound) leaves net/http to emit the implicit 200 on the
			// *original* writer, after this middleware is gone. The headers would
			// then be missing from exactly those responses, so every dashboard
			// tracking X-Process-Time-Ms silently lost the slow ones. Commit the
			// response here instead: WriteHeader(200) is what net/http would have
			// written, and the status stays 200 in statusCode() as before.
			if !tw.wroteHeader {
				tw.WriteHeader(http.StatusOK)
			}

			elapsed := time.Since(tw.start)

			// Slow-request logging deliberately uses the *total* handler
			// duration and is skipped for streams.
			if !isStream && threshold >= 0 && elapsed >= threshold {
				slog.Warn("slow_request",
					"method", r.Method,
					"path", r.URL.Path,
					"status", tw.statusCode(),
					"duration_ms", millis(elapsed),
					"bytes", tw.bytes,
				)
			}
		})
	}
}

// isStreamRequest reports whether the path serves a long-lived stream.
//
// Matching is on a path *segment* boundary, not a raw string prefix. A plain
// strings.HasPrefix("/api/stream") also swallows any future sibling whose name
// merely starts with "stream" — /api/stream-stats, /api/streaming-ui — and those
// would lose X-Process-Time-Ms and their slow-request log line, a bug that only
// appears once someone adds the route, i.e. in production.
func isStreamRequest(path string) bool {
	for _, p := range streamPathPrefixes {
		if path == p || strings.HasPrefix(path, p+"/") {
			return true
		}
	}
	return isSourcesStreamPath(path)
}

func millis(d time.Duration) float64 {
	return float64(d.Microseconds()) / 1000.0
}

// timingWriter records the status code, byte count and, crucially, injects the
// timing headers at the exact moment the response is committed.
type timingWriter struct {
	http.ResponseWriter
	start    time.Time
	isStream bool

	status      int
	wroteHeader bool
	bytes       int64
}

func (w *timingWriter) WriteHeader(code int) {
	if w.wroteHeader {
		// Mirror net/http: only the first WriteHeader counts.
		w.ResponseWriter.WriteHeader(code)
		return
	}
	w.status = code
	w.wroteHeader = true
	w.injectTimingHeaders()
	w.ResponseWriter.WriteHeader(code)
}

func (w *timingWriter) Write(p []byte) (int, error) {
	if !w.wroteHeader {
		w.status = http.StatusOK
		w.wroteHeader = true
		w.injectTimingHeaders()
	}
	n, err := w.ResponseWriter.Write(p)
	w.bytes += int64(n)
	return n, err
}

// injectTimingHeaders must only be called once, right before the head is
// flushed. It measures the time-to-first-byte, which is the honest number for
// every response: for a JSON API it is the whole handler cost, and for a stream
// it is the time until the first chunk is available.
func (w *timingWriter) injectTimingHeaders() {
	ttfb := time.Since(w.start)
	h := w.ResponseWriter.Header()
	if w.isStream {
		// Streams get only the cheap time-to-first-byte metric: X-Process-Time-Ms
		// would otherwise report a number that grows for as long as the video
		// plays and would be meaningless to any client-side profiler.
		h.Set("Server-Timing", fmt.Sprintf("ttfb;dur=%.1f", millis(ttfb)))
		return
	}
	h.Set("X-Process-Time-Ms", strconv.FormatFloat(millis(ttfb), 'f', 1, 64))
	h.Set("Server-Timing", fmt.Sprintf("app;dur=%.1f", millis(ttfb)))
}

func (w *timingWriter) statusCode() int {
	if w.status == 0 {
		return http.StatusOK
	}
	return w.status
}

// Flush forwards to the wrapped writer when it supports flushing, so wrapping
// does not break any handler that relies on http.Flusher.
func (w *timingWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Unwrap lets http.ResponseController reach the original writer.
func (w *timingWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}
