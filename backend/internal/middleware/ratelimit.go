package middleware

import (
	"log"
	"math"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/time/rate"

	"geekmovievault/internal/httputil"
)

// RateLimit is a token-bucket rate limiter keyed by a caller-supplied key.
//
// It exists because every endpoint it guards is otherwise free to attack:
//   - login: an online password or 2FA-guess attack is bounded only by network
//     latency, which allows millions of attempts per hour from a single host;
//   - search: each call fans out to TMDB under this server's own API key, and
//     /sources fans out further still to a dozen provider sites, so an unbounded
//     loop turns this server into an amplification weapon against third parties
//     using their quota;
//   - streaming: each request opens an upstream connection, so it needs both a
//     per-IP cap and a global cap (the global one lives in proxy.Streamer).
type RateLimit struct {
	perMinute float64
	burst     int

	mu      sync.Mutex
	buckets map[string]*bucket

	// maxBuckets bounds memory. Every distinct key (typically a source IP) gets
	// an entry; without eviction an attacker rotating source addresses — or just
	// a long-lived busy server — grows this map without limit.
	maxBuckets int
	bucketTTL  time.Duration
}

type bucket struct {
	limiter  *rate.Limiter
	lastSeen time.Time
}

// NewRateLimit builds a limiter allowing perMinute requests per key, tolerating
// a short burst, and forgetting keys that have been idle for ttl.
func NewRateLimit(perMinute float64, burst int, ttl time.Duration) *RateLimit {
	if perMinute <= 0 {
		perMinute = 1
	}
	if burst < 1 {
		burst = 1
	}
	if ttl <= 0 {
		ttl = 10 * time.Minute
	}
	return &RateLimit{
		perMinute:  perMinute,
		burst:      burst,
		buckets:    make(map[string]*bucket),
		maxBuckets: 10000,
		bucketTTL:  ttl,
	}
}

// Middleware returns a handler middleware enforcing the limit for one key.
//
// Every response carries X-RateLimit-Limit / X-RateLimit-Remaining, and a
// rejection is a 429 with Retry-After, a machine-readable "rate_limited" code
// and a Turkish message in the same {"detail": ...} body every other error path
// uses — so clients only ever have to parse one error shape.
func (rl *RateLimit) Middleware(key func(*http.Request) string) func(http.Handler) http.Handler {
	limit := int(math.Ceil(rl.perMinute))
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			id := key(r)
			b := rl.get(id)

			w.Header().Set("X-RateLimit-Limit", strconv.Itoa(limit))

			// AllowN is an atomic check-and-consume (rate.Limiter serialises it on
			// an internal mutex), so N concurrent requests racing on one key
			// cannot all observe the same token count and all pass.
			//
			// The token is consumed permanently on purpose: this is a rate limit,
			// not a concurrency permit, so the budget must keep being spent even
			// though the request finished. (Calling Reserve() and then
			// Cancel()-ing the reservation refunds it and disables the limiter.)
			if !b.limiter.AllowN(time.Now(), 1) {
				rl.reject(w, b, id, r, limit)
				return
			}

			w.Header().Set("X-RateLimit-Remaining", strconv.Itoa(max(0, int(b.limiter.Tokens()))))

			next.ServeHTTP(w, r)
		})
	}
}

// reject writes the 429 response with a Retry-After hint.
//
// Retry-After is expressed in whole seconds and never 0: clients (and nginx in
// front of us) treat 0 as "retry immediately", which turns a rate limiter into a
// load generator.
func (rl *RateLimit) reject(w http.ResponseWriter, b *bucket, id string, r *http.Request, limit int) {
	// Tokens() is the current level, so waiting long enough for one token is the
	// correct hint. Never Reserve() here: that would consume budget on behalf of
	// a request we are about to reject.
	wait := time.Duration((1 - b.limiter.Tokens()) / float64(b.limiter.Limit()) * float64(time.Second))
	retryAfter := int(math.Ceil(wait.Seconds()))
	if retryAfter < 1 {
		retryAfter = 1
	}

	w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
	w.Header().Set("X-RateLimit-Limit", strconv.Itoa(limit))
	w.Header().Set("X-RateLimit-Remaining", "0")

	log.Printf("rate_limit blocked key=%s method=%s path=%s retry_after=%ds",
		id, r.Method, r.URL.Path, retryAfter)

	httputil.ErrorCode(w, http.StatusTooManyRequests, httputil.CodeRateLimited,
		"Çok fazla istek gönderildi, lütfen biraz bekleyip tekrar deneyin")
}

// evictHeadroomPct is how much of maxBuckets a forced sweep leaves free, as a
// percentage. A sweep is O(n log n) over the whole map, so sweeping exactly the
// one slot a new key needs would repeat that cost on every request once the map
// is full. Freeing a slice at once amortises one sweep over headroom insertions.
const evictHeadroomPct = 10

// get returns the bucket for id, creating it if necessary and evicting stale
// entries so the map cannot grow without bound.
func (rl *RateLimit) get(id string) *bucket {
	now := time.Now()

	rl.mu.Lock()
	defer rl.mu.Unlock()

	if rl.maxBuckets < 1 {
		// A ceiling of zero would mean "sweep the map on every request", i.e. no
		// limit at all. One bucket is the tightest still-bounded configuration.
		rl.maxBuckets = 1
	}

	if b, ok := rl.buckets[id]; ok {
		b.lastSeen = now
		return b
	}

	if len(rl.buckets) >= rl.maxBuckets {
		// Drop expired keys first: a key idle for a whole TTL has already refilled
		// to its full burst, so forgetting it costs nobody any budget.
		for k, b := range rl.buckets {
			if now.Sub(b.lastSeen) > rl.bucketTTL {
				delete(rl.buckets, k)
			}
		}
		// If that freed nothing, the map is full of *fresh* keys — exactly what an
		// attacker rotating source addresses produces, since every request lands in
		// a brand new bucket. An age threshold can never match those, which is why
		// the previous fallback here (lastSeen before now-bucketTTL/2) evicted
		// nothing at all and let the map grow without bound: the limiter ended up
		// consuming the attacker's memory instead of stopping the attack. Order by
		// lastSeen and drop the genuinely oldest instead, so maxBuckets is a real
		// ceiling.
		if len(rl.buckets) >= rl.maxBuckets {
			headroom := rl.maxBuckets * evictHeadroomPct / 100
			if headroom < 1 {
				headroom = 1
			}
			rl.evictOldestLocked(len(rl.buckets) - rl.maxBuckets + headroom)
		}
	}

	b := &bucket{
		// Convert the per-minute budget into a token refill rate.
		limiter:  rate.NewLimiter(rate.Limit(rl.perMinute/60.0), rl.burst),
		lastSeen: now,
	}
	rl.buckets[id] = b
	return b
}

// evictOldestLocked drops the n least recently seen buckets, keeping the n most
// active ones. rl.mu must be held.
//
// Forcing an eviction costs the affected client its remaining budget (its next
// request finds no bucket and gets a full one), so the victims are the keys with
// the oldest lastSeen: those are the least likely to be mid-request, which keeps
// the blast radius of a memory emergency as small as the ceiling allows.
func (rl *RateLimit) evictOldestLocked(n int) {
	if n <= 0 {
		return
	}
	type entry struct {
		key      string
		lastSeen time.Time
	}
	all := make([]entry, 0, len(rl.buckets))
	for k, b := range rl.buckets {
		all = append(all, entry{key: k, lastSeen: b.lastSeen})
	}
	slices.SortFunc(all, func(a, b entry) int { return a.lastSeen.Compare(b.lastSeen) })
	if n > len(all) {
		n = len(all)
	}
	for _, e := range all[:n] {
		delete(rl.buckets, e.key)
	}
}

// keyPeerSep joins the two halves of a ClientKey bucket key: the address the
// request arrived on and the address the trusted proxy says it came from. It
// cannot occur in an IP literal, so the two halves stay unambiguous.
const keyPeerSep = "|"

// ClientKey derives a rate-limit bucket key from the request's source address.
//
// The key is a PAIR — (peer, client) — never either half alone, and the client
// half is only consulted when trustProxy is set. trustProxy must stay opt-in:
// trusting X-Forwarded-For unconditionally lets any caller pick its own bucket
// by sending a random value, which disables the limiter completely, while behind
// a reverse proxy RemoteAddr is the proxy's address and would collapse every
// user into one shared bucket. So the deployment has to say so explicitly.
//
// Why the peer is part of the key (the TRUST_PROXY=false half of the problem):
// with it off, the key is the peer alone, which behind nginx is the *nginx*
// container — one bucket for the whole site, and RATE_LIMIT_SEARCH_PER_MINUTE=60
// then means "60 searches per minute, site-wide", which a single
// client can deny to everybody for as long as it likes. The fix for that is
// TRUST_PROXY=true; the fix for the *window* in which it is still false is here:
// the key can never be steered away from the socket the request really came in
// on, so a header cannot move a caller into (or out of) another caller's budget.
// Anything reaching the port directly — the loopback debug port in
// docker-compose.yml — is therefore accounted separately from the proxy's own
// traffic instead of being able to spend the proxy's users' budget.
//
// Why the LAST X-Forwarded-For entry and not the first (the TRUST_PROXY=true
// half): the header is a list and every proxy *appends* to it, so the entries to
// the left are whatever the caller sent and the rightmost one is what the
// nearest hop actually observed. Taking the first entry — the previous
// behaviour — handed the key straight to the caller, and a caller that sent a
// different value per request got a brand new bucket per request, driving the
// login limit to zero and the stream limit with it. X-Real-IP is tried before
// XFF at all because it is the single-value header a correctly configured proxy
// *overwrites* (nginx: `proxy_set_header X-Real-IP $remote_addr`), so it cannot
// carry a caller-chosen list even in principle.
func ClientKey(trustProxy bool) func(*http.Request) string {
	// Throttle state for the untrusted-proxy warning, one per key function
	// (router.New builds exactly one, so one process-wide warning stream).
	var lastWarn atomic.Int64

	return func(r *http.Request) string {
		peer := socketIP(r)

		if !trustProxy {
			// A forwarded header on a request whose key is derived from the
			// socket means the deployment is behind a reverse proxy that is not
			// being trusted. That is a real misconfiguration with a silent
			// consequence — every user shares one bucket — and nothing in the
			// configuration or the log would say so. Say it, with the evidence
			// that proves it (the operator's own request), and say it rarely
			// enough not to become a log flood of its own.
			warnUntrustedProxy(&lastWarn, r)
			return peer
		}

		client := proxyAssertedClientIP(r)
		if client == "" || client == peer {
			// No usable proxy header (a direct caller, or a header the proxy
			// did not write): the socket is the only address we have.
			return peer
		}
		return peer + keyPeerSep + client
	}
}

// socketIP extracts the peer address from RemoteAddr, never failing and never
// returning an empty string: an empty key would put unrelated callers in one
// bucket, and a panic here would take the process down.
func socketIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		if r.RemoteAddr == "" {
			return "unknown"
		}
		return r.RemoteAddr
	}
	if host == "" {
		return "unknown"
	}
	return host
}

// proxyAssertedClientIP returns the client address the trusted reverse proxy
// wrote into the request, or "" when there is nothing usable.
func proxyAssertedClientIP(r *http.Request) string {
	// X-Real-IP first: overwritten wholesale by a correctly configured proxy,
	// so it is a single value the proxy controls rather than a list the caller
	// can extend.
	if ip := net.ParseIP(strings.TrimSpace(r.Header.Get("X-Real-IP"))); ip != nil {
		return ip.String()
	}

	// XFF: a list, appended to by every hop. Header.Values keeps the order the
	// lines arrived in, so joining them yields the whole chain and the last
	// non-empty element is the nearest hop's observation — the one address in
	// the header nobody but our own proxy chose. A single-element list is that
	// same value (the proxy overwrote rather than appended) and is used as-is.
	//
	// Anything that is not a parsable IP is skipped rather than trusted, and the
	// scan runs to the END of the chain so a skipped segment does not promote the
	// caller-supplied one before it: a broken proxy chain must degrade to the
	// socket address, not to a value somebody else wrote.
	client := ""
	for _, seg := range strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",") {
		if ip := net.ParseIP(strings.TrimSpace(seg)); ip != nil {
			client = ip.String()
		}
	}
	return client
}

// proxyWarnInterval throttles the TRUST_PROXY=false warning. The condition is
// evaluated per request, so an unthrottled log would turn one misconfigured
// deployment into a log flood — the mirror image of the problem being reported.
const proxyWarnInterval = time.Minute

// warnUntrustedProxy logs, at most once per proxyWarnInterval, that forwarded
// headers are arriving while TRUST_PROXY is off.
//
// Atomic rather than a mutex: this sits on the request path of every limited
// endpoint, and the overwhelming majority of calls must not take a lock just to
// decide to stay quiet.
func warnUntrustedProxy(lastWarn *atomic.Int64, r *http.Request) {
	if r.Header.Get("X-Forwarded-For") == "" && r.Header.Get("X-Real-IP") == "" {
		return
	}
	now := time.Now().UnixNano()
	last := lastWarn.Load()
	if now-last < int64(proxyWarnInterval) {
		return
	}
	if !lastWarn.CompareAndSwap(last, now) {
		return // another goroutine is logging it right now
	}
	log.Printf("WARNING: request carries X-Forwarded-For/X-Real-IP but TRUST_PROXY is off; "+
		"every client is sharing the rate-limit bucket for %s, so every RATE_LIMIT_*_PER_MINUTE "+
		"is now a site-wide budget. Set TRUST_PROXY=true (and make sure nothing but your "+
		"reverse proxy can reach this port).", socketIP(r))
}

// UserOrClientKey buckets a signed-in request by its user, a shared link by its owner
// and everything else by the client key it wraps.
//
// An address is only as good as the proxy chain in front of the app. Behind a
// layer-4 passthrough that opens its own connection to the next hop (an nginx
// stream block in front of a TLS-terminating panel, for one), every visitor
// arrives from 127.0.0.1, and the per-address stream limit becomes one budget for
// the whole site: one viewer seeking through a film throttles everyone else, and
// hls.js treats the resulting 429 as fatal. A session identifies the viewer no
// matter what the network in between does, and it is what the stream routes
// already require. It must run after the auth middleware, which puts the user in
// the context; with no user it is exactly the key it wraps.
func UserOrClientKey(client func(*http.Request) string) func(*http.Request) string {
	return func(r *http.Request) string {
		if u := UserFromContext(r.Context()); u != nil {
			return "user:" + strconv.Itoa(u.ID)
		}
		if link, ok := r.Context().Value(sharedLinkKey).(sharedLink); ok {
			return "user:" + strconv.Itoa(link.user.ID)
		}
		return client(r)
	}
}
