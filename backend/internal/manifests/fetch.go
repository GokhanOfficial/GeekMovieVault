// This file is the download half of the package: one GET of a manifest URL, with
// the manifest host policy applied to the first hop and to every redirect hop,
// an If-None-Match so a 304 costs no body, and a size cap.
//
// Why the policy is reapplied per redirect rather than once to the first URL: the
// same hole was measured in the stream proxy (internal/proxy/streamer.go,
// guardRedirects). net/http follows up to ten redirects by default and re-sends
// the request to each new host, so a manifest URL that answers `Location:
// http://169.254.169.254/latest/meta-data/` returned the metadata body with a
// 200 while ValidateManifestURL refused that same address outright. The guard is
// installed on the client this package owns, and it fails closed.
package manifests

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"geekmovievault/internal/config"
)

const (
	// maxManifestBytes caps one manifest body at 2 MiB.
	//
	// The four seeded manifests are 41 KiB, 6 KiB, 4 KiB and 2 KiB (measured
	// 2026-10-28), so this is a hundredfold headroom over the largest real one. A
	// manifest is a list of ids and filenames; anything past 2 MiB is either not a
	// manifest or is trying to make this process allocate, and the read is bounded
	// while reading so an endless body costs 2 MiB and not the container's memory.
	maxManifestBytes = 2 << 20

	// fetchTimeout bounds one whole fetch, redirects included.
	//
	// It is applied through the caller's context rather than http.Client.Timeout,
	// so a scheduler that has already spent its budget on earlier manifests still
	// wins: with a client timeout the fetch would run to its own 15 s regardless,
	// and the scheduler's deadline would be enforced only after the fact.
	fetchTimeout = 15 * time.Second

	// maxRedirects bounds a redirect chain. net/http's default is 10; naming it
	// here makes the ceiling explicit, and five is enough for the http->https and
	// apex->www hops a real addon uses.
	maxRedirects = 5

	// userAgent identifies this fetcher to the manifest hosts. A stable value is
	// what lets an addon operator see in their logs that these requests are the
	// vault's scheduled polls rather than a browser's.
	userAgent = "geekmovievault-manifest-fetcher/1.0"

	// acceptHeader is what a manifest endpoint should return. text/plain is in the
	// list because raw.githubusercontent.com serves manifest.json as text/plain,
	// and a strict application/json would be a lie about the body either way.
	acceptHeader = "application/json, text/plain"
)

// Fetcher downloads manifests. Its zero value is not usable; NewFetcher installs
// the policies.
type Fetcher struct {
	http *http.Client

	// urlOK is the per-hop policy, held as a field because CheckRedirect is a
	// closure over it. Production always sets cfg.ValidateManifestURL.
	urlOK func(string) error
}

// Option customises a Fetcher or a Syncer. Every option's default is the
// production value; only tests pass one.
type Option func(*options)

// options is the shared knob set, so Fetcher and Syncer take the same ones.
type options struct {
	httpClient *http.Client
	now        func() time.Time
}

// WithHTTPClient replaces the HTTP client, so a test can reach an httptest server
// whose address the production transport would not (and where its certificate would
// not be trusted). The redirect guard is re-installed on whatever client arrives:
// an injected client with its own CheckRedirect would otherwise be a hole in exactly
// the policy this file exists to enforce.
func WithHTTPClient(h *http.Client) Option {
	return func(o *options) {
		if h != nil {
			o.httpClient = h
		}
	}
}

// WithClock replaces the source of "now", so the retry schedule can be tested
// without waiting.
func WithClock(now func() time.Time) Option {
	return func(o *options) {
		if now != nil {
			o.now = now
		}
	}
}

// NewFetcher builds a fetcher bound to cfg's manifest host policy.
func NewFetcher(cfg *config.Config, opts ...Option) *Fetcher {
	if cfg == nil {
		// A nil config gets an empty one, not no policy: an unguarded fetcher is a
		// hole, and an empty Config is documented as "https to any public host", which
		// is the strictest rule this package can express without a list.
		cfg = &config.Config{}
	}
	o := options{}
	for _, opt := range opts {
		opt(&o)
	}

	f := &Fetcher{urlOK: cfg.ValidateManifestURL}
	f.http = o.httpClient
	if f.http == nil {
		f.http = &http.Client{}
	}
	f.guardRedirects()

	return f
}

// guardRedirects installs the per-hop policy on the client.
//
// The bound is `>`, not `>=`, and the difference is one real hop. via holds the
// requests already made, so on the Nth redirect len(via) == N: refusing at
// `>= maxRedirects` refuses the fifth redirect and follows four, which is what
// net/http's own default does (it errors at `>= 10` and its "stopped after 10
// redirects" therefore follows nine). This constant is named for the number of
// hops a real addon may need, so it is the number actually followed.
func (f *Fetcher) guardRedirects() {
	f.http.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) > maxRedirects {
			return fmt.Errorf("stopped after %d redirects", maxRedirects)
		}
		return f.urlOK(req.URL.String())
	}
}

// Fetch downloads one manifest.
//
// etag, when non-empty, is sent as If-None-Match and a 304 returns
// (nil, etag, true, nil) — the new ETag is the old one, because a 304 carries no
// replacement.
//
// The returned body is capped and digested: SHA256 is the digest of exactly the
// bytes returned, so the caller can compare it against last_sha256 without
// re-reading the body.
func (f *Fetcher) Fetch(ctx context.Context, manifestURL string, etag string) (body []byte, newETag string, notModified bool, err error) {
	ctx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, manifestURL, nil)
	if err != nil {
		// redactErr, not the bare error: NewRequestWithContext wraps a parse failure in
		// *url.Error, whose Error() prints the URL it was given — query included.
		return nil, "", false, fmt.Errorf("manifests: fetch %s: build request: %w", redactURL(manifestURL), redactErr(err))
	}
	// The policy is checked here as well as in CheckRedirect. CheckRedirect is
	// only consulted for a *redirect*; without this call the first hop of every
	// fetch would be unchecked whenever the client was injected, and a
	// http.NewRequest failure would be the only gate left.
	if err := f.urlOK(manifestURL); err != nil {
		return nil, "", false, fmt.Errorf("manifests: fetch %s: %w", redactURL(manifestURL), err)
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", acceptHeader)
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}

	resp, err := f.http.Do(req)
	if err != nil {
		// This is the leak that matters most, and it is not hypothetical: a transport
		// failure arrives as a *url.Error, which prints
		// `Get "https://host/manifest.json?token=…": dial tcp …` — the whole request
		// URL, query included. That text travels through SyncOne's fail into
		// manifests.last_error and out of the admin API, so the token would be stored
		// in the database and rendered in the panel. redactErr replaces the URL field
		// with the query-free form; the cause text is kept, because "connection
		// refused" is what makes the failure diagnosable.
		return nil, "", false, fmt.Errorf("manifests: fetch %s: %w", redactURL(manifestURL), redactErr(err))
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotModified {
		return nil, etag, true, nil
	}
	// A body the policy refuses must not be read at all: a redirect the guard
	// already rejected surfaces as an error from Do, but a server that answers the
	// final hop with an error page still gets its body drained and closed, which
	// net/http does on our behalf.
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if carriesQuery(manifestURL) {
			// The snippet is not quoted at all when the URL carries a query, and
			// that is the whole rule: an error page routinely names the request URI
			// it was asked for ("The requested URL /manifest.json?token=… was not
			// found"), and for a private addon that token IS the query. Scrubbing
			// token-shaped substrings out of an arbitrary upstream document is a
			// heuristic any encoding can defeat, so the body is dropped instead and
			// the leak becomes structurally impossible. The status and the
			// query-free URL remain, which is what an operator needs to reproduce
			// the answer with curl.
			return nil, "", false, fmt.Errorf(
				"manifests: fetch %s: HTTP %d (body omitted: the manifest URL carries a query string, and an error page may echo the request URI)",
				redactURL(manifestURL), resp.StatusCode)
		}
		// No query in the URL, so the page has nothing secret to echo: keep the
		// bounded, trimmed snippet. A Cloudflare challenge page is ~5 KiB of HTML,
		// and quoting it whole would put markup in last_error.
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, "", false, fmt.Errorf("manifests: fetch %s: HTTP %d %s",
			redactURL(manifestURL), resp.StatusCode, oneLine(snippet))
	}

	// LimitReader at cap+1: reading exactly cap bytes cannot distinguish "the body
	// is exactly the cap" from "the body is longer and was cut here", and the two
	// need different answers — one is a manifest at the limit, the other is
	// ErrBodyTooLarge. The extra byte is the signal.
	limited := io.LimitReader(resp.Body, maxManifestBytes+1)
	body, err = io.ReadAll(limited)
	if err != nil {
		// A body read fails on the response's side of the connection, but net/http can
		// still wrap it in a *url.Error (a redirect that landed and then broke mid-body
		// does), so the same redaction applies here.
		return nil, "", false, fmt.Errorf("manifests: fetch %s: read body: %w", redactURL(manifestURL), redactErr(err))
	}
	if len(body) > maxManifestBytes {
		return nil, "", false, fmt.Errorf("manifests: %w: %s is over %d bytes", ErrBodyTooLarge, redactURL(manifestURL), maxManifestBytes)
	}

	return body, strings.TrimSpace(resp.Header.Get("ETag")), false, nil
}

// carriesQuery reports whether raw carries a query string or a sensitive
// Stremio config/auth path segment, which is the condition under which Fetch
// refuses to quote an upstream error body.
//
// A URL that does not parse is treated as carrying secrets: the caller cannot
// tell it is clean, and "omit the body" is the only answer that cannot leak.
func carriesQuery(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return true
	}
	if u.RawQuery != "" || u.User != nil {
		return true
	}
	for _, seg := range strings.Split(u.Path, "/") {
		if isSensitivePathSegment(seg) {
			return true
		}
	}
	return false
}

// Digest returns the lowercase hex SHA-256 of a manifest body, in the form the
// manifests table stores.
func Digest(body []byte) string {
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}

// redactErr returns err with any URL it carries reduced to its query-free form.
//
// Why this exists at all: net/http reports almost every failure as a *url.Error,
// and that type's Error() method prints the URL it was handed verbatim. So a fetch
// of "https://addon.example/manifest.json?token=SECRET" that cannot connect produces
//
//	Get "https://addon.example/manifest.json?token=SECRET": dial tcp …: connection refused
//
// and that string is not a log line — it is stored in manifests.last_error by
// SyncOne's failure path and returned to the admin API, i.e. written to the database
// and rendered in the panel. The brief's rule is that a manifest URL's query never
// leaves this package, and a manifest query is exactly where a private addon's token
// lives (that is Stremio's own configure-server convention).
//
// errors.As rather than a string rewrite: matching "?..." in the message would also
// mangle a cause that legitimately contains one (a DNS name with a query-looking
// label), and would miss a URL nested inside a wrapped error. The struct field is
// the thing that actually holds the URL, so it is the thing replaced. ue.URL keeps
// the path — the path is what identifies the manifest, and redactURL preserves it —
// and the wrapped Err is untouched, so errors.Is/As against the cause still work.
//
// A non-*url.Error is returned unchanged: there is no URL to leak.
func redactErr(err error) error {
	if err == nil {
		return nil
	}
	var ue *url.Error
	if !errors.As(err, &ue) {
		return err
	}
	redacted := *ue
	redacted.URL = redactURL(ue.URL)
	return &redacted
}

// oneLine turns an upstream error body into something safe to put in a one-line
// error: the first line, with surrounding whitespace collapsed, and truncated on a
// rune boundary.
//
// The rune boundary is not decoration. These bodies are Turkish error pages as often
// as not ("Bu sayfa bulunamadı"), and a byte-offset cut through the middle of a
// multi-byte rune leaves invalid UTF-8 — which is then quoted into last_error and
// sent to the panel as JSON, where it renders as a replacement character or fails the
// client's decode outright. The same truncation rule as truncateError is reused rather
// than re-derived.
func oneLine(body []byte) string {
	const max = 160
	s := strings.Join(strings.Fields(string(body)), " ")
	if s == "" {
		return "(empty body)"
	}
	if len(s) > max {
		cut := max
		for cut > 0 && !utf8Boundary(s, cut) {
			cut--
		}
		return strconv.Quote(s[:cut]) + "…"
	}
	return strconv.Quote(s)
}
