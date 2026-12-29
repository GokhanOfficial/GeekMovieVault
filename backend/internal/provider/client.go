package provider

// client.go is the transport for the Node sidecar whose wire contract lives in
// sidecar/CONTRACT.md. That file is authoritative: where a comment here and the
// contract disagree, the contract wins.
//
// The security boundary this file enforces is the one types.go documents from
// the other side. A Candidate carries a live, signed CDN URL plus the headers
// the CDN demands, and none of that may leave this process. Two gates stand
// between the sidecar's answer and a Candidate a caller can trust:
//
//   - the sidecar's own filtering (sidecar/src/normalize.js), which drops
//     non-https URLs and every header outside the six-name allow-list, and
//   - this client's re-check with config.ValidateMediaURL plus the same header
//     allow-list.
//
// Both exist on purpose. The sidecar is a separate process reached over the
// compose network; if it is ever misconfigured, downgraded, or replaced by a
// stand-in, the Go side must still refuse a media URL it would not fetch
// itself, because the Go side is the process that puts the provider's
// credentials on the wire (internal/proxy). A single gate on the far side of a
// network hop is a gate that a deployment change can remove without this
// repository noticing.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	"geekmovievault/internal/config"
	"geekmovievault/internal/httputil"
)

// Error taxonomy. Every error this package returns wraps exactly one of these,
// because each maps to a different client-visible answer and a different
// operator reaction:
//
//   - ErrUnavailable: the sidecar could not be reached, answered 5xx, or
//     answered something that is not the contract. "The provider service is
//     down" — the one case where a retry makes sense.
//   - ErrTimeout: a deadline expired (the sidecar's 504, or our own probe
//     budget). Note that a /streams fan-out that runs out of time is NOT this:
//     the contract defines that as a successful partial answer.
//   - ErrSourceGone: the opaque source id is not in the current answer. The
//     handler renders this as 404 "source no longer available"; retrying the
//     same id is pointless.
//   - ErrSourceAmbiguous: the id no longer names ONE stream, but the title still
//     resolves. The handler renders this as 409 `source_stale`; the client's
//     recovery is to refresh the list, not to stop trying. See matchingByIdentity.
//   - ErrBadRequest: a request the sidecar can only reject — an unknown media
//     type, a non-positive id — or one the sidecar already rejected with a
//     `bad_request`-class code. A bug on this side, never retried.
var (
	ErrUnavailable     = errors.New("provider service unavailable")
	ErrTimeout         = errors.New("provider request timed out")
	ErrSourceGone      = errors.New("source no longer available")
	ErrSourceAmbiguous = errors.New("source id names more than one stream")
	ErrBadRequest      = errors.New("provider request rejected")
)

const (
	// defaultBaseURL mirrors config.Load's default. A Client built from a struct
	// literal (a test, an embedder) must not fall back to the empty string, which
	// would fail every request with "unsupported protocol scheme" instead of a
	// usable address.
	defaultBaseURL = "http://provider:8090"

	// defaultTotalBudget mirrors config.Load's default and the sidecar's
	// PROVIDER_TOTAL_BUDGET_SECONDS (sidecar/CONTRACT.md). A zero budget on a
	// hand-built config would become context.WithTimeout(ctx, 0) — an already
	// expired deadline — so every fan-out would fail instantly with no candidates
	// and nothing in the log to explain why.
	defaultTotalBudget = 25 * time.Second

	// clientDeadlineGrace is added to ProviderTotalBudget for the request
	// deadline.
	//
	// The Go side and the sidecar read the SAME configured number, but their
	// timers do not start at the same instant: this client's timer starts when
	// Streams builds its context, before the request is encoded, sent and
	// received, while the sidecar's starts on receipt. A deadline of exactly the
	// budget therefore expires a few milliseconds before the sidecar's own
	// partial answer — produced AT the budget — can arrive, so every fan-out that
	// used its whole budget would be cut down to zero candidates. The grace
	// covers the hop in both directions plus the sidecar's JSON write. It does
	// not weaken the deadline's actual job, which is to stop a sidecar that never
	// answers at all.
	clientDeadlineGrace = 2 * time.Second

	// httpTimeoutMargin sits above the request deadline so http.Client.Timeout is
	// never the thing that fires first. If it did, a budget expiry would surface
	// as a transport error instead of the partial, error-free answer the contract
	// defines, and the handler would report "provider service unavailable" for a
	// service that was merely slow.
	httpTimeoutMargin = 5 * time.Second

	// healthTimeout bounds /healthz and /providers.
	//
	// CONTRACT.md says a slow /streams fan-out does not delay /healthz, so both
	// probes are answered from memory; a probe that takes longer than a few
	// seconds is a wedged socket, not a busy service. Answering "the provider
	// service is down" quickly is the entire reason these methods exist, and
	// borrowing the fan-out budget here would make every health check as slow as
	// the outage it is meant to report.
	healthTimeout = 5 * time.Second

	// maxResponseBytes caps one sidecar response body.
	//
	// The largest legitimate answer is a fan-out of a few candidates per
	// provider — well under a megabyte — so 4 MiB keeps generous headroom while
	// bounding what a wedged or replaced sidecar can make this process buffer.
	// The body is bounded before decoding, so an oversized answer is an error
	// naming the endpoint rather than a partial decode that looks like data.
	maxResponseBytes = 4 << 20 // 4 MiB

	// sidecarFailureProvider labels a Failure this client raised about the
	// provider *service* rather than about one bundle. It never comes from the
	// wire: the sidecar's `failed` entries always name a real provider id, so an
	// operator reading a log can tell a client-side cut-off from a bundle that
	// answered.
	sidecarFailureProvider = "sidecar"
)

// Client is the HTTP client for the provider sidecar.
//
// It holds no session and no per-request state: the sidecar is stateless by
// contract, and everything expensive here is either the network or the sources
// cache. cfg is kept (rather than only the derived policy) because
// config.ValidateMediaURL is the one implementation of the media URL policy and
// it is a method on *Config — a second copy of that policy is exactly the drift
// the config package's comments warn about.
type Client struct {
	baseURL string
	http    *http.Client
	// stream is the transport for StreamsStream, and it is a SEPARATE client
	// because it must have no Timeout at all. http's Timeout covers the whole
	// exchange including reading the body, so the 32 s above would cut a 120 s
	// NDJSON stream mid-answer; the caller's context is that path's only deadline.
	// See stream.go, which is where the decision is argued.
	//
	// It is a field rather than a value built inside StreamsStream so a test can
	// point it at its own server through WithHTTPClient without also giving it a
	// timeout.
	stream *http.Client
	budget time.Duration
	cfg    *config.Config

	// cache is the source cache behind Sources and Resolve. See sources.go for why
	// it exists, what it is keyed by, and why a filtered request bypasses it.
	cacheMu  sync.Mutex
	cacheGen uint64
	cache    map[string]cacheEntry

	// flight collapses concurrent cache misses for one title onto a single
	// fan-out. A fan-out costs a dozen third-party requests and seconds to tens of
	// seconds, so two viewers opening the same title on a cold cache must not
	// double that cost to produce one identical answer. See fanOutOnce.
	flight singleflight.Group

	// now is a field only so tests can advance the clock through a TTL instead of
	// sleeping it out. Every read and write of a cache entry goes through it.
	now func() time.Time
}

// Option customises a Client. The defaults are the production values; the only
// callers that pass one are tests and, for the base URL, an embedder pointing at
// a non-default address.
type Option func(*Client)

// WithHTTPClient replaces the HTTP client. Tests use it to attach the httptest
// server's client, which carries that server's TLS setup.
//
// It replaces BOTH transports. That is what a test wants — one server, one
// client, no real network — but it means the streaming path inherits whatever
// timeout the test passed, so a test driving StreamsStream against httptest must
// pass a client without a Timeout. Replacing only the JSON transport would leave
// the stream's client pointing at production defaults and make StreamsStream
// untestable.
func WithHTTPClient(h *http.Client) Option {
	return func(c *Client) {
		if h != nil {
			c.http = h
			c.stream = h
		}
	}
}

// WithBaseURL replaces the sidecar root. A trailing slash is trimmed so a
// configured "http://provider:8090/" does not produce "//streams".
func WithBaseURL(base string) Option {
	return func(c *Client) {
		if base = strings.TrimSpace(base); base != "" {
			c.baseURL = strings.TrimRight(base, "/")
		}
	}
}

// WithBudget replaces the fan-out budget. It exists for tests that must drive
// the client deadline in milliseconds; production reads the number from config
// so both processes report the same value.
func WithBudget(d time.Duration) Option {
	return func(c *Client) {
		if d > 0 {
			c.budget = d
		}
	}
}

// WithClock replaces the time source, so a test can cross the sources TTL
// without waiting fifteen minutes and without depending on a wall clock.
func WithClock(fn func() time.Time) Option {
	return func(c *Client) {
		if fn != nil {
			c.now = fn
		}
	}
}

// NewClient builds a provider client from configuration.
//
// A nil config is tolerated and treated as the zero value: the URL policy still
// applies its unconditional scheme and address checks, and the defaults above
// keep the client usable. NewClient has no error return because there is nothing
// in it that can fail — a bad address only fails when a request is made, and
// that error is far more useful at the call site than at construction.
func NewClient(cfg *config.Config, opts ...Option) *Client {
	policy := cfg
	if policy == nil {
		// The zero Config has an empty media allow-list, which
		// config.MediaHostPolicy documents as "any public host". The scheme and
		// non-routable-address checks are unconditional, so this is not a
		// permissive policy in the way that matters.
		policy = &config.Config{}
	}

	c := &Client{
		baseURL: defaultBaseURL,
		budget:  defaultTotalBudget,
		cfg:     policy,
		cache:   make(map[string]cacheEntry),
		now:     time.Now,
	}
	if cfg != nil {
		if base := strings.TrimSpace(cfg.ProviderBaseURL); base != "" {
			c.baseURL = strings.TrimRight(base, "/")
		}
		if cfg.ProviderTotalBudget > 0 {
			c.budget = cfg.ProviderTotalBudget
		}
	}
	for _, opt := range opts {
		opt(c)
	}
	if c.budget <= 0 {
		c.budget = defaultTotalBudget
	}
	// Built after the options so WithBudget and WithHTTPClient both take effect:
	// the HTTP timeout is derived from the final budget, and a test-supplied
	// client keeps its own transport.
	if c.http == nil {
		c.http = &http.Client{Timeout: c.requestDeadline() + httpTimeoutMargin}
	}
	if c.stream == nil {
		// No Timeout. See the `stream` field: the caller's context is this path's
		// only deadline. Transport is shared with c.http where the caller supplied
		// one, so connection pooling and TLS settings stay identical.
		c.stream = &http.Client{Transport: c.http.Transport}
	}
	return c
}

// requestDeadline is how long one fan-out may run on this side. See
// clientDeadlineGrace for why it is not exactly the configured budget.
//
// The grace shrinks with the budget so a deliberately tiny budget (a test
// driving the cut-off branch in milliseconds) does not spend two seconds of
// wall time on a hop that in production is a few milliseconds of loopback
// traffic inside one compose network.
func (c *Client) requestDeadline() time.Duration {
	grace := clientDeadlineGrace
	if grace > c.budget {
		grace = c.budget
	}
	return c.budget + grace
}

// StreamRequest is one fan-out request in the sidecar's vocabulary.
//
// MediaType is NOT this project's catalog.MediaType. CONTRACT.md defines the
// wire values as "movie", "series" and "anime"; the sidecar then selects the
// provider pool and translates series/anime into the bundles' "tv" itself. The
// task brief said "movie" | "tv", which is the *bundle* vocabulary, not the
// wire's: sending "tv" is a 400 from /streams. The mapping the handler needs is
// catalog.TypeMovie→"movie", catalog.TypeSerie→"series",
// catalog.TypeAnime→"anime".
type StreamRequest struct {
	// DynamicOrder allows uncapped scans to share cache entries across
	// score changes and exploration permutations of the same pool.
	DynamicOrder bool `json:"-"`
	// Fresh makes Resolve ask the source's provider again instead of answering from the
	// listing cache, after the link it holds was refused upstream.
	Fresh bool `json:"-"`
	// TMDBID is the numeric TMDB id. It is sent as a decimal STRING on the wire
	// because the bundles take the number and nothing else; the sidecar rejects a
	// non-numeric id with 400.
	TMDBID    int
	MediaType string
	// Season and Episode are positive for a series episode and zero/absent for a
	// film.
	Season  int
	Episode int
	// IMDbID is the optional IMDb "tt..." identifier resolved from TMDB. When
	// set, the sidecar forwards it to standard Stremio HTTP stream addons.
	IMDbID string
	// Filter is an optional allow-list of provider ids. An id outside the
	// sidecar's pool for this media type is reported in `failed`, not rejected.
	//
	// A non-empty Filter bypasses the cache in both directions. That is the
	// existing behaviour under its old name, and the reasoning is unchanged: the
	// key is shared by filtered and unfiltered requests, so a cached answer is
	// only safe to reuse if it is always an unfiltered one. A cached narrowed
	// answer served to a wider request would be an incomplete list that looks
	// complete, which is the worse direction because nothing says anything is
	// missing.
	//
	// After P2 the members are the sidecar's NAMESPACED keys
	// (`<manifest_id>-<provider_id>`), because that is what Source.Provider
	// carries. Passing a plain id here matches nothing and reports the whole pool
	// as unavailable, which reads as "this title has no sources".
	Filter []string

	// Order is the server's PREFERENCE, an ordering and not an exclusion:
	// providers it does not name are still asked, after the named ones.
	//
	// It is a separate field from Filter because the two have opposite effects on
	// the cache. Once Go sends its own ordered pool on every request, treating
	// that as a filter would make every request "filtered" and kill the cache
	// outright. Order does not bypass the cache; it is part of the key instead.
	Order []string
	// Exclude skips quarantined providers during general scans only.
	Exclude []string
	// Cap bounds how many providers this request needs. Zero means no cap.
	// It is part of the cache key for the same reason Order is.
	Cap int
}

// Failure is one provider that could not contribute, or one candidate this
// client refused. It mirrors the wire's `failed` entry and is server-side only:
// the client-facing view of a failure is SourcesResult.Missing, which carries
// provider names but no error text.
type Failure struct {
	Provider string `json:"provider"`
	Error    string `json:"error"`
}

// StreamsResult is one fan-out answer.
//
// Partial is not a field: CONTRACT.md defines the wire's `partial` boolean as
// "true whenever failed is non-empty", so deriving it from Failed is exact and
// leaves one source of truth instead of two that can disagree.
type StreamsResult struct {
	// Candidates are the server-side candidates: live URLs and headers included.
	// They must never be serialised into a response body.
	Candidates []Candidate
	Failed     []Failure

	// truncated marks an answer this client cut off itself (a wedged sidecar).
	// Such an answer is not worth caching: caching it would turn one hung
	// request into fifteen minutes of "no sources" for everybody.
	truncated bool
}

// Streams fans out to the sidecar and returns normalised candidates together
// with the providers that failed. A partial result is not an error.
//
// The client applies its own deadline. The sidecar applies one too, and both are
// needed: the sidecar's guarantees an answer within the budget, while the
// client's guarantees that a sidecar which never answers at all cannot pin a Go
// goroutine and, through it, one of the server's request slots.
//
// When the client's own deadline fires, the contract's success path applies: no
// error, and a Failure naming the cut-off. Note that the wire answer is a single
// JSON document, so there is nothing partially decoded to hand back — the
// candidates a viewer can actually use on a slow fan-out are the ones the
// sidecar emits at *its* budget, which is why the client deadline sits slightly
// beyond it (clientDeadlineGrace).
func (c *Client) Streams(ctx context.Context, req StreamRequest) (StreamsResult, error) {
	if err := validateStreamRequest(req); err != nil {
		return StreamsResult{}, err
	}

	deadlineCtx, cancel := context.WithTimeout(ctx, c.requestDeadline())
	defer cancel()

	var wire wireStreamsResponse
	if err := c.doJSON(deadlineCtx, http.MethodPost, "/streams", requestBodyFor(req), &wire); err != nil {
		// The caller's own deadline/cancellation first: a browser tab that went
		// away is not a partial answer, it is an abandoned request, and the
		// handler must not render sources for nobody.
		//
		// THE CONTRACT THIS ENCODES, in one sentence: a caller that wants the
		// partial-answer behaviour must not impose a deadline of its own — the
		// client's configured budget IS the deadline. This branch runs before the
		// cut-off branch below, so a caller deadline that fires first returns a
		// plain context.DeadlineExceeded error, which the /sources handler has no
		// rule for and would render as a 500. That is deliberate for cancellation
		// (the request really is abandoned) and it is why the handler passes
		// r.Context() rather than a second, shorter WithTimeout.
		if ctx.Err() != nil {
			return StreamsResult{}, fmt.Errorf("provider streams: caller context: %w", ctx.Err())
		}
		// The cut-off branch requires BOTH conditions, and each rules out a
		// different misclassification:
		//
		//   - deadlineCtx expired means it was this client's deadline that fired,
		//     not some unrelated timeout (an http.Client.Timeout, a proxy);
		//   - the error is ErrTimeout means the exchange really ran out of time
		//     rather than failing for another reason (a 503 that happened to
		//     arrive in the same millisecond) just as the deadline expired.
		//
		// Reporting a 503 as a partial answer would hide a down service behind an
		// empty shelf.
		if errors.Is(err, ErrTimeout) && errors.Is(deadlineCtx.Err(), context.DeadlineExceeded) {
			// A wedged sidecar. This is a success path by contract: the viewer
			// gets a normal empty list with a partial flag rather than an error
			// page, and the failure names the deadline so the log explains the
			// empty shelf.
			deadline := c.requestDeadline()
			slog.Warn("provider streams cut off by the client deadline", "deadline", deadline, "budget", c.budget)
			return StreamsResult{
				truncated: true,
				Failed: []Failure{{
					Provider: sidecarFailureProvider,
					Error:    fmt.Sprintf("cut off: client deadline (%s)", deadline),
				}},
			}, nil
		}
		return StreamsResult{}, err
	}
	return c.normaliseStreams(wire), nil
}

// liveStreamsRequestBody is the wire body of POST /live/streams.
type liveStreamsRequestBody struct {
	Provider string `json:"provider"`
	ID       string `json:"id"`
}

// LiveStreams asks ONE bundle for the playable streams of ONE live-TV channel.
//
// It is the live counterpart of Streams and exists for the same reason the
// sidecar route does: a channel has no TMDB id. Its id is the bundle's own
// (`tv:channel-1`) and only the bundle that listed it can resolve it, so there is
// no category pool and no fan-out — the caller names the provider (the namespaced
// key a bundle catalogue card was built with) and the id verbatim.
//
// Candidates go through the same normaliseStreams as a title's: the https-only
// media policy, the header allow-list and format inference are one rule, not two.
//
// A bundle that is gone or cannot list streams (404 provider_unavailable) and a
// bundle that threw (502) both arrive as errors. There is no "partial" here: one
// provider either answered or it did not, and the caller reports a channel that
// cannot play rather than an empty list that looks like a channel with no signal.
func (c *Client) LiveStreams(ctx context.Context, providerKey, id string) (StreamsResult, error) {
	providerKey = strings.TrimSpace(providerKey)
	id = strings.TrimSpace(id)
	if providerKey == "" || id == "" || len(id) > 200 {
		return StreamsResult{}, fmt.Errorf("provider live streams: provider and id are required: %w", ErrBadRequest)
	}

	deadlineCtx, cancel := context.WithTimeout(ctx, c.requestDeadline())
	defer cancel()

	var wire wireStreamsResponse
	if err := c.doJSON(deadlineCtx, http.MethodPost, "/live/streams",
		liveStreamsRequestBody{Provider: providerKey, ID: id}, &wire); err != nil {
		return StreamsResult{}, fmt.Errorf("provider live streams %s: %w", providerKey, err)
	}
	return c.normaliseStreams(wire), nil
}

// Health reports whether the sidecar is up and which bundles loaded.
//
// It exists so a caller can answer "the provider service is down" quickly
// instead of waiting out a fan-out budget and reporting "no sources found",
// which are the same thing from the viewer's side and very different from an
// operator's.
func (c *Client) Health(ctx context.Context) (Health, error) {
	probeCtx, cancel := context.WithTimeout(ctx, healthTimeout)
	defer cancel()

	var h Health
	if err := c.doJSON(probeCtx, http.MethodGet, "/healthz", nil, &h); err != nil {
		return Health{}, fmt.Errorf("provider health: %w", err)
	}
	if h.Providers == nil {
		// The field is part of the answer an admin route will render; a nil slice
		// would marshal as null and make an empty provider list look like a
		// missing field.
		h.Providers = []ProviderInfo{}
	}
	return h, nil
}

// Providers lists the sidecar's provider catalogue; CONTRACT.md is explicit
// that this is "what exists", not a health report — use Health for that.
func (c *Client) Providers(ctx context.Context) ([]ProviderInfo, error) {
	probeCtx, cancel := context.WithTimeout(ctx, healthTimeout)
	defer cancel()

	var out providersResponse
	if err := c.doJSON(probeCtx, http.MethodGet, "/providers", nil, &out); err != nil {
		return nil, fmt.Errorf("provider list providers: %w", err)
	}
	if out.Providers == nil {
		out.Providers = []ProviderInfo{}
	}
	return out.Providers, nil
}

// Catalog asks one bundle for one catalogue page.
//
// The answer is the `metas` array VERBATIM, and that is deliberate rather than
// laziness. The sidecar already normalises the two shapes bundles answer with
// (`{metas:[…]}` and a bare array) into the standard Stremio document; the
// mapper from that document to this project's card type lives in
// internal/manifests and is shared with the plain-HTTP catalogue path, so
// decoding here would either duplicate it or need this package to depend on
// manifests. One mapper, one place.
//
// A 404 (`provider_unavailable`) and a 502/504 both arrive as errors, and the
// caller is expected to report the shelf as failed rather than the page: an
// addon that cannot answer a catalogue is a missing row, not a broken home page.
func (c *Client) Catalog(ctx context.Context, providerKey, mediaType, search string, page int) (json.RawMessage, error) {
	providerKey = strings.TrimSpace(providerKey)
	if providerKey == "" {
		return nil, fmt.Errorf("provider catalog: provider key is empty: %w", ErrBadRequest)
	}
	switch mediaType {
	case "movie", "series", "anime":
	default:
		// The same three values /streams takes, and refused for the same reason:
		// "tv" is the bundle vocabulary, and translating it here would hide the
		// caller's mistake.
		return nil, fmt.Errorf("provider catalog: media type %q is not one of movie, series, anime: %w", mediaType, ErrBadRequest)
	}
	if page < 1 {
		page = 1
	}

	deadlineCtx, cancel := context.WithTimeout(ctx, c.requestDeadline())
	defer cancel()

	// A catalogue is a small document, but the bundle behind it is somebody
	// else's scraper and may take its time; the fan-out budget is the wrong
	// bound and the shelf's own context is the right one. requestDeadline is
	// still used as a backstop so a wedged sidecar cannot pin this call forever.
	var answer struct {
		Metas json.RawMessage `json:"metas"`
	}
	if err := c.doJSON(deadlineCtx, http.MethodPost, "/catalog", catalogRequestBody{
		Provider: providerKey,
		Type:     mediaType,
		Search:   search,
		Page:     page,
	}, &answer); err != nil {
		return nil, fmt.Errorf("provider catalog %s: %w", providerKey, err)
	}
	if len(answer.Metas) == 0 {
		// Absent `metas` is an empty shelf, not a failure — the same rule the
		// HTTP path applies to `{metas:[]}`. A null would otherwise reach the
		// decoder and be indistinguishable from `[]`.
		return json.RawMessage("[]"), nil
	}
	return answer.Metas, nil
}

// --- wire types ---

// catalogRequestBody is what POST /catalog expects. `provider` is the
// NAMESPACED key ("<manifest_id>-<provider_id>"), because that is what the
// registry holds after P2 — a bare bundle id matches nothing and reads as
// "this catalogue has no rows".
type catalogRequestBody struct {
	Provider string `json:"provider"`
	Type     string `json:"type"`
	Search   string `json:"search"`
	// Page is 1-based. Bundles paginate by page and the sidecar passes it
	// through; the Go side derives it from a skip count.
	Page int `json:"page"`
}

// Health and ProviderInfo are both the decode target and the answer: the
// contract's /healthz and /providers entries share a shape, and /providers
// simply omits `error`.
type Health struct {
	OK        bool           `json:"ok"`
	Providers []ProviderInfo `json:"providers"`
}

// ProviderInfo describes one bundle.
//
// Error is present only for a bundle that failed to load (CONTRACT.md: "`error`
// is present only when `loaded` is false"), so it is omitted when empty rather
// than written as "".
type ProviderInfo struct {
	ID         string   `json:"id"`
	Loaded     bool     `json:"loaded"`
	Has        []string `json:"has"`
	Categories []string `json:"categories"`
	Error      string   `json:"error,omitempty"`
}

type providersResponse struct {
	Providers []ProviderInfo `json:"providers"`
}

// wireStreamsResponse mirrors the /streams body. `partial` is deliberately not
// decoded: the contract derives it from `failed`, so decoding it too would
// create a second source of truth that can disagree with the list actually
// rendered.
type wireStreamsResponse struct {
	Streams []wireStream `json:"streams"`
	Failed  []Failure    `json:"failed"`
}

// wireStream is one candidate as the sidecar sends it. Format stays a string
// because the client has to reason about an empty or unknown value; it becomes
// a Format only once it has been resolved.
type wireStream struct {
	Provider string            `json:"provider"`
	URL      string            `json:"url"`
	Headers  map[string]string `json:"headers"`
	Quality  string            `json:"quality"`
	Format   string            `json:"format"`
	Lang     string            `json:"lang"`
	// ProviderName is the display name the manifest gave this provider. It is
	// separate from Provider, which is the namespaced working key
	// ("<manifest_id>-<provider_id>") — the key is what the cache, the stats and
	// SourceID all use, and it is not something to show a viewer.
	ProviderName string `json:"provider_name"`
}

// streamsRequestBody is what /streams expects.
//
// ID is a string on the wire (CONTRACT.md: "the numeric TMDB id as a string"),
// and season/episode are omitted for a film rather than sent as 0, matching the
// contract's "0/absent for films".
type streamsRequestBody struct {
	ID        string   `json:"id"`
	Type      string   `json:"type"`
	Season    *int     `json:"season,omitempty"` // sent with every episode: 0 is the specials
	Episode   int      `json:"episode,omitempty"`
	IMDb      string   `json:"imdb,omitempty"`
	Providers []string `json:"providers,omitempty"`
	Order     []string `json:"order,omitempty"`
	Exclude   []string `json:"exclude,omitempty"`
	Cap       int      `json:"cap,omitempty"`
}

// requestBodyFor converts a StreamRequest into the wire body. The caller has
// already been validated, so this cannot produce a body the sidecar would
// reject.
//
// `Filter` goes out as `providers` UNCHANGED. It is already the namespaced key by
// the time it gets here — Source.Provider is that key — so prefixing or stripping
// it in Go would produce a filter that matches nothing.
func requestBodyFor(req StreamRequest) streamsRequestBody {
	var season *int
	if req.Episode > 0 || req.Season > 0 {
		season = &req.Season
	}
	return streamsRequestBody{
		ID:        strconv.Itoa(req.TMDBID),
		Type:      req.MediaType,
		Season:    season,
		Episode:   req.Episode,
		IMDb:      strings.TrimSpace(req.IMDbID),
		Providers: req.Filter,
		Order:     req.Order,
		Exclude:   req.Exclude,
		Cap:       req.Cap,
	}
}

// validateStreamRequest rejects locally what the sidecar would answer 400 to,
// so a programming error on this side is reported as one without spending a
// network round trip — and without a request that looks, in the sidecar's log,
// like real traffic.
func validateStreamRequest(req StreamRequest) error {
	if req.TMDBID <= 0 {
		return fmt.Errorf("provider streams: tmdb id must be positive, got %d: %w", req.TMDBID, ErrBadRequest)
	}
	switch req.MediaType {
	case "movie", "series", "anime":
	default:
		// "tv" is deliberately not accepted: it is the bundle vocabulary, and the
		// contract's gate is movie/series/anime. Mapping it here would hide the
		// caller's mistake behind a silent translation.
		return fmt.Errorf("provider streams: media type %q is not one of movie, series, anime: %w", req.MediaType, ErrBadRequest)
	}
	if req.Season < 0 || req.Episode < 0 {
		return fmt.Errorf("provider streams: season and episode must not be negative (got %d, %d): %w",
			req.Season, req.Episode, ErrBadRequest)
	}
	return nil
}

// --- normalisation ---

// normaliseStreams turns a wire answer into candidates plus failures.
//
// Every rejection is recorded against its provider rather than silently
// dropped: a provider whose whole answer this client refuses must show up as
// missing, or the viewer is left with an empty list and no explanation anywhere.
func (c *Client) normaliseStreams(wire wireStreamsResponse) StreamsResult {
	candidates := make([]Candidate, 0, len(wire.Streams))
	failed := make([]Failure, 0, len(wire.Failed))
	failed = append(failed, wire.Failed...)

	for _, raw := range wire.Streams {
		candidate, reason := c.normaliseCandidate(raw)
		if reason != "" {
			// The URL is rendered as scheme+host+path only: a provider URL can
			// carry a per-session signature in its query, so a log line that
			// included the query would be a working stream URL on disk.
			slog.Warn("provider: rejected a stream candidate",
				"provider", raw.Provider, "url", logSafeURL(raw.URL), "reason", reason)
			failed = append(failed, Failure{Provider: raw.Provider, Error: "candidate rejected: " + reason})
			continue
		}
		candidates = append(candidates, candidate)
	}

	// truncated is derived from the wire, not only from this client's own cutoff.
	//
	// The sidecar stops early on purpose — its budget, or its "enough results"
	// threshold — and says so with a `failed[].error` beginning `cut off:`. That
	// answer is a legitimate partial list, and it must never be cached as though
	// it were complete: a 60-minute TTL (P5) on a list that was cut short turns
	// one slow fan-out into an hour of "these are all the sources".
	//
	// Deliberately a PREFIX match on the wire's fixed strings, and deliberately
	// separate from "any failure": an ordinary provider error means one site did
	// not answer, which is the common case and does not make the list partial in
	// this sense. Treating it as such would disable caching for any title with
	// one broken provider.
	cutOff := false
	for _, f := range failed {
		if strings.HasPrefix(f.Error, "cut off:") {
			cutOff = true
			break
		}
	}

	return StreamsResult{Candidates: candidates, Failed: failed, truncated: cutOff}
}

// normaliseCandidate applies the media URL policy, the header allow-list and
// format inference to one wire candidate. A non-empty reason means it was
// rejected; reason never contains the URL (config's policy messages name at most
// the scheme or the host).
func (c *Client) normaliseCandidate(raw wireStream) (Candidate, string) {
	rawURL := strings.TrimSpace(raw.URL)
	if err := c.cfg.ValidateMediaURL(rawURL); err != nil {
		// This is the same gate internal/handler applies before building a proxy
		// request and internal/proxy re-applies before sending credentials, so
		// there is exactly one definition of "a URL this server may fetch".
		return Candidate{}, err.Error()
	}
	return Candidate{
		Provider: raw.Provider,
		URL:      rawURL,
		Headers:  filterHeaders(raw.Headers),
		Quality:  strings.TrimSpace(raw.Quality),
		Format:   inferFormat(raw.Format, rawURL),
		Lang:     strings.TrimSpace(raw.Lang),
		Display:  strings.TrimSpace(raw.ProviderName),
	}, ""
}

// allowedCandidateHeaders is the same six names sidecar/src/normalize.js keeps,
// mapped to the canonical spelling the contract shows.
//
// The list is duplicated here rather than fetched from the sidecar on purpose:
// it is a security boundary, and a boundary that a compromised or misconfigured
// peer can widen is not a boundary. The canonical spelling matters because
// Candidate.Headers is a plain map that the proxy copies onto an outbound
// request; using the bundle's own spelling would let "user-agent" and
// "User-Agent" both exist in one map, which is one of them being silently
// ignored by whatever reads it.
var allowedCandidateHeaders = map[string]string{
	"user-agent":      "User-Agent",
	"referer":         "Referer",
	"origin":          "Origin",
	"cookie":          "Cookie",
	"accept":          "Accept",
	"accept-language": "Accept-Language",
}

// filterHeaders applies the allow-list and the CR/LF rejection.
//
// A value containing CR or LF is dropped, not the candidate: it is header
// injection into a request the Go proxy sends from its own network position,
// and one hostile header must not be able to throw away the only playable
// source a provider returned. The candidate is still safe with the header gone —
// the header is simply not sent.
//
// The sidecar already drops these (see the same check in its normalize.js).
// Keeping the check here is the same argument as for the URL policy: the header
// is replayed by *this* process, so the refusal has to exist in this process.
func filterHeaders(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for name, value := range in {
		canonical, ok := allowedCandidateHeaders[strings.ToLower(strings.TrimSpace(name))]
		if !ok {
			continue
		}
		if strings.ContainsAny(value, "\r\n") {
			slog.Warn("provider: dropped a candidate header containing CR or LF", "header", canonical)
			continue
		}
		out[canonical] = value
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// inferFormat trusts the sidecar's format and falls back to the path suffix.
//
// The fallback exists because the field is documented as always set but is not
// load-bearing: a candidate with an empty format would otherwise reach the
// proxy as Format(""), and the proxy decides between playlist rewriting and a
// byte range based on this value. Only the path is inspected, not the query:
// the contract strips fragments and keeps the query, and a query that happens
// to contain ".m3u8" is a coincidence, not a media type.
func inferFormat(declared, rawURL string) Format {
	switch Format(strings.ToLower(strings.TrimSpace(declared))) {
	case FormatHLS:
		return FormatHLS
	case FormatMP4:
		return FormatMP4
	}
	if u, err := url.Parse(rawURL); err == nil && strings.HasSuffix(strings.ToLower(u.Path), ".m3u8") {
		return FormatHLS
	}
	return FormatMP4
}

// logSafeURL renders a URL for a log line with the query and fragment removed.
//
// SECURITY: CONTRACT.md records that a provider URL can carry a per-session
// signature in its query (`md5=…`, e.g. on player.example). Scheme, host and
// path identify the CDN and the resource without being replayable, which is the
// most a log line should ever carry. Userinfo is dropped too, since url.Host
// excludes it.
func logSafeURL(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return "<unparsable-url>"
	}
	return u.Scheme + "://" + u.Host + u.Path
}

// --- HTTP plumbing ---

// doJSON performs one sidecar exchange and classifies every failure into the
// package's error taxonomy.
//
// out may be nil for a call whose body is not needed. The response is read with
// a bound and only decoded when the status is 2xx, so an error body is never
// handed to a decoder that would turn it into a zero value which looks like an
// empty success.
func (c *Client) doJSON(ctx context.Context, method, path string, body, out any) error {
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			// Only reachable with a body type that cannot be encoded; the types in
			// this file are plain strings and ints, so this is a programming error.
			return fmt.Errorf("provider %s: encode request: %v", path, err)
		}
		reader = bytes.NewReader(raw)
	}

	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, reader)
	if err != nil {
		return fmt.Errorf("provider %s: build request: %v", path, err)
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return classifyTransportError(path, ctx, err)
	}
	defer resp.Body.Close()

	raw, err := httputil.ReadBounded(resp.Body, maxResponseBytes)
	if err != nil {
		// A deadline can expire between the headers arriving and the body
		// finishing, which surfaces here rather than at Do. Classify it the same
		// way so the caller's partial-answer branch still sees it.
		if ctx.Err() != nil {
			return classifyTransportError(path, ctx, err)
		}
		return fmt.Errorf("provider %s: read response: %w: %v", path, ErrUnavailable, err)
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return classifyStatus(path, resp.StatusCode, raw)
	}

	if out == nil {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		// A 2xx body that does not decode is not "no results": it is a sidecar
		// that is not speaking this contract, and treating it as an empty answer
		// would silently turn every title into "no sources found".
		return fmt.Errorf("provider %s: decode response: %w: %v", path, ErrUnavailable, err)
	}
	return nil
}

// classifyTransportError maps a failure before any HTTP status existed.
//
// A context deadline is ErrTimeout; a caller cancellation is passed through as
// context.Canceled so the caller can tell "we gave up" from "they left"; every
// other transport failure — connection refused, DNS, EOF mid-response — is
// ErrUnavailable, because that is the class a retry or a "provider service is
// down" message is right for.
func classifyTransportError(op string, ctx context.Context, err error) error {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return fmt.Errorf("provider %s: %w: %v", op, ErrTimeout, err)
	}
	if errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled) {
		return fmt.Errorf("provider %s: request cancelled: %w", op, context.Canceled)
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return fmt.Errorf("provider %s: %w: %v", op, ErrTimeout, err)
	}
	return fmt.Errorf("provider %s: %w: %v", op, ErrUnavailable, err)
}

// classifyStatus maps a non-2xx answer through the contract's error-code table.
//
// The body is read best-effort: a 503 from a proxy in front of the sidecar has
// no JSON at all, and CONTRACT.md says that means "service down". The detail
// text is included because it is the sidecar's own short description and is the
// only thing that distinguishes "this provider has no getStreams" from "the
// bundle threw"; it stays server-side.
func classifyStatus(op string, status int, raw []byte) error {
	var body struct {
		Error  string `json:"error"`
		Detail string `json:"detail"`
	}
	_ = json.Unmarshal(raw, &body) // best effort: a non-JSON error body is normal
	detail := strings.TrimSpace(body.Detail)
	withDetail := func(msg string) string {
		if detail == "" {
			return msg
		}
		return msg + ": " + detail
	}

	switch body.Error {
	case "bad_request", "not_found", "method_not_allowed", "payload_too_large":
		// All four are this side's bug per the contract's reaction column; they
		// are collapsed onto ErrBadRequest so a caller never retries one.
		return fmt.Errorf("provider %s: %s: %w", op, withDetail(fmt.Sprintf("%s (HTTP %d)", body.Error, status)), ErrBadRequest)
	case "provider_unavailable":
		// JUDGEMENT CALL. The contract's reaction column says this is "not a
		// transport failure; do not retry; this provider cannot answer this
		// question". None of the four sentinels says exactly that, and the
		// closest is ErrSourceGone: something the caller named is definitively
		// unavailable, and asking again will produce the same answer. It cannot
		// arise from this client's own routes — /healthz and /providers take no
		// provider, and /streams reports per-provider trouble through `failed`
		// rather than an error code — so reaching this branch means a sidecar or
		// contract skew, where a definitive 404 is more honest than a 503 that
		// invites a retry against a provider that will never answer.
		return fmt.Errorf("provider %s: %s: %w", op, withDetail(fmt.Sprintf("provider_unavailable (HTTP %d)", status)), ErrSourceGone)
	case "timeout":
		return fmt.Errorf("provider %s: %s: %w", op, withDetail(fmt.Sprintf("timeout (HTTP %d)", status)), ErrTimeout)
	case "internal_error", "provider_error":
		// provider_error is a 502 from a bundle that threw. This client never
		// asks a single provider a question (that is /catalog and /meta, which it
		// does not call), so on its routes it means the service failed to do the
		// work — the same operator reaction as internal_error.
		return fmt.Errorf("provider %s: %s: %w", op, withDetail(fmt.Sprintf("%s (HTTP %d)", body.Error, status)), ErrUnavailable)
	}

	// No recognised envelope: a proxy in front of the sidecar, or a sidecar that
	// did not speak the contract. Classify by status class.
	if status >= 500 {
		return fmt.Errorf("provider %s: HTTP %d with no contract error body: %w", op, status, ErrUnavailable)
	}
	return fmt.Errorf("provider %s: HTTP %d with no contract error body: %w", op, status, ErrBadRequest)
}
