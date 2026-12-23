// Package proxy provides the HTTP reverse-proxy streaming engine.
// This is the core module that fixes all download/streaming stability issues.
package proxy

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/jmoiron/sqlx"

	"geekmovievault/internal/config"
	"geekmovievault/internal/httputil"
)

// StreamOptions configures a single proxy stream operation.
type StreamOptions struct {
	Download    bool   // true = Content-Disposition: attachment
	Filename    string // filename for downloads
	ContentType string // fallback content type
	LogID       int    // download_logs.id for byte tracking (0 = skip)

	// Headers are the provider's own request headers for this stream — a Referer,
	// a User-Agent, a Cookie — supplied per stream by the caller that resolved it.
	//
	// They are per-stream rather than per-process because they come from the
	// bundle that produced the URL, and because the SAME process serves streams
	// from several providers whose headers are not interchangeable. They are
	// replayed only towards a host the media URL policy allows: see
	// gateUpstreamHeaders for why that check is the last line of defence and not
	// decoration.
	Headers map[string]string

	// Range is the byte range to request upstream, already validated and
	// normalised by the caller. Empty means "no Range header".
	Range string
}

// Streamer manages upstream HTTP connections and proxies content to clients.
type Streamer struct {
	client *http.Client
	db     *sqlx.DB
	// config is kept for the manifest path, which applies the media URL policy
	// itself (ProxyStream's caller has already done so by the time it runs).
	config     *config.Config
	bufPool    sync.Pool
	chunkSize  int
	retryCount int
	retryDelay time.Duration

	// maxStreams is the capacity of the in-flight stream semaphore. It is the
	// only real bound on how much work this process will take on at once.
	maxStreams int
	// streams is the semaphore itself: a buffered channel of size maxStreams.
	streams chan struct{}

	// fetchClient issues manifest reads (see FetchOnce). It is separate from
	// client because a manifest read is short and bounded and must not hold a
	// stream slot: a player that opens a master playlist plus five variants would
	// otherwise consume six of them.
	fetchClient *http.Client

	// stallTimeout is how long a transfer may make no forward progress before it
	// is torn down. Set from streamStallTimeout by NewStreamer; a field so the
	// tests can drive the teardown in milliseconds instead of waiting out the
	// production window.
	stallTimeout time.Duration

	// mediaHostOK reports whether the media URL policy allows replaying the
	// provider's request headers to this host. It is a field (assigned from the
	// config in NewStreamer) so the tests can drive both branches of the header
	// gate against a loopback upstream, which the real policy — quite
	// correctly — refuses to allow-list. See gateUpstreamHeaders.
	mediaHostOK func(host string) error
	// urlOK is the media URL policy FetchOnce applies before fetching a manifest.
	//
	// It is a field for the same reason mediaHostOK is: the real policy refuses
	// loopback and plain http unconditionally, so a test of the manifest path's
	// *other* behaviour (the size cap, the header gate, the replayed byte) cannot
	// reach an httptest server through it. Production installs
	// cfg.ValidateMediaURL here and nothing else; a nil value fails closed.
	urlOK func(string) error
	// credWarnOnce keeps the "withheld headers" message to one line per process
	// instead of one per request: a policy mismatch makes *every* stream fail the
	// same way, and a per-request log would bury the one line that matters.
	credWarnOnce sync.Once

	// Metrics
	ActiveSessions atomic.Int64
	// RejectedStreams counts requests turned away by the semaphore, which is
	// the signal that the upstream is over capacity.
	RejectedStreams atomic.Int64
	// OverReleases counts releaseStream calls that found no slot to return. It
	// must stay at zero; a non-zero value means the semaphore is over-subscribed
	// and the concurrency cap above is no longer a cap.
	OverReleases atomic.Int64
}

// NewStreamer creates a proxy streamer with optimized HTTP transport.
func NewStreamer(cfg *config.Config, db *sqlx.DB, opts ...StreamerOption) *Streamer {
	transport := &http.Transport{
		MaxIdleConns:        cfg.ProxyMaxConns,
		MaxIdleConnsPerHost: 100,
		MaxConnsPerHost:     200,
		IdleConnTimeout:     cfg.ProxyIdleTimeout,
		TLSHandshakeTimeout: 10 * time.Second,
		// Cap the time to first response headers. Without it a black-holed
		// upstream connection stays open and occupies a stream slot forever.
		ResponseHeaderTimeout: 30 * time.Second,
		// Try HTTP/2. Provider CDNs are HTTPS origins and streams are long-lived,
		// so multiplexing many streams over a single TCP connection removes a
		// large share of handshake/TLS cost and idle-connection churn.
		ForceAttemptHTTP2: true,
		// Refuses a host that resolves to a private address: the URL policy only sees
		// the name. Both clients below use it.
		DialContext: config.GuardedDial(nil),
		// Disable compression — video content is already compressed.
		DisableCompression: true,
		// Allow more time for reading response bodies.
		ExpectContinueTimeout: 1 * time.Second,
	}

	maxStreams := cfg.ProxyMaxConcurrentStreams
	if maxStreams < 1 {
		maxStreams = 1
	}

	s := &Streamer{
		db:         db,
		config:     cfg,
		chunkSize:  cfg.ProxyChunkSize,
		retryCount: cfg.ProxyRetryCount,
		retryDelay: cfg.ProxyRetryDelay,
		// The single place the credential gate reads its policy from, so the
		// handler (which validated the URL) and the proxy (which is the last hop
		// before the secret goes out) cannot drift apart.
		mediaHostOK: cfg.MediaHostAllowed,
		// cfg.ProxyMaxConns only ever sized the *idle* pool; it never refused
		// work. The semaphore below is what actually caps concurrency, and it is
		// acquired before the (chunk-sized) buffer is taken from the pool.
		maxStreams:   maxStreams,
		streams:      make(chan struct{}, maxStreams),
		stallTimeout: streamStallTimeout,
		// The pool stores *[]byte, not []byte. Putting a bare slice into a
		// sync.Pool boxes it into an interface, which allocates on every single
		// Put - on the hot path of every stream, for the one buffer size that
		// was supposed to avoid allocation. A pointer-sized value does not.
		bufPool: sync.Pool{
			New: func() any {
				buf := make([]byte, cfg.ProxyChunkSize)
				return &buf
			},
		},
	}

	// Both clients are built here rather than in the literal above because each
	// one has to carry the redirect policy, and that policy needs the Streamer
	// that is being built (see guardRedirects).
	//
	// No timeout on the client level — per-request control is by context, because
	// a legitimate stream can run for hours.
	s.client = &http.Client{Transport: transport, Timeout: 0}
	s.guardRedirects(s.client)

	// Manifest reads use their own client so a playlist fetch never holds a stream
	// slot. It is a field rather than a package global so a test can point it at an
	// httptest server: the policy refuses loopback, so no test can reach a local
	// upstream through the real client.
	s.fetchClient = &http.Client{Transport: transport.Clone(), Timeout: 0}
	s.guardRedirects(s.fetchClient)

	for _, opt := range opts {
		opt(s)
	}
	return s
}

// StreamerOption customises a Streamer after construction. It exists for tests:
// the manifest client is otherwise built from the same transport, and a test that
// needs a local upstream has to supply its own.
type StreamerOption func(*Streamer)

// WithManifestClient replaces the client used for manifest reads (FetchOnce).
//
// Production never sets it. It is the seam that lets a playback test drive an
// httptest upstream, which the media URL policy correctly refuses to reach.
//
// The redirect guard is re-installed on the replacement. An injected client is
// otherwise a hole in exactly the policy this package exists to enforce: the
// guard reads s.ValidateMediaURL at call time, so it follows whatever policy the
// caller installed rather than the one NewStreamer started with.
func WithManifestClient(c *http.Client) StreamerOption {
	return func(s *Streamer) {
		s.fetchClient = c
		s.guardRedirects(c)
	}
}

// WithHTTPClient replaces the client that streams bytes (ProxyStream).
//
// Production never sets it. Like WithManifestClient it exists so a playback test can
// reach an httptest TLS server, whose certificate the production transport does not
// — and should not — trust. The redirect guard is re-installed for the same
// reason.
func WithHTTPClient(c *http.Client) StreamerOption {
	return func(s *Streamer) {
		s.client = c
		s.guardRedirects(c)
	}
}

// WithURLPolicy replaces the policy FetchOnce applies to a manifest URL.
//
// Production never sets it: the real policy is cfg.ValidateMediaURL, which refuses
// loopback and plain http unconditionally so that no configuration can open a hole
// to the container network. This exists only so a test can reach a loopback
// upstream to exercise the *other* behaviour of FetchOnce — its size cap, its
// header gate, the body it returns.
func WithURLPolicy(f func(string) error) StreamerOption {
	return func(s *Streamer) { s.urlOK = f }
}

// WithHostPolicy replaces the host policy the header gate consults.
//
// Same rationale as WithURLPolicy, and the same production value: cfg.MediaHostAllowed.
func WithHostPolicy(f func(string) error) StreamerOption {
	return func(s *Streamer) { s.mediaHostOK = f }
}

// guardRedirects installs a redirect policy that re-applies the media URL policy
// on every hop.
//
// Without it, ValidateMediaURL only ever saw the FIRST URL. net/http follows up to
// ten redirects by default and re-applies the request's headers to each new host,
// so one 302 from an allowed CDN was enough to reach a refused address: measured
// through FetchOnce, a redirector answering `Location: http://127.0.0.1:…`
// returned the internal body with a 200 while ValidateMediaURL refused that same
// loopback URL outright. From inside the container that is the cloud metadata
// service, any RFC1918 host, and this app's own 127.0.0.1:8080 — with the
// provider's Referer and Cookie riding along.
//
// The sidecar closes the identical hole the identical way (sidecar/src/
// fetch-guard.js: `redirect: "manual"` plus its own re-validating follow loop,
// because "undici's default is redirect: follow, which validates only the first
// hop"). This is the Go half of that rule.
//
// It fails CLOSED: a Streamer with no policy installed refuses to follow anything,
// so a future struct literal is not silently unguarded.
func (s *Streamer) guardRedirects(c *http.Client) {
	c.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= maxRedirects {
			return fmt.Errorf("stopped after %d redirects", maxRedirects)
		}
		if err := s.ValidateMediaURL(req.URL.String()); err != nil {
			return err
		}
		return nil
	}
}

// maxRedirects bounds a redirect chain. net/http's default is 10; naming it here
// makes the ceiling explicit rather than an inherited detail.
const maxRedirects = 10

// ProxyStream fetches content from upstreamURL and streams it to the client.
// This is the core function that replaces the Python StreamingResponse(iter_content()).
//
// Key improvements over the Python implementation:
//   - io.CopyBuffer for zero-copy streaming with native back-pressure
//   - sync.Pool for buffer reuse (no GC pressure)
//   - Retry mechanism with exponential backoff
//   - Async DB log updates via goroutine
//   - Request context propagation for clean cancellation
func (s *Streamer) ProxyStream(w http.ResponseWriter, r *http.Request, upstreamURL string, opts StreamOptions) error {
	// --- Concurrency semaphore (first thing, before any resource is taken) ---
	//
	// Every stream below holds an upstream connection *and* a PROXY_CHUNK_SIZE
	// buffer for the whole transfer. With no bound, a handful of clients looping
	// /api/stream/proxy can pin hundreds of megabytes of buffers plus hundreds of
	// upstream sockets and get the process OOM-killed. Waiting is friendlier than
	// rejecting outright, but it must not block forever either, so we combine a
	// short wait with a hard 503 + Retry-After.
	if err := s.acquireStream(w, r, opts); err != nil {
		return err
	}
	defer s.releaseStream()

	s.ActiveSessions.Add(1)
	defer s.ActiveSessions.Add(-1)

	// writeUpstreamError writes a proper error response when the upstream fetch fails
	// before any streaming headers/status have been written. At these points nothing
	// has been sent to the wire yet, so it is safe to set headers and call WriteHeader
	// (via httputil.ErrorCode). Returning nil afterwards prevents the caller from writing
	// a second status — and, critically, prevents net/http's implicit WriteHeader(200)
	// from emitting an empty 200 with only the timing middleware's header attached.
	// The Content-Disposition carries the resolved filename so clients/logs can still
	// identify the media even when the source is unavailable.
	writeUpstreamError := func(status int, msg string) {
		if opts.Filename != "" {
			w.Header().Set("Content-Disposition", contentDisposition("attachment", opts.Filename))
		}
		httputil.ErrorCode(w, status, httputil.CodeUpstreamUnavailable, msg)
	}

	// Build upstream request with the client's context for automatic cancellation.
	ctx := r.Context()
	upReq, err := http.NewRequestWithContext(ctx, "GET", upstreamURL, nil)
	if err != nil {
		writeUpstreamError(http.StatusBadGateway, "Video kaynağına ulaşılamadı, lütfen tekrar deneyin")
		return nil
	}

	// Replay the provider's own headers — but only towards a host the media URL
	// policy allows. See gateUpstreamHeaders for why this is the last line of
	// defence and not decoration.
	s.gateUpstreamHeaders(upReq, opts.Headers)
	// Go's net/http omits Accept by default, which causes Cloudflare-fronted
	// media CDNs (e.g. shegu.net / febbox) to answer HTTP 403.
	if upReq.Header.Get("Accept") == "" {
		upReq.Header.Set("Accept", "*/*")
	}

	// Forward a Range header for seek support. opts.Range is already validated by
	// the caller; the request header is used as a fallback so a plain MP4 passthrough
	// keeps working for a browser that seeks.
	if opts.Range != "" {
		upReq.Header.Set("Range", opts.Range)
	} else if rng := r.Header.Get("Range"); rng != "" {
		upReq.Header.Set("Range", rng)
	}

	// Execute upstream request with retry.
	resp, err := s.doWithRetry(upReq)
	if err != nil {
		writeUpstreamError(http.StatusBadGateway, "Video kaynağına ulaşılamadı, lütfen tekrar deneyin")
		return nil
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		writeUpstreamError(http.StatusBadGateway, "Video kaynağına ulaşılamadı, lütfen tekrar deneyin")
		return nil
	}

	// --- Build response headers ---
	h := w.Header()

	// Tell Nginx not to buffer this streaming response.
	h.Set("X-Accel-Buffering", "no")
	h.Set("Accept-Ranges", "bytes")

	// X-Content-Type-Options: nosniff on every response from this endpoint.
	//
	// This proxy answers on the application's *own* origin, so anything the
	// browser is willing to treat as a document, it treats as a first-party
	// page. nosniff is what stops the browser from deciding the type itself for
	// a response that declares something inert (the download path declares
	// application/octet-stream; a "video" that is really an HTML error page
	// would otherwise be sniffed into text/html and rendered here). It is set in
	// Go rather than left to the nginx security-headers snippet because the
	// backend port is also published on 127.0.0.1 for debugging — a direct
	// client gets the Go response, not nginx's.
	h.Set("X-Content-Type-Options", "nosniff")

	// Forward size/range metadata from upstream.
	if v := resp.Header.Get("Content-Length"); v != "" {
		h.Set("Content-Length", v)
	}
	if v := resp.Header.Get("Content-Range"); v != "" {
		h.Set("Content-Range", v)
	}
	if v := resp.Header.Get("Last-Modified"); v != "" {
		h.Set("Last-Modified", v)
	}
	if v := resp.Header.Get("ETag"); v != "" {
		h.Set("ETag", v)
	}

	if opts.Download {
		h.Set("Content-Type", "application/octet-stream")
		h.Set("Content-Disposition", contentDisposition("attachment", opts.Filename))
	} else {
		h.Set("Content-Disposition", contentDisposition("inline", opts.Filename))
		// Playback: relay the upstream's type only when it is one of the media
		// types, and otherwise declare bytes. The upstream is a third party and
		// this response is same-origin, so a reflected text/html (or
		// application/xhtml+xml, or image/svg+xml) is rendered by the browser
		// inside our origin: the HttpOnly session cookie cannot be read by
		// script, but it is *sent* on every same-origin request, which is all a
		// same-origin attacker needs (session riding — CSRF with the victim's
		// privileges, from a page the victim never left our site to reach).
		// See config.IsMediaContentType for the exact allow-list.
		//
		// The body may be read here, so the replacement is threaded back into
		// resp.Body: see playbackContentType for why the first byte matters.
		ct, body := playbackContentType(resp.Header.Get("Content-Type"), opts.ContentType, resp.Body)
		resp.Body = body
		h.Set("Content-Type", ct)
	}

	// Determine status code: 206 for partial content, 200 for full.
	status := resp.StatusCode

	// --- Stream content with zero-copy buffer pool ---
	// Type-assert with the comma-ok form. A bare `.([]byte)` would panic — and
	// therefore crash the whole process, not just the request — if anything ever
	// put a different type into the pool. The buffer is a per-request resource
	// worth 256 KB, so a defensive alloc is cheaper than a DoS.
	bufPtr, _ := s.bufPool.Get().(*[]byte)
	buf := []byte(nil)
	if bufPtr != nil {
		buf = *bufPtr
	}
	if cap(buf) < s.chunkSize {
		buf = make([]byte, s.chunkSize)
	}
	buf = buf[:s.chunkSize]
	// Hand the pointer back, not the slice, so the Put does not allocate.
	defer func() { s.bufPool.Put(&buf) }()

	w.WriteHeader(status)

	written, copyErr := s.copyStream(w, r, resp.Body, buf)

	// Async DB log update — uses background context since request context may be done.
	if opts.LogID > 0 && written > 0 {
		go s.updateDownloadLog(opts.LogID, written)
	}

	if copyErr != nil {
		// A client disconnect is normal for streaming — don't treat as error.
		// Anything the classifier could not attribute to the viewer (an
		// unclassified errno, a context cancellation that may be our own upstream
		// timeout) is logged with a neutral message on purpose: "the client
		// disconnected" is a claim about the viewer, and a wrong claim here sends
		// the on-call engineer to the wrong system.
		if isClientDisconnect(copyErr) {
			log.Printf("proxy: connection ended after %d bytes (log_id=%d): %v", written, opts.LogID, copyErr)
			return nil
		}
		// Upstream read failure (or anything else): the viewer's connection is fine
		// and the provider is at fault, so this has to reach the error log.
		return fmt.Errorf("stream copy: %w", copyErr)
	}

	return nil
}

// streamStallTimeout is how long a transfer may make *no* forward progress
// before the proxy tears it down.
//
// The semaphore slot is held for the whole of io.CopyBuffer, and neither the
// server's WriteTimeout nor the body read is bounded: WriteTimeout is 0 because a
// legitimate stream runs for hours. That left the slot in the hands of whoever
// stopped consuming it. `curl --limit-rate 1` against /api/stream/proxy is enough
// — 64 such clients take every slot and every later request gets a 503, for as
// long as they feel like reading.
//
// Thirty seconds is the window, not a rate: a slow but healthy client keeps making
// progress (each write moves bytes, and the timer resets on every one), so this
// only fires when *nothing at all* moves. A viewer pulling even a few kB/s
// through a 256 KB chunk still completes a copy step well inside the window, while
// a socket that has stopped being drained makes no progress at all — the copy is
// parked in Write and never reaches the next Read.
const streamStallTimeout = 30 * time.Second

// stallError reports that the progress watchdog gave up, so the log can say what
// actually happened instead of leaving a bare "read on closed response body".
type stallError struct {
	timeout time.Duration
	written int64
	err     error
}

func (e *stallError) Error() string {
	return fmt.Sprintf("no stream progress for %v after %d bytes: %v", e.timeout, e.written, e.err)
}

func (e *stallError) Unwrap() error { return e.err }

// copyStream is io.CopyBuffer with a stall watchdog.
//
// The watchdog watches the copy loop rather than the network: progress is a byte
// read from the upstream *or* a byte written to the viewer, and the transfer is
// only killed when neither happens for stallTimeout. Watching both directions is
// what covers both failure modes — an upstream that stops sending (parked in Read)
// and a viewer that stops reading (parked in Write) — with one rule, and it cannot
// fire on a merely slow-but-alive connection.
//
// Tearing the transfer down needs two nudges, because the copy may be parked on
// either side: closing the body unblocks a pending Read, and expiring the write
// deadline unblocks a pending Write. The deadline is always cleared afterwards, so
// the keep-alive connection is not left poisoned for the next request.
//
// The watchdog goroutine is always joined before returning, so a stream cannot leak
// one.
func (s *Streamer) copyStream(w http.ResponseWriter, r *http.Request, body io.ReadCloser, buf []byte) (int64, error) {
	timeout := s.stallTimeout
	if timeout <= 0 {
		timeout = streamStallTimeout
	}

	progress := make(chan struct{}, 1)
	finished := make(chan struct{})
	var stalled atomic.Bool

	var watchdog sync.WaitGroup
	watchdog.Add(1)
	go func() {
		defer watchdog.Done()
		timer := time.NewTimer(timeout)
		defer timer.Stop()
		for {
			select {
			case <-finished:
				return
			case <-r.Context().Done():
				// The viewer is gone; net/http is already unwinding the transfer.
				return
			case <-progress:
				if !timer.Stop() {
					select {
					case <-timer.C:
					default:
					}
				}
				timer.Reset(timeout)
			case <-timer.C:
				stalled.Store(true)
				_ = body.Close()
				// A deadline in the past, so a Write that is already blocked
				// returns immediately instead of at the end of time. Errors are
				// ignored on purpose: a ResponseWriter that cannot do deadlines
				// (a recorder, a wrapper) simply does not get this nudge.
				_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(-time.Second))
				return
			}
		}
	}()

	written, err := io.CopyBuffer(
		progressWriter{dst: w, progress: progress},
		progressReader{src: body, progress: progress},
		buf,
	)

	close(finished)
	watchdog.Wait()

	// Undo the deadline we set, and only if we set it: a server-level
	// WriteTimeout must survive a stream this proxy did not have to kill.
	if stalled.Load() {
		_ = http.NewResponseController(w).SetWriteDeadline(time.Time{})
		if err != nil {
			return written, &stallError{timeout: timeout, written: written, err: err}
		}
	}
	return written, err
}

// progressWriter reports a tick after every write that moved bytes.
type progressWriter struct {
	dst      io.Writer
	progress chan<- struct{}
}

func (p progressWriter) Write(b []byte) (int, error) {
	n, err := p.dst.Write(b)
	if n > 0 {
		// Non-blocking: a tick is a hint that the transfer is alive, and a full
		// channel already carries that information.
		select {
		case p.progress <- struct{}{}:
		default:
		}
	}
	return n, err
}

// progressReader reports a tick after every read that returned bytes. It
// deliberately does not expose the body as a ReadCloser: only the caller closes
// the real body, and the copy must see a plain Reader so io.CopyBuffer cannot
// take a WriteTo fast path that bypasses the instrumentation.
type progressReader struct {
	src      io.Reader
	progress chan<- struct{}
}

func (p progressReader) Read(b []byte) (int, error) {
	n, err := p.src.Read(b)
	if n > 0 {
		select {
		case p.progress <- struct{}{}:
		default:
		}
	}
	return n, err
}

// gateUpstreamHeaders attaches the provider's request headers to an upstream
// request, but only when the media URL policy allows that host.
//
// The headers are what the provider's CDN uses to decide the request is
// legitimate: a Referer naming the page the link came from, that site's
// User-Agent, sometimes a Cookie tied to a session. They are not a shared secret
// in the way the old panel's signature pair was, but they are still the thing that
// says "this request came from a browser on the provider's own site", and the host
// they would be sent to comes out of a scraper bundle's answer. Sent to an
// attacker-chosen host they are a working session identifier handed over on the
// first request.
//
// The handler already validated the resolved URL (config.ValidateMediaURL), so on
// the normal path this is a second, independent check on the same policy — and the
// only one that actually holds the values. If the two ever disagree (a new caller,
// a policy change, a redirect to another host), the conservative answer has to be
// the one that does not send them.
//
// It deliberately does not refuse the request: the caller already decided this URL
// is fetchable, and turning a policy mismatch into a 502 here would change the
// failure mode for every stream at once. What it does is make the mismatch
// impossible to miss — an upstream that answers 403 without the Referer otherwise
// looks exactly like an expired link.
func (s *Streamer) gateUpstreamHeaders(req *http.Request, headers map[string]string) {
	if len(headers) == 0 {
		return
	}
	host := ""
	if req.URL != nil {
		host = req.URL.Hostname()
	}
	// A nil policy means "no policy was installed", and the answer to "may I send
	// the provider's headers?" when nobody told me is "no". NewStreamer is the only
	// constructor, so this is unreachable in production; it exists so that a future
	// struct literal fails closed instead of open.
	if s.mediaHostOK != nil && s.mediaHostOK(host) == nil {
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		return
	}
	s.credWarnOnce.Do(func() {
		log.Printf("proxy: withholding provider headers for host %q — the media URL "+
			"policy does not allow it. Playback will fail with 403 until "+
			"MEDIA_HOSTS covers the provider's CDN hosts.", host)
	})
}

// fallbackContentType is what an upstream type we are not willing to relay is
// replaced with. application/octet-stream is inert: with nosniff also set, the
// browser saves the bytes instead of rendering them, and the *download* path
// already uses exactly this type (with attachment), so nothing about the
// download route changes.
const fallbackContentType = "application/octet-stream"

// safeMediaContentType returns raw when it is a type the browser must be allowed
// to treat as a media document, and application/octet-stream otherwise.
//
// There is deliberately no "fall back to the type we guessed from the file
// extension" branch: the rule is a single allow-list with one inert replacement,
// so what leaves this function is predictable and there is no second path a
// hostile type could be routed through. octet-stream (with the nosniff above)
// means the bytes are saved, never rendered — which is the right outcome for a
// response that turned out not to be a video at all.
func safeMediaContentType(raw string) string {
	if config.IsMediaContentType(raw) {
		return raw
	}
	return fallbackContentType
}

// segmentContentType is what an MPEG-TS segment is declared as when the upstream
// mislabels it as text/html.
const segmentContentType = "video/mp2t"

// mpegTSSyncByte is the first byte of every MPEG-TS packet. A Transport Stream is
// a sequence of 188-byte packets that each begin with 0x47, so a body that starts
// with it really is one — which is the whole point of looking.
const mpegTSSyncByte = 0x47

// playbackContentType decides the Content-Type of a playback response, reading at
// most one byte of the body when it has to.
//
// The rule is config.IsMediaContentType plus exactly one substitution, and the
// substitution exists because of a measured fact: the provider's CDN serves
// MPEG-TS segments with `.html` in the path and `Content-Type: text/html` on the
// response, and the bytes start with 0x47. Relaying `text/html` would make the
// bytes a *document* on our own origin — the session-riding primitive the
// allow-list exists to stop — while refusing them outright breaks playback of
// every title that provider has.
//
// So: an upstream type the allow-list accepts is relayed unchanged. `text/html`
// is the one type that gets a second look, and only the body decides: a 0x47 first
// byte is declared video/mp2t and everything else falls through to
// application/octet-stream, where nosniff makes the browser save rather than render
// it. Any other refused type takes the octet-stream path with no sniffing at all —
// widening the exception beyond text/html is how a hostile host would get its bytes
// declared as video.
//
// The body is returned so the caller can stream it: reading one byte has already
// consumed it from the network, and dropping that byte would corrupt every segment.
func playbackContentType(upstreamType, fallbackType string, body io.ReadCloser) (string, io.ReadCloser) {
	if config.IsMediaContentType(upstreamType) {
		return upstreamType, body
	}
	if upstreamType == "" {
		if config.IsMediaContentType(fallbackType) {
			return fallbackType, body
		}
		return fallbackContentType, body
	}
	if !strings.EqualFold(mediaTypeOf(upstreamType), "text/html") {
		return fallbackContentType, body
	}
	first, rest, err := peekOne(body)
	if err != nil || first != mpegTSSyncByte {
		return fallbackContentType, rest
	}
	return segmentContentType, rest
}

// mediaTypeOf lower-cases a Content-Type and drops its parameters.
func mediaTypeOf(raw string) string {
	if i := strings.IndexByte(raw, ';'); i >= 0 {
		raw = raw[:i]
	}
	return strings.TrimSpace(raw)
}

// peekOne reads a single byte and returns a body that replays it.
//
// bufio.Reader would be the obvious implementation and is what the rest of this
// package uses, but it returns a *bufio.Reader, whose buffer is allocated per call
// — and this runs for every segment of every stream. A one-byte io.MultiReader
// wrapper costs one small alloc and no readahead, which is the right trade for a
// check that reads exactly one byte.
func peekOne(body io.ReadCloser) (byte, io.ReadCloser, error) {
	var one [1]byte
	n, err := io.ReadFull(body, one[:])
	if n == 0 {
		return 0, body, err
	}
	return one[0], &prefixedBody{first: one[:n], rest: body}, nil
}

// prefixedBody is a body whose first bytes were already consumed.
type prefixedBody struct {
	first []byte
	rest  io.ReadCloser
}

func (p *prefixedBody) Read(b []byte) (int, error) {
	if len(p.first) > 0 {
		n := copy(b, p.first)
		p.first = p.first[n:]
		return n, nil
	}
	return p.rest.Read(b)
}

func (p *prefixedBody) Close() error { return p.rest.Close() }

// FetchOnce reads a whole upstream document into memory, bounded.
//
// It exists for playlists: a manifest has to be parsed and rewritten before it can
// be sent, so it cannot be streamed through to the client. Everything about it
// mirrors the byte path — the same header gate, the same media URL policy — because
// a playlist is just as much a third party's answer as a segment is, and the two
// paths must not disagree about who may be asked for what.
//
// It does NOT take a stream slot. A manifest is a bounded read of at most maxBytes
// and it is fetched before any bytes are streamed, so charging it against the
// streaming semaphore would make one viewer's master-plus-five-variants consume six
// slots and turn a healthy player into a 503.
//
// maxBytes is a hard cap, enforced as the body is read rather than from
// Content-Length: a chunked response has no length to check, and a hostile one can
// simply lie about it. Exceeding the cap is an error, not a truncation — a
// truncated playlist is a playlist with fewer segments, which the player accepts
// and then fails mysteriously halfway through a film.
// ValidateMediaURL applies the media URL policy to one URL.
//
// The handler calls this before it proxies anything, and FetchOnce calls it before
// it reads a manifest, so both sides ask the same object the same question. Keeping
// it here rather than having the handler read *config directly is what lets a test
// reach a loopback upstream through the seam (WithURLPolicy) instead of weakening
// the production policy.
//
// A Streamer with neither an injected policy nor a config fails closed: "nobody
// told me what is allowed" is answered with "nothing".
func (s *Streamer) ValidateMediaURL(rawURL string) error {
	if s.urlOK != nil {
		return s.urlOK(rawURL)
	}
	if s.config != nil {
		return s.config.ValidateMediaURL(rawURL)
	}
	return errors.New("proxy: no media URL policy installed")
}

func (s *Streamer) FetchOnce(ctx context.Context, rawURL string, headers map[string]string, maxBytes int64) ([]byte, error) {
	body, _, err := s.FetchOnceWithURL(ctx, rawURL, headers, maxBytes)
	return body, err
}

// FetchOnceWithURL behaves like FetchOnce and additionally returns the final
// post-redirect URL so an HLS rewriter can resolve relative playlist entries
// against the host that actually served the playlist.
func (s *Streamer) FetchOnceWithURL(ctx context.Context, rawURL string, headers map[string]string, maxBytes int64) ([]byte, string, error) {
	if err := s.ValidateMediaURL(rawURL); err != nil {
		return nil, "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, "", err
	}
	s.gateUpstreamHeaders(req, headers)
	// Go's net/http omits Accept by default, which causes Cloudflare-fronted
	// playlist CDNs (e.g. shegu.net / febbox) to answer HTTP 403.
	if req.Header.Get("Accept") == "" {
		req.Header.Set("Accept", "*/*")
	}

	resp, err := s.fetchClient.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, "", fmt.Errorf("upstream answered HTTP %d", resp.StatusCode)
	}
	if maxBytes <= 0 {
		maxBytes = 1 << 20
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, "", err
	}
	if int64(len(body)) > maxBytes {
		return nil, "", fmt.Errorf("upstream document exceeds %d bytes", maxBytes)
	}
	finalURL := rawURL
	if resp.Request != nil && resp.Request.URL != nil {
		finalURL = resp.Request.URL.String()
	}
	return body, finalURL, nil
}

// doWithRetry executes the HTTP request with configurable retry logic.
func (s *Streamer) doWithRetry(req *http.Request) (*http.Response, error) {
	var lastErr error
	for attempt := 0; attempt <= s.retryCount; attempt++ {
		if attempt > 0 {
			delay := s.retryDelay * time.Duration(attempt)
			log.Printf("proxy: retry attempt %d/%d after %v", attempt, s.retryCount, delay)

			// sleepCtx, not time.After. time.After's timer is only collected when
			// it fires, so when the context wins the race the timer stays armed in
			// the runtime's timer heap for the full backoff. That is one leaked timer
			// per abandoned stream — the same abandoned-stream burst whose slots
			// this loop is already trying to release quickly — and the same pattern is
			// fixed in the catalogue client (internal/catalog/tmdb.go sleepCtx)
			// precisely because it showed up under load.
			if err := sleepCtx(req.Context(), delay); err != nil {
				return nil, fmt.Errorf("upstream retry aborted: %w", err)
			}
		}

		resp, err := s.client.Do(req)
		if err == nil {
			if resp.StatusCode < 500 {
				return resp, nil
			}
			// Server error — close body and retry.
			resp.Body.Close()
			lastErr = fmt.Errorf("HTTP %d", resp.StatusCode)
			continue
		}
		// A cancelled/expired context is terminal: retrying cannot help. The
		// request context is cancelled when the viewer closes the tab or seeks
		// away, and this loop used to treat that exactly like a transport
		// error — so 64 abandoned streams each sat in 1s+2s+3s of backoff,
		// holding their semaphore slots for six seconds after the client was
		// gone. That is 64 slots past the 3s streamAcquireTimeout, i.e. real
		// viewers getting 503 because people who left kept their place in the
		// queue. The same check, in the same place, guards the catalogue client
		// (internal/catalog/tmdb.go do, which returns on ctx.Err before retrying).
		if ctxErr := req.Context().Err(); ctxErr != nil {
			return nil, fmt.Errorf("upstream request cancelled: %w", ctxErr)
		}
		if errors.Is(err, config.ErrMediaURLNotAllowed) {
			return nil, err // a refused address stays refused
		}
		lastErr = err
	}
	return nil, fmt.Errorf("upstream request failed after %d attempts: %w", s.retryCount+1, lastErr)
}

// RecordBytes adds to a download_logs row and marks it complete.
//
// Exported because the playlist path needs it too: a rewritten playlist is
// served by the handler rather than through ProxyStream, so it has no byte count
// of its own — but its row must still be closed, or a play that produced a
// playlist is indistinguishable in the dashboard from one that never transferred
// anything. Called with 0 for HLS, deliberately: the segment bytes arrive on a
// different route that carries no user or title to attribute them to, and
// inventing a number would be worse than the honest zero.
//
// A no-op for logID 0, which is what a play without `download=1` passes.
func (s *Streamer) RecordBytes(logID int, bytesWritten int64) {
	if logID <= 0 {
		return
	}
	s.updateDownloadLog(logID, bytesWritten)
}

// updateDownloadLog updates the download log in a background goroutine.
func (s *Streamer) updateDownloadLog(logID int, bytesWritten int64) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	_, err := s.db.ExecContext(ctx,
		"UPDATE download_logs SET bytes_transferred = bytes_transferred + ?, completed = 1 WHERE id = ?",
		bytesWritten, logID)
	if err != nil {
		log.Printf("proxy: failed to update download log %d: %v", logID, err)
	}
}

// streamAcquireTimeout is how long a request may wait for a free stream slot
// before being rejected. Long enough to absorb ordinary burstiness (a page
// opening several segments at once), short enough that a saturated server fails
// fast instead of piling up goroutines.
const streamAcquireTimeout = 3 * time.Second

// acquireStream takes a slot from the concurrency semaphore, or writes a
// 503 + Retry-After and returns an error when the server is at capacity.
//
// 503 (not 429) is deliberate: the client did nothing wrong, the server is
// simply full. Retry-After tells well-behaved clients — and nginx — when to come
// back instead of hammering the endpoint and deepening the overload.
func (s *Streamer) acquireStream(w http.ResponseWriter, r *http.Request, opts StreamOptions) error {
	select {
	case s.streams <- struct{}{}:
		return nil
	default:
	}

	timer := time.NewTimer(streamAcquireTimeout)
	defer timer.Stop()

	select {
	case s.streams <- struct{}{}:
		return nil
	case <-timer.C:
		s.RejectedStreams.Add(1)
		log.Printf("proxy: over capacity (limit=%d active=%d), rejecting request for %s",
			s.maxStreams, s.ActiveSessions.Load(), r.URL.Path)
		w.Header().Set("Retry-After", "2")
		if opts.Filename != "" {
			w.Header().Set("Content-Disposition", contentDisposition("attachment", opts.Filename))
		}
		httputil.ErrorCode(w, http.StatusServiceUnavailable, httputil.CodeServerBusy, "Sunucu şu anda yoğun, lütfen kısa süre sonra tekrar deneyin")
		return errOverCapacity
	case <-r.Context().Done():
		// Client gave up while queueing; nothing was written, so just return.
		return r.Context().Err()
	}
}

// releaseStream returns a semaphore slot.
//
// The default arm is not "be lenient", it is a counter. releaseStream is deferred
// exactly once per successful acquireStream, so an empty channel here means the
// invariant is broken — a slot was returned that was never taken, or returned twice.
// The second case is worse than useless: the channel now hands out a free slot that
// no stream is paying for, so the number of in-flight upstream connections stops
// being bounded by ProxyMaxConcurrentStreams, which is the entire purpose of the
// semaphore. Swallowing the signal silently is how that bound would be lost with
// nothing anywhere saying so.
func (s *Streamer) releaseStream() {
	select {
	case <-s.streams:
	default:
		n := s.OverReleases.Add(1)
		log.Printf("proxy: released a stream slot that was not held (occurrence %d); "+
			"the concurrency cap of %d can now be exceeded", n, s.maxStreams)
	}
}

// errOverCapacity signals that the concurrency semaphore was saturated.
var errOverCapacity = errors.New("proxy: at stream capacity")

// sleepCtx sleeps unless the context is done first, and reports which happened.
//
// A *time.Timer that is stopped and never drained is the whole reason this exists
// instead of time.After: time.After allocates a timer the runtime only reclaims
// when it fires, so a context that wins the race leaves it armed. Under the load
// that matters here — viewers closing tabs during a retry backoff — that is one
// stranded timer per abandoned stream, and they are held in the same runtime that
// is trying to hand the slot back.
func sleepCtx(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// contentDisposition builds a Content-Disposition header value with both a plain
// ASCII "filename" and an RFC 5987/6266 "filename*".
//
// The previous implementation put the same url.PathEscape()d value into both
// slots. Two problems followed from that:
//   - browsers do NOT percent-decode the quoted-string form of "filename", so
//     "Batman Begins.mkv" was written to disk as "Batman%20Begins.mkv";
//   - PathEscape leaves non-ASCII bytes raw, which is invalid inside an HTTP
//     quoted-string, so Turkish titles produced mojibake or a dropped filename.
//
// mime.FormatMediaType handles the quoting/ASCII-only rules of the plain form
// (it will itself switch to filename* if handed non-ASCII, which is why the
// fallback is pre-transliterated), and we append filename* ourselves so modern
// clients still receive the original UTF-8 name.
//
// Exported because the HLS handler answers playlists itself rather than through
// ProxyStream: a playlist is rewritten, not streamed, so it builds its own
// response and must use the same filename rules as the byte path.
func ContentDisposition(disposition, filename string) string {
	return contentDisposition(disposition, filename)
}

func contentDisposition(disposition, filename string) string {
	ascii := mime.FormatMediaType(disposition, map[string]string{
		"filename": asciiFallbackFilename(filename),
	})
	encoded := rfc5987Escape(filename)
	if encoded == "" {
		return ascii
	}
	return fmt.Sprintf("%s; filename*=UTF-8''%s", ascii, encoded)
}

// asciiFallbackFilename transliterates a filename down to printable ASCII for
// the legacy "filename" parameter. Clients that do not understand filename*
// (older Safari, some download managers) need *something* usable; returning the
// raw Turkish name here would produce a mojibake file name on those clients.
func asciiFallbackFilename(s string) string {
	var sb strings.Builder
	sb.Grow(len(s))
	for _, r := range s {
		switch {
		case r < 0x20 || r == 0x7f:
			// control characters -> nothing
		case r < 0x80:
			sb.WriteRune(r)
		default:
			// Best-effort fold of the characters that actually show up in this
			// catalogue; anything else becomes a plain underscore rather than
			// disappearing, so names stay distinguishable.
			if rep, ok := asciiFold[r]; ok {
				sb.WriteString(rep)
			} else {
				sb.WriteByte('_')
			}
		}
	}
	out := strings.TrimSpace(sb.String())
	if out == "" {
		out = "download"
	}
	return out
}

// asciiFold maps non-ASCII letters to their closest ASCII equivalent.
var asciiFold = map[rune]string{
	'ç': "c", 'Ç': "C", 'ğ': "g", 'Ğ': "G", 'ı': "i", 'İ': "I",
	'ö': "o", 'Ö': "O", 'ş': "s", 'Ş': "S", 'ü': "u", 'Ü': "U",
	'â': "a", 'Â': "A", 'î': "i", 'Î': "I", 'û': "u", 'Û': "U",
	'é': "e", 'É': "E", 'è': "e", 'È': "E", 'á': "a", 'Á': "A",
	'ó': "o", 'Ó': "O", 'ú': "u", 'Ú': "U", 'í': "i", 'Í': "I",
	'ñ': "n", 'Ñ': "N", 'ý': "y", 'Ý': "Y", 'ô': "o", 'ë': "e",
}

// rfc5987Escape percent-encodes a UTF-8 string for the filename* parameter
// (RFC 8187), keeping only unreserved characters verbatim.
//
// The spec would also allow "&", "+", "|" and a few others, but they are exactly
// the characters that naive downstream parsers (and shell-based download
// helpers) mishandle, so everything outside ALPHA/DIGIT/"-._~" is escaped.
// Encoding more than strictly required is always legal.
func rfc5987Escape(s string) string {
	const safe = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-._~"
	var sb strings.Builder
	sb.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if strings.IndexByte(safe, c) >= 0 {
			sb.WriteByte(c)
		} else {
			sb.WriteString(fmt.Sprintf("%%%02X", c))
		}
	}
	return sb.String()
}

// isClientDisconnect checks if the error is caused by a client disconnecting.
//
// It used to match on substrings of err.Error() ("broken pipe", "connection
// reset", ...), which is fragile: the wording is platform- and Go-version
// dependent, and it silently classifies any unknown error as a normal
// disconnect, hiding genuine upstream failures from the logs. Typed checks
// (errors.Is / errors.As) are exact and version-proof.
//
// The direction of the failing syscall is what separates the two cases, so it is
// checked *before* the errors.Is tests. ProxyStream copies with a single
// io.CopyBuffer from the upstream body into the response writer, so:
//
//   - Op == "read" is a failure of the upstream connection. The provider's CDN
//     closed mid-stream; the viewer did nothing and cannot be told to fix
//     anything. Classifying it as a client disconnect logged "client
//     disconnected after N bytes" for a provider outage, which sends whoever is
//     on call looking at the wrong system for hours.
//   - Op == "write" is the response writer refusing the bytes: the client is
//     gone (closed tab, seek, lost connection).
//
// A bare syscall errno with no OpError cannot be attributed and is reported as a
// disconnect: that is the historical behaviour, and callers treat it as an
// expected end of a stream rather than as a failure to escalate.
func isClientDisconnect(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		// The request context is cancelled when the client goes away (net/http
		// cancels it on disconnect) — but also when our own upstream timeout
		// fires, so this stays classified with the viewer: it is the pre-existing
		// contract and the copy is already over either way.
		return true
	}
	// Direction first, before errors.Is: errors.Is matches the wrapped errno for
	// *any* operation, so checking it earlier makes the Op test below dead code
	// and every read-side reset look like a viewer problem.
	var netErr *net.OpError
	if errors.As(err, &netErr) && netErr.Op == "read" {
		return false
	}
	// Broken pipe / connection reset by peer, at any depth of the error chain.
	if errors.Is(err, syscall.EPIPE) || errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.ECONNABORTED) {
		return true
	}
	if errors.As(err, &netErr) && netErr.Op == "write" {
		return true
	}
	return false
}

// DetectContentType returns a content type based on the file extension of the
// URL's last path segment.
//
// The previous implementation substring-matched the *whole* URL for ".mkv" and
// friends, so a query string or a directory name that merely mentions an
// extension decided the type: "/.mkv-dir/real.mp4" and "/video.mp4?next=x.mkv"
// were both reported as Matroska, and the client then saved the wrong file
// extension. Only the real extension of the final segment is meaningful.
func DetectContentType(rawURL string) string {
	ext := ""
	if u, err := url.Parse(rawURL); err == nil {
		ext = strings.ToLower(path.Ext(u.Path))
	} else {
		p := rawURL
		if i := strings.IndexAny(p, "?#"); i >= 0 {
			p = p[:i]
		}
		ext = strings.ToLower(path.Ext(p))
	}

	switch ext {
	case ".mkv":
		return "video/x-matroska"
	case ".mpd":
		return "application/dash+xml"
	case ".m3u8":
		return "application/vnd.apple.mpegurl"
	case ".webm":
		return "video/webm"
	default:
		return "video/mp4"
	}
}

// DetectExtension returns a file extension for the given content type.
func DetectExtension(contentType string) string {
	switch contentType {
	case "video/x-matroska":
		return ".mkv"
	case "application/dash+xml":
		return ".mpd"
	case "application/vnd.apple.mpegurl":
		return ".m3u8"
	case "video/webm":
		return ".webm"
	default:
		return ".mp4"
	}
}

// FetchSample reads at most the initial 2 MiB even if the CDN ignores
// Range. Report the full object size, never the truncated sample length.
func (s *Streamer) FetchSample(ctx context.Context, raw string, headers map[string]string) ([]byte, int64, error) {
	const limit = 2 << 20
	if err := s.ValidateMediaURL(raw); err != nil {
		return nil, 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return nil, 0, err
	}
	s.gateUpstreamHeaders(req, headers)
	if req.Header.Get("Accept") == "" {
		req.Header.Set("Accept", "*/*")
	}
	req.Header.Set("Range", fmt.Sprintf("bytes=0-%d", limit-1))
	req.Header.Set("Accept-Encoding", "identity")
	resp, err := s.fetchClient.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	size := resp.ContentLength
	switch resp.StatusCode {
	case http.StatusPartialContent:
		_, total, _ := strings.Cut(resp.Header.Get("Content-Range"), "/")
		size, _ = strconv.ParseInt(total, 10, 64)
	case http.StatusOK:
	default:
		return nil, 0, fmt.Errorf("upstream sample HTTP %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit))
	return b, size, err
}
