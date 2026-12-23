package proxy

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"geekmovievault/internal/config"
)

func testConfig() *config.Config {
	return &config.Config{
		ProxyChunkSize:            1024,
		ProxyMaxConns:             10,
		ProxyMaxConcurrentStreams: 2,
		ProxyIdleTimeout:          time.Second,
		ProxyRetryCount:           0,
		ProxyRetryDelay:           time.Millisecond,
	}
}

func newTestStreamer(t *testing.T, mutate func(*config.Config)) *Streamer {
	t.Helper()
	cfg := testConfig()
	if mutate != nil {
		mutate(cfg)
	}
	s := NewStreamer(cfg, nil)
	// The fixtures listen on loopback, which the production dialer refuses.
	s.client.Transport.(*http.Transport).DialContext = (&net.Dialer{}).DialContext
	return s
}

// --- DetectContentType ---

// TestDetectContentTypeOnlyLooksAtTheFinalPathSegment is the extension fix.
//
// The old implementation substring-matched the *whole* URL for ".mkv" and
// friends, so a query string or a directory name that merely mentioned an
// extension decided the type: "/video.mp4?next=x.mkv" and "/.mkv-dir/real.mp4"
// were both reported as Matroska and the client saved the wrong file extension
// (or could not play it at all).
func TestDetectContentTypeOnlyLooksAtTheFinalPathSegment(t *testing.T) {
	tests := map[string]string{
		"https://cdn.example/video.mkv":                  "video/x-matroska",
		"https://cdn.example/VIDEO.MKV":                  "video/x-matroska",
		"https://cdn.example/video.mp4":                  "video/mp4",
		"https://cdn.example/stream.m3u8":                "application/vnd.apple.mpegurl",
		"https://cdn.example/manifest.mpd":               "application/dash+xml",
		"https://cdn.example/clip.webm":                  "video/webm",
		"https://cdn.example/video.mp4?next=x.mkv":       "video/mp4",
		"https://cdn.example/.mkv-dir/real.mp4":          "video/mp4",
		"https://cdn.example/movie.mkv/part2.mp4":        "video/mp4",
		"https://cdn.example/video":                      "video/mp4",
		"https://cdn.example/":                           "video/mp4",
		"/relative/path/movie.mkv?token=abc":             "video/x-matroska",
		"https://cdn.example/hls/index.m3u8?sig=xyz.mkv": "application/vnd.apple.mpegurl",
		"https://cdn.example/ümlaut.mp4":                 "video/mp4",
	}
	for in, want := range tests {
		if got := DetectContentType(in); got != want {
			t.Errorf("DetectContentType(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestDetectExtensionMatchesTheContentType keeps the download filename in sync
// with the declared type; a mismatch produces a file the player refuses.
func TestDetectExtensionMatchesTheContentType(t *testing.T) {
	for ct, ext := range map[string]string{
		"video/x-matroska":              ".mkv",
		"application/dash+xml":          ".mpd",
		"application/vnd.apple.mpegurl": ".m3u8",
		"video/webm":                    ".webm",
		"video/mp4":                     ".mp4",
		"text/html":                     ".mp4", // unknown types fall back to mp4
		"":                              ".mp4",
	} {
		if got := DetectExtension(ct); got != ext {
			t.Errorf("DetectExtension(%q) = %q, want %q", ct, got, ext)
		}
	}
	// Round trip: the extension must map back to a type DetectContentType agrees
	// with for a simple URL.
	for ct, u := range map[string]string{
		"video/x-matroska":              "https://x/y.mkv",
		"application/dash+xml":          "https://x/y.mpd",
		"application/vnd.apple.mpegurl": "https://x/y.m3u8",
		"video/webm":                    "https://x/y.webm",
	} {
		if got := DetectExtension(DetectContentType(u)); got != DetectExtension(ct) {
			t.Errorf("round trip for %q: %q", u, got)
		}
	}
}

// TestDetectContentTypeSurvivesAnUnparsableURL keeps the fallback path working:
// a URL that url.Parse rejects must not produce an empty extension silently.
func TestDetectContentTypeSurvivesAnUnparsableURL(t *testing.T) {
	// A control character in the path makes url.Parse fail.
	if got := DetectContentType("https://x/\x7f\x00.mkv"); got == "" {
		t.Error("DetectContentType returned an empty content type for a broken URL")
	}
}

// --- contentDisposition ---

// TestContentDispositionEmitsExactlyOneFilenameStar is the header fix.
//
// The previous implementation put the same url.PathEscape()d value into both
// slots. Browsers do not percent-decode the quoted-string form of "filename", so
// "Batman Begins.mkv" was written to disk as "Batman%20Begins.mkv"; and
// PathEscape leaves non-ASCII bytes raw, which is invalid inside a quoted-string,
// so Turkish titles produced mojibake or a dropped filename.
func TestContentDispositionEmitsExactlyOneFilenameStar(t *testing.T) {
	cd := contentDisposition("attachment", "Batman Begins.mkv")
	if n := strings.Count(cd, "filename*="); n != 1 {
		t.Errorf("filename* appears %d times in %q, want exactly 1", n, cd)
	}
	if n := strings.Count(cd, "filename="); n != 1 {
		t.Errorf("filename appears %d times in %q, want exactly 1", n, cd)
	}
	if !strings.HasPrefix(cd, "attachment;") {
		t.Errorf("cd = %q, want it to start with the disposition type", cd)
	}
	if !strings.Contains(cd, "filename*=UTF-8''") {
		t.Errorf("cd = %q, want the RFC 5987 UTF-8'' prefix", cd)
	}
	// The plain form must be ASCII only and must not contain a percent escape:
	// the quoted-string form is not decoded by browsers.
	plain := plainFilename(cd)
	if !isPrintableASCII(plain) {
		t.Errorf("plain filename %q contains non-ASCII or control bytes", plain)
	}
	if strings.Contains(plain, "%20") {
		t.Errorf("plain filename %q is percent-encoded; the browser would save it verbatim", plain)
	}
	if plain != "Batman Begins.mkv" {
		t.Errorf("plain filename = %q, want %q", plain, "Batman Begins.mkv")
	}
}

// TestContentDispositionFoldsTurkishForThePlainSlot keeps old clients (older
// Safari, some download managers) from writing mojibake names, while the
// filename* slot keeps the original for everyone else.
func TestContentDispositionFoldsTurkishForThePlainSlot(t *testing.T) {
	cd := contentDisposition("attachment", "Yıldız: Savaş (1995).mkv")
	plain := plainFilename(cd)
	if !isPrintableASCII(plain) {
		t.Fatalf("plain filename %q is not ASCII", plain)
	}
	if strings.Contains(plain, "_") {
		t.Errorf("plain filename %q replaced a foldable character with an underscore", plain)
	}
	if !strings.Contains(cd, "%C4%B1") && !strings.Contains(cd, "%C5%9F") {
		t.Errorf("cd = %q, want the UTF-8 percent-encoding of the Turkish letters in filename*", cd)
	}
	if decoded, err := url.PathUnescape(rfc5987Value(cd)); err != nil || decoded != "Yıldız: Savaş (1995).mkv" {
		t.Errorf("filename* decodes to %q (err %v), want the original name", decoded, err)
	}
}

// TestContentDispositionEscapesQuotesAndNewlines is the header-injection guard.
// The upstream controls part of this filename, and an unescaped quote or CR/LF
// would let it terminate the header and inject arbitrary response headers.
func TestContentDispositionEscapesQuotesAndNewlines(t *testing.T) {
	for _, name := range []string{
		`evil".mkk`,
		"evil\r\nX-Injected: 1",
		"evil\n.mkv",
		`a";filename="b.mkv`,
		"ü&'()ç.mkv",
		"",
		"   ",
	} {
		cd := contentDisposition("inline", name)
		if strings.ContainsAny(cd, "\r\n") {
			t.Errorf("contentDisposition(%q) = %q, contains CR/LF", name, cd)
		}
		// An empty filename has nothing to encode, so only the ASCII form is
		// emitted — but there must never be two filename* parameters, which is
		// how clients pick the wrong one.
		if n := strings.Count(cd, "filename*="); n > 1 {
			t.Errorf("contentDisposition(%q) produced %d filename* parameters: %q", name, n, cd)
		}
		if strings.TrimSpace(name) != "" && !strings.Contains(cd, "filename*=UTF-8''") {
			t.Errorf("contentDisposition(%q) = %q, want the RFC 5987 form", name, cd)
		}
		if decoded, err := url.PathUnescape(rfc5987Value(cd)); err == nil && strings.TrimSpace(name) != "" && decoded != name {
			t.Errorf("filename* for %q decodes to %q", name, decoded)
		}
	}
}

// TestAsciiFallbackFilenameTransliterates covers the table directly, including
// the "unknown rune becomes an underscore, never disappears" rule that keeps two
// different titles distinguishable on disk.
func TestAsciiFallbackFilenameTransliterates(t *testing.T) {
	tests := map[string]string{
		"Yıldız: Savaş":  "Yildiz: Savas",
		"Çığlık":         "Ciglik",
		"KÖYüm":          "KOYum",
		"Ünlü":           "Unlu",
		"Şeker":          "Seker",
		"Çağrı":          "Cagri",
		"":               "download",
		"   ":            "download",
		"\x00\x01\x02":   "download",
		"日本語":            "___",
		"plain-ascii123": "plain-ascii123",
	}
	for in, want := range tests {
		if got := asciiFallbackFilename(in); got != want {
			t.Errorf("asciiFallbackFilename(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestRfc5987EscapeKeepsOnlyUnreservedCharacters is the conservative-encoding
// guard. Encoding more than strictly required is always legal; encoding less is a
// bug, and "&", "+" and "|" are exactly what naive downstream parsers and
// shell-based download helpers mishandle.
func TestRfc5987EscapeKeepsOnlyUnreservedCharacters(t *testing.T) {
	if got := rfc5987Escape("abcXYZ019-._~"); got != "abcXYZ019-._~" {
		t.Errorf("unreserved characters were escaped: %q", got)
	}
	for _, in := range []string{" ", "&", "+", "|", "'", "(", ")", "ş", "?", "=", "/", "%", "\"", "\r\n"} {
		got := rfc5987Escape(in)
		if got == "" {
			t.Errorf("rfc5987Escape(%q) = empty", in)
			continue
		}
		// The output must consist only of unreserved characters and %XX groups.
		for i := 0; i < len(got); i++ {
			c := got[i]
			unreserved := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') ||
				c == '-' || c == '.' || c == '_' || c == '~'
			if unreserved {
				continue
			}
			if c != '%' {
				t.Errorf("rfc5987Escape(%q) = %q contains the raw byte %q", in, got, c)
				break
			}
			if i+2 >= len(got) {
				t.Errorf("rfc5987Escape(%q) = %q has a truncated escape", in, got)
				break
			}
			if !isHex(got[i+1]) || !isHex(got[i+2]) {
				t.Errorf("rfc5987Escape(%q) = %q has a malformed escape", in, got)
				break
			}
			i += 2
		}
	}
	if got := rfc5987Escape(""); got != "" {
		t.Errorf("rfc5987Escape(\"\") = %q", got)
	}
	// Decoding must be an exact round trip.
	original := "Yıldız & Savaş (1995) [1080p]"
	decoded, err := url.PathUnescape(rfc5987Escape(original))
	if err != nil || decoded != original {
		t.Errorf("round trip failed: %q (err %v)", decoded, err)
	}
}

func isHex(c byte) bool {
	return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
}

// plainFilename extracts the value of the plain "filename" parameter.
func plainFilename(cd string) string {
	_, params, ok := strings.Cut(cd, ";")
	if !ok {
		return ""
	}
	for _, part := range strings.Split(params, ";") {
		part = strings.TrimSpace(part)
		if strings.HasPrefix(part, "filename=") {
			return strings.Trim(strings.TrimPrefix(part, "filename="), `"`)
		}
	}
	return ""
}

// rfc5987Value extracts the value of the filename* parameter.
func rfc5987Value(cd string) string {
	idx := strings.Index(cd, "filename*=UTF-8''")
	if idx < 0 {
		return ""
	}
	return cd[idx+len("filename*=UTF-8''"):]
}

func isPrintableASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] > 0x7e {
			return false
		}
	}
	return true
}

// --- isClientDisconnect ---

// TestIsClientDisconnectUsesTypedChecks is the log-honesty fix.
//
// The old implementation matched on substrings of err.Error() ("broken pipe",
// "connection reset", ...), which is platform- and Go-version dependent, and it
// classified *any* unknown error as a normal disconnect — hiding genuine upstream
// failures from the logs. Typed checks are exact.
func TestIsClientDisconnectUsesTypedChecks(t *testing.T) {
	disconnects := []error{
		context.Canceled,
		context.DeadlineExceeded,
		syscall.EPIPE,
		syscall.ECONNRESET,
		syscall.ECONNABORTED,
		fmt.Errorf("copy: %w", syscall.EPIPE),
		fmt.Errorf("copy: %w", context.Canceled),
		&net.OpError{Op: "write", Err: syscall.EPIPE},
	}
	for _, err := range disconnects {
		if !isClientDisconnect(err) {
			t.Errorf("isClientDisconnect(%v) = false, want true", err)
		}
	}

	others := []error{
		nil,
		errors.New("connection reset by peer on the upstream side"), // a message, not a typed error
		errors.New("upstream returned 500"),
	}
	for _, err := range others {
		if isClientDisconnect(err) {
			t.Errorf("isClientDisconnect(%v) = true, want false (a real failure must reach the logs)", err)
		}
	}
}

// TestIsClientDisconnectRejectsUpstreamReadErrors is the regression guard for a
// misdiagnosis. errors.Is matches the wrapped errno for *any* operation, so a
// connection reset while *reading* the upstream was also logged as "client
// disconnected": the viewer gets blamed for the provider's CDN dropping the
// stream, and "client disconnected after N bytes" stops being evidence about the
// client. The final `netErr.Op == "write"` branch was unreachable for the same
// reason.
//
// The direction is now checked first, because the direction is the only thing
// that tells the two apart.
func TestIsClientDisconnectRejectsUpstreamReadErrors(t *testing.T) {
	upstreamFaults := []error{
		&net.OpError{Op: "read", Err: syscall.ECONNRESET},
		fmt.Errorf("read tcp 10.0.0.1:443: %w", &net.OpError{Op: "read", Err: syscall.ECONNRESET}),
		&net.OpError{Op: "read", Err: syscall.EPIPE},
	}
	for _, err := range upstreamFaults {
		if isClientDisconnect(err) {
			t.Errorf("isClientDisconnect(%v) = true, want false: the upstream connection died, the viewer did nothing", err)
		}
	}

	// The viewer really is gone in these cases and they must keep being quiet.
	viewerFaults := []error{
		&net.OpError{Op: "write", Err: syscall.EPIPE},
		fmt.Errorf("write tcp 10.0.0.2:80: %w", &net.OpError{Op: "write", Err: syscall.ECONNRESET}),
	}
	for _, err := range viewerFaults {
		if !isClientDisconnect(err) {
			t.Errorf("isClientDisconnect(%v) = false, want true: the response writer refused the bytes", err)
		}
	}
}

// --- streaming ---

// TestProxyStreamCopiesTheBodyAndSetsHeaders is the core streaming contract:
// the client gets the bytes, the right content type, the filename, and the
// buffering hint nginx needs.
func TestProxyStreamCopiesTheBodyAndSetsHeaders(t *testing.T) {
	payload := strings.Repeat("video-bytes-", 500)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "video/x-matroska")
		w.Header().Set("ETag", `"abc123"`)
		_, _ = io.WriteString(w, payload)
	}))
	defer upstream.Close()

	s := newTestStreamer(t, nil)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/stream/proxy", nil)

	err := s.ProxyStream(rec, req, upstream.URL+"/movie.mkv", StreamOptions{
		Download: false, Filename: "Yıldız.mkv", ContentType: "video/x-matroska", LogID: 0,
	})
	if err != nil {
		t.Fatalf("ProxyStream: %v", err)
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if rec.Body.String() != payload {
		t.Errorf("body length = %d, want %d", rec.Body.Len(), len(payload))
	}
	h := rec.Header()
	if h.Get("Content-Type") != "video/x-matroska" {
		t.Errorf("Content-Type = %q", h.Get("Content-Type"))
	}
	if h.Get("X-Accel-Buffering") != "no" {
		t.Error("X-Accel-Buffering is missing; nginx would buffer the whole video before sending it")
	}
	if h.Get("Accept-Ranges") != "bytes" {
		t.Error("Accept-Ranges is missing; the player cannot seek")
	}
	if h.Get("ETag") != `"abc123"` {
		t.Errorf("ETag = %q, want it forwarded", h.Get("ETag"))
	}
	cd := h.Get("Content-Disposition")
	if !strings.HasPrefix(cd, "inline") {
		t.Errorf("Content-Disposition = %q, want inline for playback", cd)
	}
	if !strings.Contains(cd, "filename*=UTF-8''") {
		t.Errorf("Content-Disposition = %q, want the RFC 5987 form", cd)
	}
}

// TestProxyStreamForwardsRangeForSeeking keeps the player able to seek: a Range
// request must be forwarded and the 206 relayed.
func TestProxyStreamForwardsRangeForSeeking(t *testing.T) {
	var gotRange string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotRange = r.Header.Get("Range")
		w.Header().Set("Content-Range", "bytes 100-199/1000")
		w.WriteHeader(http.StatusPartialContent)
		_, _ = io.WriteString(w, strings.Repeat("x", 100))
	}))
	defer upstream.Close()

	s := newTestStreamer(t, nil)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/stream/proxy", nil)
	req.Header.Set("Range", "bytes=100-199")

	if err := s.ProxyStream(rec, req, upstream.URL+"/movie.mkv", StreamOptions{Filename: "m.mkv"}); err != nil {
		t.Fatalf("ProxyStream: %v", err)
	}
	if gotRange != "bytes=100-199" {
		t.Errorf("upstream Range = %q, want the client's range forwarded", gotRange)
	}
	if rec.Code != http.StatusPartialContent {
		t.Errorf("status = %d, want 206", rec.Code)
	}
	if rec.Header().Get("Content-Range") != "bytes 100-199/1000" {
		t.Errorf("Content-Range = %q, want it forwarded", rec.Header().Get("Content-Range"))
	}
}

// TestProxyStreamReportsUpstreamFailureAsBadGateway is the "no phantom 200"
// guard. If the handler returned nil after writing an error, net/http's implicit
// WriteHeader(200) would emit an empty 200 with only the timing header attached —
// the client would wait forever for a video that is not coming.
func TestProxyStreamReportsUpstreamFailureAsBadGateway(t *testing.T) {
	t.Run("upstream 404", func(t *testing.T) {
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusNotFound)
		}))
		defer upstream.Close()

		s := newTestStreamer(t, nil)
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/stream/proxy", nil)
		if err := s.ProxyStream(rec, req, upstream.URL+"/gone.mkv", StreamOptions{Filename: "m.mkv"}); err != nil {
			t.Fatalf("ProxyStream: %v", err)
		}
		if rec.Code != http.StatusBadGateway {
			t.Fatalf("status = %d, want 502; an empty 200 would hang the player", rec.Code)
		}
		if !strings.Contains(rec.Body.String(), "Video kayna") {
			t.Errorf("body = %q, want a user-facing message", rec.Body.String())
		}
		// The filename still identifies the media in the logs.
		if cd := rec.Header().Get("Content-Disposition"); !strings.Contains(cd, "m.mkv") {
			t.Errorf("Content-Disposition = %q, want the filename attached to the error", cd)
		}
	})

	t.Run("unreachable upstream", func(t *testing.T) {
		s := newTestStreamer(t, nil)
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/stream/proxy", nil)
		// Port 1 is reserved and refuses connections.
		err := s.ProxyStream(rec, req, "http://127.0.0.1:1/movie.mkv", StreamOptions{Filename: "m.mkv"})
		if err != nil {
			t.Fatalf("ProxyStream: %v", err)
		}
		if rec.Code != http.StatusBadGateway {
			t.Fatalf("status = %d, want 502", rec.Code)
		}
	})
}

// TestProxyStreamCancelsWithTheClientContext is the quota guard: a viewer who
// closes the tab (or seeks away) must not leave the upstream transfer running to
// completion against the provider's quota.
func TestProxyStreamCancelsWithTheClientContext(t *testing.T) {
	upstreamStarted := make(chan struct{})
	upstreamDone := make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(upstreamStarted)
		<-r.Context().Done() // block until the client goes away
		close(upstreamDone)
	}))
	defer upstream.Close()

	s := newTestStreamer(t, nil)
	ctx, cancel := context.WithCancel(context.Background())
	req := httptest.NewRequest(http.MethodGet, "/api/stream/proxy", nil).WithContext(ctx)
	rec := httptest.NewRecorder()

	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = s.ProxyStream(rec, req, upstream.URL+"/movie.mkv", StreamOptions{Filename: "m.mkv"})
	}()

	select {
	case <-upstreamStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("the upstream request never started")
	}
	cancel()

	select {
	case <-upstreamDone:
	case <-time.After(2 * time.Second):
		t.Fatal("the upstream request was not cancelled when the client went away")
	}
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("ProxyStream did not return after cancellation")
	}
}

// TestProxyStreamRetriesServerErrors is the resilience that matters: a 5xx from
// the CDN is worth another attempt (and the error must mention the attempts).
func TestProxyStreamRetriesServerErrors(t *testing.T) {
	var hits atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) < 3 {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		_, _ = io.WriteString(w, "ok-payload")
	}))
	defer upstream.Close()

	s := newTestStreamer(t, func(c *config.Config) {
		c.ProxyRetryCount = 3
		c.ProxyRetryDelay = time.Millisecond
	})
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/stream/proxy", nil)

	if err := s.ProxyStream(rec, req, upstream.URL+"/movie.mkv", StreamOptions{Filename: "m.mkv"}); err != nil {
		t.Fatalf("ProxyStream: %v", err)
	}
	if rec.Code != http.StatusOK || rec.Body.String() != "ok-payload" {
		t.Fatalf("status %d body %q, want a successful stream after retries", rec.Code, rec.Body.String())
	}
	if hits.Load() != 3 {
		t.Errorf("upstream hits = %d, want 3", hits.Load())
	}
}

// --- concurrency semaphore ---

// TestSemaphoreRejectsWith503AndRetryAfter is the capacity guard.
//
// Every in-flight stream holds an upstream connection *and* a PROXY_CHUNK_SIZE
// buffer for the whole transfer. With no bound, a handful of clients looping
// /api/stream/proxy pin hundreds of megabytes of buffers plus hundreds of
// upstream sockets and get the process OOM-killed.
//
// 503 (not 429) is deliberate: the client did nothing wrong, the server is full,
// and Retry-After tells nginx and well-behaved clients when to come back instead
// of hammering the endpoint and deepening the overload.
func TestSemaphoreRejectsWith503AndRetryAfter(t *testing.T) {
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseUpstream := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(releaseUpstream)

	var once sync.Once
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Only the *first* (slot-holding) request blocks; the rejected one never
		// reaches the upstream.
		once.Do(func() { <-release })
		_, _ = io.WriteString(w, "payload")
	}))
	defer upstream.Close()

	s := newTestStreamer(t, func(c *config.Config) { c.ProxyMaxConcurrentStreams = 1 })

	// Occupy the single slot.
	occupied := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/stream/proxy", nil)
		_ = s.ProxyStream(rec, req, upstream.URL+"/movie.mkv", StreamOptions{Filename: "m.mkv"})
		occupied <- rec
	}()

	// Wait until the slot is really taken.
	deadline := time.Now().Add(2 * time.Second)
	for s.ActiveSessions.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if s.ActiveSessions.Load() == 0 {
		t.Fatal("the first stream never acquired a slot")
	}

	// The second one must be turned away. streamAcquireTimeout is 3s, so allow
	// for it; the wait itself is the behaviour under test.
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/stream/proxy", nil)
	start := time.Now()
	if err := s.ProxyStream(rec, req, upstream.URL+"/other.mkv", StreamOptions{Filename: "other.mkv"}); err == nil {
		t.Fatal("the over-capacity request was served instead of rejected")
	}
	if elapsed := time.Since(start); elapsed < 500*time.Millisecond {
		t.Errorf("rejected after only %v; the request should have waited for a slot before giving up", elapsed)
	}
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", rec.Code)
	}
	if ra := rec.Header().Get("Retry-After"); ra == "" || ra == "0" {
		t.Errorf("Retry-After = %q, want a positive delay", ra)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("Content-Type = %q, want JSON", ct)
	}
	if !strings.Contains(rec.Body.String(), "yoğun") {
		t.Errorf("body = %q, want a user-facing overload message", rec.Body.String())
	}
	if s.RejectedStreams.Load() != 1 {
		t.Errorf("RejectedStreams = %d, want 1 (this is the over-capacity signal)", s.RejectedStreams.Load())
	}

	// No slot leak: once the first stream finishes, a new one must be served.
	releaseUpstream()
	select {
	case <-occupied:
	case <-time.After(3 * time.Second):
		t.Fatal("the first stream never finished after the upstream was released")
	}
	if got := s.ActiveSessions.Load(); got != 0 {
		t.Errorf("ActiveSessions = %d after the stream finished", got)
	}
	rec2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodGet, "/api/stream/proxy", nil)
	if err := s.ProxyStream(rec2, req2, upstream.URL+"/third.mkv", StreamOptions{Filename: "third.mkv"}); err != nil {
		t.Fatalf("third stream: %v", err)
	}
	if rec2.Code != http.StatusOK {
		t.Errorf("third stream status = %d, want 200; the semaphore leaked a slot", rec2.Code)
	}
}

// TestAcquireStreamHonoursClientCancellation keeps a client that gives up while
// queueing from holding a slot: it must return without writing anything (nothing
// has been sent yet) and without consuming capacity.
func TestAcquireStreamHonoursClientCancellation(t *testing.T) {
	s := newTestStreamer(t, func(c *config.Config) { c.ProxyMaxConcurrentStreams = 1 })

	rec := httptest.NewRecorder()
	if err := s.acquireStream(rec, httptest.NewRequest(http.MethodGet, "/x", nil), StreamOptions{}); err != nil {
		t.Fatalf("first acquire: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	req := httptest.NewRequest(http.MethodGet, "/x", nil).WithContext(ctx)
	rec2 := httptest.NewRecorder()

	if err := s.acquireStream(rec2, req, StreamOptions{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if rec2.Code != 0 && rec2.Body.Len() > 0 {
		t.Errorf("a cancelled acquire wrote a response: %d %q", rec2.Code, rec2.Body.String())
	}
	s.releaseStream()
}

// TestNewStreamerClampsConcurrencyToAtLeastOne keeps a misconfigured
// PROXY_MAX_CONCURRENT_STREAMS=0 from turning every stream request into a hang or
// an instant rejection (an unbuffered channel admits nothing).
func TestNewStreamerClampsConcurrencyToAtLeastOne(t *testing.T) {
	for _, n := range []int{0, -5} {
		s := newTestStreamer(t, func(c *config.Config) { c.ProxyMaxConcurrentStreams = n })
		if s.maxStreams < 1 {
			t.Fatalf("maxStreams = %d for input %d, want >= 1", s.maxStreams, n)
		}
		if got := cap(s.streams); got < 1 {
			t.Fatalf("semaphore capacity = %d for input %d", got, n)
		}
	}
}

// TestBufferPoolSurvivesRepeatedStreams is the panic guard.
//
// The pool hands out []byte; a bare `.([]byte)` type assertion would panic — and
// therefore crash the whole process, not just the request — if anything ever put
// another type in. The comma-ok form plus the defensive re-allocation also covers
// a buffer that is too small for the configured chunk size.
func TestBufferPoolSurvivesRepeatedStreams(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "payload")
	}))
	defer upstream.Close()

	s := newTestStreamer(t, nil)
	for i := 0; i < 20; i++ {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/stream/proxy", nil)
		if err := s.ProxyStream(rec, req, upstream.URL+"/m.mkv", StreamOptions{Filename: "m.mkv"}); err != nil {
			t.Fatalf("stream %d: %v", i, err)
		}
		if rec.Body.String() != "payload" {
			t.Fatalf("stream %d: body = %q", i, rec.Body.String())
		}
	}

	// A hostile/incorrect pool entry must degrade, not crash. The pool holds
	// *[]byte, so a bare string and a bare slice are both the wrong type.
	//
	//nolint:staticcheck // SA6002 is exactly what this line is testing: the
	// wrong type has to survive the round trip through the pool.
	s.bufPool.Put("not a byte slice")
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/stream/proxy", nil)
	if err := s.ProxyStream(rec, req, upstream.URL+"/m.mkv", StreamOptions{Filename: "m.mkv"}); err != nil {
		t.Fatalf("stream after a poisoned pool: %v", err)
	}
	if rec.Body.String() != "payload" {
		t.Errorf("body = %q after a poisoned pool", rec.Body.String())
	}

	// A short buffer must be re-allocated rather than sliced out of range.
	short := make([]byte, 8)
	s.bufPool.Put(&short)
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/stream/proxy", nil)
	if err := s.ProxyStream(rec, req, upstream.URL+"/m.mkv", StreamOptions{Filename: "m.mkv"}); err != nil {
		t.Fatalf("stream with a short pool buffer: %v", err)
	}
	if rec.Body.String() != "payload" {
		t.Errorf("body = %q with a short pool buffer", rec.Body.String())
	}
}

// TestConcurrentStreamsRespectTheSemaphore is the -race guard for the semaphore
// and the metrics: they are touched from every request goroutine.
func TestConcurrentStreamsRespectTheSemaphore(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "payload")
	}))
	defer upstream.Close()

	s := newTestStreamer(t, func(c *config.Config) { c.ProxyMaxConcurrentStreams = 3 })

	var wg sync.WaitGroup
	var rejected, served int64
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, "/api/stream/proxy", nil)
			_ = s.ProxyStream(rec, req, upstream.URL+"/m.mkv", StreamOptions{Filename: "m.mkv"})
			switch rec.Code {
			case http.StatusOK:
				atomic.AddInt64(&served, 1)
			case http.StatusServiceUnavailable:
				atomic.AddInt64(&rejected, 1)
			}
		}(i)
	}
	wg.Wait()

	if atomic.LoadInt64(&served)+atomic.LoadInt64(&rejected) != 12 {
		t.Fatalf("served=%d rejected=%d, want 12 accounted for", served, rejected)
	}
	if got := s.ActiveSessions.Load(); got != 0 {
		t.Errorf("ActiveSessions = %d after everything finished, want 0", got)
	}
	t.Logf("served=%d rejected=%d", served, rejected)
}

// TestStreamingThroughARealServerWithFlushes is the end-to-end playback check:
// the first chunk has to reach the wire before the transfer completes, otherwise
// <video> shows nothing until the whole file is buffered.
//
// The upstream sends two chunks with a pause in between; the test reads the
// first one while the second is still in flight. A buffering proxy (no
// X-Accel-Buffering / no flush) would make ReadFull block until the end.
func TestStreamingThroughARealServerWithFlushes(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "FIRST")
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		time.Sleep(150 * time.Millisecond)
		_, _ = io.WriteString(w, "SECOND")
	}))
	defer upstream.Close()

	s := newTestStreamer(t, nil)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = s.ProxyStream(w, r, upstream.URL+"/movie.mkv", StreamOptions{Filename: "m.mkv", ContentType: "video/mp4"})
	}))
	defer srv.Close()

	resp, err := http.Get(srv.URL + "/api/stream/proxy?media_id=1&type=movie")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	defer resp.Body.Close()

	reader := bufio.NewReader(resp.Body)
	buf := make([]byte, 5)
	if _, err := io.ReadFull(reader, buf); err != nil {
		t.Fatalf("the first chunk never arrived before the transfer ended: %v", err)
	}
	if string(buf) != "FIRST" {
		t.Fatalf("first bytes = %q, want FIRST", buf)
	}
	if cd := resp.Header.Get("Content-Disposition"); !strings.Contains(cd, "filename*=UTF-8''") {
		t.Errorf("Content-Disposition = %q", cd)
	}

	rest, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("read the rest: %v", err)
	}
	if string(rest) != "SECOND" {
		t.Errorf("second chunk = %q, want SECOND", rest)
	}
}

// TestUpdateDownloadLogTracksBytes keeps the admin usage report honest: a
// completed stream must record its byte count, otherwise the report shows usage
// that never happened.
func TestUpdateDownloadLogTracksBytes(t *testing.T) {
	db := openStreamerTestDB(t)
	s := NewStreamer(testConfig(), db)

	if _, err := db.Exec(
		"INSERT INTO users (id, username, password_hash) VALUES (1, 'alice', 'hash')"); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if _, err := db.Exec(
		"INSERT INTO download_logs (id, user_id, media_id, media_type, bytes_transferred, completed) VALUES (1, 1, 'tmdb:movie:5', 'movie', 0, 0)"); err != nil {
		t.Fatalf("seed: %v", err)
	}

	s.updateDownloadLog(1, 4096)

	var bytes int64
	var completed bool
	if err := db.Get(&bytes, "SELECT bytes_transferred FROM download_logs WHERE id = 1"); err != nil {
		t.Fatal(err)
	}
	if err := db.Get(&completed, "SELECT completed FROM download_logs WHERE id = 1"); err != nil {
		t.Fatal(err)
	}
	if bytes != 4096 || !completed {
		t.Errorf("download_logs = (%d bytes, completed=%v), want (4096, true)", bytes, completed)
	}

	// A second stream for the same row accumulates rather than overwriting.
	s.updateDownloadLog(1, 1000)
	if err := db.Get(&bytes, "SELECT bytes_transferred FROM download_logs WHERE id = 1"); err != nil {
		t.Fatal(err)
	}
	if bytes != 5096 {
		t.Errorf("bytes = %d after a second stream, want 5096 (the counter must accumulate)", bytes)
	}
}

// TestDoWithRetryGivesUpWithAnErrorMessage keeps the operator-facing error
// informative instead of a bare "context canceled".
func TestDoWithRetryGivesUpWithAnErrorMessage(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer upstream.Close()

	s := newTestStreamer(t, func(c *config.Config) {
		c.ProxyRetryCount = 1
		c.ProxyRetryDelay = time.Millisecond
	})
	req, err := http.NewRequest(http.MethodGet, upstream.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.doWithRetry(req); err == nil {
		t.Fatal("doWithRetry returned no error after exhausting the retries")
	} else if !strings.Contains(err.Error(), "attempts") {
		t.Errorf("err = %q, want it to report the attempt count", err)
	}
}

// TestProxyStreamSendsUpstreamAuthHeaders keeps the provider's own request
// headers on the video request; without them the CDN answers 403 and playback
// simply fails.
//
// The media URL policy is injected here rather than left at its default on
// purpose: the upstream is an httptest server on 127.0.0.1, and the real policy
// refuses to allow-list a loopback address (see
// TestProxyStreamWithholdsCredentialsFromAnUnlistedHost). This test is about the
// *allowed* branch.
func TestProxyStreamSendsUpstreamAuthHeaders(t *testing.T) {
	var gotHeader http.Header
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHeader = r.Header.Clone()
		_, _ = io.WriteString(w, "payload")
	}))
	defer upstream.Close()

	s := newTestStreamer(t, nil)
	s.mediaHostOK = func(host string) error { return nil }

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/stream/proxy", nil)
	if err := s.ProxyStream(rec, req, upstream.URL+"/m.mkv", StreamOptions{
		Filename: "m.mkv",
		Headers: map[string]string{
			"Referer":    "https://provider.example/",
			"User-Agent": "the-agent",
			"Cookie":     "session=abc",
		},
	}); err != nil {
		t.Fatal(err)
	}
	if gotHeader.Get("Referer") != "https://provider.example/" || gotHeader.Get("Cookie") != "session=abc" {
		t.Errorf("upstream request headers = %v", gotHeader)
	}
	if gotHeader.Get("User-Agent") != "the-agent" {
		t.Errorf("User-Agent = %q", gotHeader.Get("User-Agent"))
	}
	// No Accept-Encoding is sent at all: the transport runs with
	// DisableCompression, and video is already compressed. The old client forced
	// "identity" as one of its shared headers; with the headers now coming from
	// the provider per stream, absence is the correct assertion.
	if gotHeader.Get("Accept-Encoding") != "" {
		t.Errorf("Accept-Encoding = %q, want none", gotHeader.Get("Accept-Encoding"))
	}
}

// TestProxyStreamWithholdsCredentialsFromAnUnlistedHost is the credential-leak
// half of the media URL finding.
//
// The headers (a Referer the CDN checks, sometimes a cookie) are the provider's
// own material and the host they go to comes out of the provider's own answer, so
// "fetch this URL" and "hand the provider's session to whoever is at this host"
// were the same operation. The upstream is a loopback httptest server and the
// configuration is the default, so the policy denies it and the request must go
// out without them.
func TestProxyStreamWithholdsCredentialsFromAnUnlistedHost(t *testing.T) {
	var gotHeader http.Header
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHeader = r.Header.Clone()
		_, _ = io.WriteString(w, "payload")
	}))
	defer upstream.Close()

	s := newTestStreamer(t, nil) // default policy: no MEDIA_HOSTS
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/stream/proxy", nil)
	if err := s.ProxyStream(rec, req, upstream.URL+"/m.mkv", StreamOptions{
		Filename: "m.mkv",
		Headers:  map[string]string{"Referer": "https://provider.example/", "Cookie": "session=abc"},
	}); err != nil {
		t.Fatal(err)
	}
	if got := gotHeader.Get("Referer"); got != "" {
		t.Errorf("Referer = %q was sent to a host the policy does not allow", got)
	}
	if got := gotHeader.Get("Cookie"); got != "" {
		t.Errorf("Cookie = %q was sent to a host the policy does not allow", got)
	}
	// The stream itself still happens: the caller already decided this URL is
	// fetchable, and the gate exists to protect the provider's own request
	// headers, not to re-litigate the URL.
	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want the stream to proceed", rec.Code)
	}
}

// --- segment content-type substitution ---

// TestMPEGTSSegmentMislabelledAsHTMLIsDeclaredVideo is the measured fact this
// substitution exists for.
//
// The provider's CDN serves MPEG-TS segments with `.html` in the path and
// `Content-Type: text/html`, and the bytes start with 0x47 (the MPEG-TS sync
// byte). Relaying that type on our own origin would make the bytes a document —
// exactly the session-riding primitive config.IsMediaContentType exists to stop —
// while refusing them outright breaks playback of every title from that provider.
// So the body decides, and only for text/html.
func TestMPEGTSSegmentMislabelledAsHTMLIsDeclaredVideo(t *testing.T) {
	segment := "\x47\x40\x11\x10payload"
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, segment)
	}))
	defer upstream.Close()

	s := newTestStreamer(t, nil)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/stream/hls", nil)
	if err := s.ProxyStream(rec, req, upstream.URL+"/800p_000.html", StreamOptions{Filename: "seg"}); err != nil {
		t.Fatal(err)
	}

	if ct := rec.Header().Get("Content-Type"); ct != "video/mp2t" {
		t.Fatalf("Content-Type = %q, want video/mp2t", ct)
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Error("nosniff missing next to a substituted type")
	}
	// The sniffed byte must still be delivered: reading it and dropping it would
	// corrupt every segment by shifting the stream by one byte.
	if got := rec.Body.String(); got != segment {
		t.Errorf("body = %q, want %q (the peeked byte must be replayed)", got, segment)
	}
}

// TestRangeRequestKeepsSeekingWorking is the MP4/segment half of the brief: a
// segment is megabytes, and a player that seeks sends a Range header.
func TestRangeRequestKeepsSeekingWorking(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Range") != "bytes=0-1023" {
			t.Errorf("upstream Range = %q", r.Header.Get("Range"))
		}
		w.Header().Set("Content-Range", "bytes 0-1023/5989680")
		w.WriteHeader(http.StatusPartialContent)
		_, _ = io.WriteString(w, strings.Repeat("a", 1024))
	}))
	defer upstream.Close()

	s := newTestStreamer(t, nil)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/stream/hls", nil)
	if err := s.ProxyStream(rec, req, upstream.URL+"/800p_000.html", StreamOptions{
		Filename: "seg", Range: "bytes=0-1023",
	}); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusPartialContent {
		t.Fatalf("status = %d, want 206", rec.Code)
	}
	if got := rec.Header().Get("Content-Range"); got != "bytes 0-1023/5989680" {
		t.Errorf("Content-Range = %q", got)
	}
}

// TestFetchOnceRefusesARedirectIntoTheContainerNetwork is the redirect hole.
//
// ValidateMediaURL only ever saw the URL the handler resolved. net/http then
// followed up to ten redirects on its own and re-applied the provider's Referer
// and Cookie to every new host, so one 302 from an allowed CDN was enough to
// reach the cloud metadata service or any RFC1918 address from inside the
// container. Measured before the guard existed: this exact shape returned the
// internal body with a 200.
//
// The injected policy mirrors the real one's shape — allow this test's loopback
// origin, refuse everything else — because the real policy refuses loopback
// outright and there would be no upstream to redirect FROM.
func TestFetchOnceRefusesARedirectIntoTheContainerNetwork(t *testing.T) {
	var internalReached bool
	internal := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		internalReached = true
		_, _ = io.WriteString(w, "INTERNAL-SECRET")
	}))
	defer internal.Close()

	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, internal.URL+"/latest/meta-data/", http.StatusFound)
	}))
	defer redirector.Close()

	s := newTestStreamer(t, nil)
	WithManifestClient(redirector.Client())(s)
	s.urlOK = func(raw string) error {
		if strings.HasPrefix(raw, redirector.URL) {
			return nil
		}
		return config.ErrMediaURLNotAllowed
	}

	body, err := s.FetchOnce(context.Background(), redirector.URL+"/m.m3u8", nil, 1<<20)

	if internalReached {
		t.Fatal("the redirect was followed into a host the media URL policy refuses")
	}
	if err == nil {
		t.Fatalf("FetchOnce returned %q; a refused redirect must be an error", string(body))
	}
}

// TestFetchOnceStopsAnEndlessRedirectChain covers the bound itself, so a
// redirect loop cannot hold a request open until the context deadline.
func TestFetchOnceStopsAnEndlessRedirectChain(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, srv.URL+"/again", http.StatusFound)
	}))
	defer srv.Close()

	s := newTestStreamer(t, nil)
	WithManifestClient(srv.Client())(s)
	s.urlOK = func(string) error { return nil }

	if _, err := s.FetchOnce(context.Background(), srv.URL+"/m.m3u8", nil, 1<<20); err == nil {
		t.Fatal("an endless redirect chain was accepted")
	}
}

// TestProxyStreamRefusesARedirectIntoTheContainerNetwork is the same rule on the
// byte path, which has its own client.
func TestProxyStreamRefusesARedirectIntoTheContainerNetwork(t *testing.T) {
	var internalReached bool
	internal := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		internalReached = true
		_, _ = io.WriteString(w, "INTERNAL-SECRET")
	}))
	defer internal.Close()

	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, internal.URL+"/latest/meta-data/", http.StatusFound)
	}))
	defer redirector.Close()

	s := newTestStreamer(t, nil)
	s.urlOK = func(raw string) error {
		if strings.HasPrefix(raw, redirector.URL) {
			return nil
		}
		return config.ErrMediaURLNotAllowed
	}

	req := httptest.NewRequest(http.MethodGet, "/api/stream/play", nil)
	rec := httptest.NewRecorder()
	_ = s.ProxyStream(rec, req, redirector.URL+"/video.mp4", StreamOptions{})

	if internalReached {
		t.Fatal("the redirect was followed into a host the media URL policy refuses")
	}
	if strings.Contains(rec.Body.String(), "INTERNAL-SECRET") {
		t.Fatalf("the internal body reached the client: %q", rec.Body.String())
	}
}

// TestRedirectGuardFailsClosedWithNoPolicy keeps a future struct literal from being
// silently unguarded: "nobody told me what is allowed" must not mean "anything".
func TestRedirectGuardFailsClosedWithNoPolicy(t *testing.T) {
	var reached bool
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached = true
	}))
	defer target.Close()

	// No config and no injected policy, which is what a bare Streamer{} looks like.
	s := &Streamer{}
	c := &http.Client{}
	s.guardRedirects(c)

	redirect, _ := http.NewRequest(http.MethodGet, target.URL+"/second", nil)
	via := []*http.Request{httptest.NewRequest(http.MethodGet, target.URL+"/first", nil)}

	if err := c.CheckRedirect(redirect, via); err == nil {
		t.Fatal("a Streamer with no policy followed a redirect; the guard must fail closed")
	}
	if reached {
		t.Fatal("the guarded client reached the target")
	}
}

// --- FetchOnce ---

// TestFetchOnceAppliesTheMediaURLPolicy keeps the manifest path from becoming a
// policy hole: a playlist fetch is a third party's answer too, and http (unlike
// https) or a loopback host must be refused before anything is sent.
func TestFetchOnceAppliesTheMediaURLPolicy(t *testing.T) {
	s := newTestStreamer(t, nil)
	for _, raw := range []string{
		"http://cdn.example/master.m3u8",  // plain http
		"https://127.0.0.1/master.m3u8",   // loopback
		"https://169.254.169.254/latest/", // cloud metadata
		"file:///etc/passwd",
	} {
		if _, err := s.FetchOnce(context.Background(), raw, nil, 1<<20); err == nil {
			t.Errorf("FetchOnce(%q) returned no error; the media URL policy must refuse it", raw)
		}
	}
}

// TestFetchOnceRejectsADocumentOverTheCap keeps a hostile upstream from making the
// server buffer unboundedly, and refuses rather than truncates: a truncated
// playlist is one with fewer segments, which a player accepts and then fails
// halfway through the film.
func TestFetchOnceRejectsADocumentOverTheCap(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "#EXTM3U\n"+strings.Repeat("x", 4096))
	}))
	defer upstream.Close()

	// The URL policy is injected rather than configured: loopback is refused
	// unconditionally and MEDIA_HOSTS cannot allow-list it, so the size bound is
	// otherwise unreachable from a test. What is under test here is the cap.
	s := newTestStreamer(t, nil)
	WithManifestClient(upstream.Client())(s)
	s.urlOK = func(string) error { return nil }

	_, err := s.FetchOnce(context.Background(), upstream.URL+"/m.m3u8", nil, 1024)
	if err == nil {
		t.Fatal("FetchOnce accepted a document over the cap")
	}
	if !strings.Contains(err.Error(), "exceeds") {
		t.Errorf("err = %v, want it to name the size cap", err)
	}
}

// TestFetchOnceReadsABoundedDocument covers the success path, and that the body it
// returns is the document unchanged (no trailing bytes added, none dropped).
func TestFetchOnceReadsABoundedDocument(t *testing.T) {
	doc := "#EXTM3U\n#EXT-X-VERSION:3\n"
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, doc)
	}))
	defer upstream.Close()

	s := newTestStreamer(t, nil)
	WithManifestClient(upstream.Client())(s)
	s.urlOK = func(string) error { return nil }

	body, err := s.FetchOnce(context.Background(), upstream.URL+"/m.m3u8", nil, 1<<20)
	if err != nil {
		t.Fatalf("FetchOnce: %v", err)
	}
	if string(body) != doc {
		t.Errorf("body = %q, want %q", body, doc)
	}
}

// TestFetchOnceReplaysThePeekedByte guards the other direction of the size cap: a
// document exactly at the cap is accepted and complete, not silently short.
func TestFetchOnceAcceptsADocumentExactlyAtTheCap(t *testing.T) {
	doc := "#EXTM3U\n" + strings.Repeat("s", 100)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, doc)
	}))
	defer upstream.Close()

	s := newTestStreamer(t, nil)
	WithManifestClient(upstream.Client())(s)
	s.urlOK = func(string) error { return nil }

	body, err := s.FetchOnce(context.Background(), upstream.URL+"/m.m3u8", nil, int64(len(doc)))
	if err != nil {
		t.Fatalf("FetchOnce: %v", err)
	}
	if len(body) != len(doc) {
		t.Errorf("read %d bytes, want exactly %d", len(body), len(doc))
	}
}

func TestFetchSampleSendsDefaultAcceptHeader(t *testing.T) {
	var gotAccept, gotRange string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAccept = r.Header.Get("Accept")
		gotRange = r.Header.Get("Range")
		w.Header().Set("Content-Range", "bytes 0-3/1024")
		w.WriteHeader(http.StatusPartialContent)
		_, _ = io.WriteString(w, "ftyp")
	}))
	defer upstream.Close()

	s := newTestStreamer(t, nil)
	WithManifestClient(upstream.Client())(s)
	s.urlOK = func(string) error { return nil }

	body, size, err := s.FetchSample(context.Background(), upstream.URL+"/clip.mp4", nil)
	if err != nil {
		t.Fatalf("FetchSample: %v", err)
	}
	if gotAccept != "*/*" {
		t.Errorf("Accept = %q, want */*", gotAccept)
	}
	if gotRange == "" || size != 1024 || string(body) != "ftyp" {
		t.Errorf("got range=%q size=%d body=%q", gotRange, size, string(body))
	}
}

func TestProxyStreamHeaderSanitizationAndRetryCancellation(t *testing.T) {
	t.Run("downgrades HTML upstream with nosniff", func(t *testing.T) {
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = io.WriteString(w, "<html><script>alert(1)</script></html>")
		}))
		defer upstream.Close()
		s := newTestStreamer(t, nil)
		rec := httptest.NewRecorder()
		if err := s.ProxyStream(rec, httptest.NewRequest(http.MethodGet, "/api/stream/proxy", nil), upstream.URL+"/m.mkv", StreamOptions{Filename: "Film.mkv"}); err != nil {
			t.Fatalf("ProxyStream: %v", err)
		}
		if rec.Header().Get("Content-Type") != "application/octet-stream" || rec.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("headers = %v", rec.Header())
		}
	})

	t.Run("relays allowed media content types unchanged", func(t *testing.T) {
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", r.URL.Query().Get("ct"))
			_, _ = io.WriteString(w, "payload")
		}))
		defer upstream.Close()
		s := newTestStreamer(t, nil)
		for _, ct := range []string{
			"video/x-matroska", "video/mp4", "video/mp2t",
			"application/vnd.apple.mpegurl", "application/x-mpegURL",
			"application/dash+xml", "application/octet-stream", "video/webm; codecs=vp9",
		} {
			rec := httptest.NewRecorder()
			u := upstream.URL + "/m.mkv?ct=" + url.QueryEscape(ct)
			if err := s.ProxyStream(rec, httptest.NewRequest(http.MethodGet, "/api/stream/proxy", nil), u, StreamOptions{Filename: "m.mkv"}); err != nil {
				t.Fatalf("ProxyStream(%s): %v", ct, err)
			}
			if got := rec.Header().Get("Content-Type"); !strings.EqualFold(got, ct) {
				t.Errorf("Content-Type for %q = %q", ct, got)
			}
		}
	})

	t.Run("download sets attachment, octet-stream, and nosniff", func(t *testing.T) {
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "video/mp4")
			_, _ = io.WriteString(w, "payload")
		}))
		defer upstream.Close()
		s := newTestStreamer(t, nil)
		rec := httptest.NewRecorder()
		if err := s.ProxyStream(rec, httptest.NewRequest(http.MethodGet, "/api/stream/proxy?download=1", nil), upstream.URL+"/Film.mp4", StreamOptions{
			Download: true, Filename: "Film.mp4", ContentType: "video/mp4",
		}); err != nil {
			t.Fatalf("ProxyStream: %v", err)
		}
		if rec.Header().Get("Content-Type") != "application/octet-stream" ||
			!strings.HasPrefix(rec.Header().Get("Content-Disposition"), "attachment") ||
			rec.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("download headers = %v", rec.Header())
		}
	})

	t.Run("safeMediaContentType fallback table", func(t *testing.T) {
		for in, want := range map[string]string{
			"video/mp4": "video/mp4", "application/vnd.apple.mpegurl": "application/vnd.apple.mpegurl",
			"text/html; charset=utf-8": "application/octet-stream", "image/svg+xml": "application/octet-stream",
			"": "application/octet-stream", "application/json": "application/octet-stream",
			`video/mp4; codecs="avc1.4d401f"`: `video/mp4; codecs="avc1.4d401f"`,
		} {
			if got := safeMediaContentType(in); got != want {
				t.Errorf("safeMediaContentType(%q) = %q, want %q", in, got, want)
			}
		}
	})

	t.Run("doWithRetry stops promptly on client cancellation", func(t *testing.T) {
		var attempts atomic.Int32
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			attempts.Add(1)
			if hj, ok := w.(http.Hijacker); ok {
				if conn, _, err := hj.Hijack(); err == nil {
					_ = conn.Close()
					return
				}
			}
			w.WriteHeader(http.StatusInternalServerError)
		}))
		defer upstream.Close()

		s := newTestStreamer(t, func(c *config.Config) {
			c.ProxyRetryCount = 3
			c.ProxyRetryDelay = 200 * time.Millisecond
		})
		ctx, cancel := context.WithCancel(context.Background())
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, upstream.URL+"/m.mkv", nil)
		go func() {
			time.Sleep(20 * time.Millisecond)
			cancel()
		}()
		start := time.Now()
		_, err := s.doWithRetry(req)
		if err == nil || !strings.Contains(err.Error(), "cancel") || attempts.Load() != 1 || time.Since(start) > 500*time.Millisecond {
			t.Errorf("cancel retry: err=%v attempts=%d elapsed=%v", err, attempts.Load(), time.Since(start))
		}
	})
}

func TestFetchSampleTruncationPolicyAndFetchOnceFinalURL(t *testing.T) {
	t.Run("FetchSample truncates 200 OK body to 2 MiB while keeping Content-Length", func(t *testing.T) {
		const fullSize = (2 << 20) + 4096
		payload := bytes.Repeat([]byte("A"), fullSize)
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/big":
				w.Header().Set("Content-Length", strconv.Itoa(fullSize))
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write(payload)
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		defer upstream.Close()

		s := newTestStreamer(t, nil)
		WithManifestClient(upstream.Client())(s)
		s.urlOK = func(string) error { return nil }

		body, size, err := s.FetchSample(context.Background(), upstream.URL+"/big", nil)
		if err != nil {
			t.Fatalf("FetchSample 200 OK: %v", err)
		}
		if len(body) != 2<<20 || size != fullSize {
			t.Errorf("len(body)=%d size=%d, want %d / %d", len(body), size, 2<<20, fullSize)
		}
		if _, _, err := s.FetchSample(context.Background(), upstream.URL+"/missing", nil); err == nil {
			t.Error("FetchSample 404 succeeded")
		}

		// Policy rejection.
		s.urlOK = func(string) error { return errors.New("blocked by SSRF policy") }
		if _, _, err := s.FetchSample(context.Background(), upstream.URL+"/big", nil); err == nil {
			t.Error("FetchSample bypassed URL policy")
		}
	})

	t.Run("FetchOnceWithURL returns post-redirect final URL", func(t *testing.T) {
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/start.m3u8" {
				http.Redirect(w, r, "/final/master.m3u8", http.StatusFound)
				return
			}
			_, _ = io.WriteString(w, "#EXTM3U\n")
		}))
		defer upstream.Close()

		s := newTestStreamer(t, nil)
		WithManifestClient(upstream.Client())(s)
		s.urlOK = func(string) error { return nil }

		body, finalURL, err := s.FetchOnceWithURL(context.Background(), upstream.URL+"/start.m3u8", nil, 1024)
		if err != nil {
			t.Fatalf("FetchOnceWithURL: %v", err)
		}
		if string(body) != "#EXTM3U\n" || finalURL != upstream.URL+"/final/master.m3u8" {
			t.Errorf("got body=%q finalURL=%q", string(body), finalURL)
		}
	})
}

// A name that resolves to a private address passes the URL policy, which only sees the
// name, so both clients have to refuse the connection itself.
func TestNoClientConnectsToAPrivateAddress(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	var accepted atomic.Int32
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			accepted.Add(1)
			conn.Close()
		}
	}()
	_, port, _ := net.SplitHostPort(listener.Addr().String())
	target := "https://localhost:" + port + "/segment.ts"

	s := NewStreamer(testConfig(), nil)
	if err := s.ValidateMediaURL(target); err != nil {
		t.Skipf("the URL policy refuses the name already: %v", err)
	}
	rec := httptest.NewRecorder()
	if err := s.ProxyStream(rec, httptest.NewRequest(http.MethodGet, "/", nil), target, StreamOptions{}); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusBadGateway {
		t.Errorf("status = %d, want 502", rec.Code)
	}
	if _, err := s.FetchOnce(t.Context(), target, nil, 1024); !errors.Is(err, config.ErrMediaURLNotAllowed) {
		t.Errorf("FetchOnce error = %v, want the policy error", err)
	}
	if n := accepted.Load(); n != 0 {
		t.Errorf("%d connections reached the private address", n)
	}
}
