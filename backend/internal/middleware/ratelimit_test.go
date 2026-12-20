package middleware

import (
	"context"
	"encoding/json"
	"geekmovievault/internal/models"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

func okHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "ok")
	})
}

// TestRateLimitRejectsTheRequestAfterTheBudget is the core protection.
//
// Every endpoint the limiter guards is otherwise free to attack: login (online
// password/2FA guessing, bounded only by network latency), search (each call
// fans out to a third party's API, so an unbounded loop turns this server into
// an amplification weapon) and streaming (each request opens an upstream
// connection). The 429 has to be machine readable, because a client that only
// sees a status code cannot decide whether to wait or to give up.
func TestRateLimitRejectsTheRequestAfterTheBudget(t *testing.T) {
	rl := NewRateLimit(60, 3, time.Minute) // 3 request burst
	h := rl.Middleware(func(*http.Request) string { return "1.2.3.4" })(okHandler())

	allowed := 0
	var rejected *httptest.ResponseRecorder
	for i := 0; i < 5; i++ {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/media/search", nil)
		req.RemoteAddr = "1.2.3.4:5000"
		h.ServeHTTP(rec, req)
		if rec.Code == http.StatusOK {
			allowed++
			continue
		}
		rejected = rec
		break
	}

	if allowed != 3 {
		t.Fatalf("allowed %d requests, want exactly the burst of 3", allowed)
	}
	if rejected == nil {
		t.Fatal("the limiter never rejected anything")
	}
	if rejected.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429", rejected.Code)
	}
	if ct := rejected.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("Content-Type = %q, want application/json so clients parse one error shape", ct)
	}
	if ra := rejected.Header().Get("Retry-After"); ra == "" {
		t.Error("no Retry-After header")
	} else {
		seconds, err := strconv.Atoi(ra)
		// Never 0: a client (or nginx) that reads 0 as "retry immediately" turns
		// the limiter into a load generator.
		if err != nil || seconds < 1 {
			t.Errorf("Retry-After = %q, want a whole number of seconds >= 1", ra)
		}
	}
	if got := rejected.Header().Get("X-RateLimit-Remaining"); got != "0" {
		t.Errorf("X-RateLimit-Remaining = %q, want 0", got)
	}
	if rejected.Header().Get("X-RateLimit-Limit") == "" {
		t.Error("no X-RateLimit-Limit header on a rejection")
	}

	var body map[string]string
	if err := json.Unmarshal(rejected.Body.Bytes(), &body); err != nil {
		t.Fatalf("body = %q, want JSON", rejected.Body.String())
	}
	if body["code"] != "rate_limited" {
		t.Errorf("code = %q, want rate_limited", body["code"])
	}
	if body["detail"] == "" {
		t.Errorf("no human readable detail: %v", body)
	}
}

// TestRateLimitBucketsAreIndependentPerKey keeps one noisy client from locking
// out everyone else — behind a shared NAT (an office, a mobile carrier) a single
// shared bucket would deny service to hundreds of users at once.
func TestRateLimitBucketsAreIndependentPerKey(t *testing.T) {
	rl := NewRateLimit(60, 2, time.Minute) // burst of 2
	byIP := rl.Middleware(ClientKey(false))(okHandler())
	key := ClientKey(false)

	do := func(ip string) int {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/media/search", nil)
		req.RemoteAddr = ip + ":1234"
		byIP.ServeHTTP(rec, req)
		return rec.Code
	}

	// The noisy client spends its burst, then is limited.
	if code := do("10.0.0.1"); code != http.StatusOK {
		t.Fatalf("first request = %d, want 200", code)
	}
	if code := do("10.0.0.1"); code != http.StatusOK {
		t.Fatalf("second request = %d, want 200 (the burst is 2)", code)
	}
	for i := 0; i < 3; i++ {
		if code := do("10.0.0.1"); code != http.StatusTooManyRequests {
			t.Fatalf("over-budget request %d = %d, want 429", i, code)
		}
	}
	if code := do("10.0.0.2"); code != http.StatusOK {
		t.Errorf("a different client got %d, want 200: one attacker must not lock out everyone", code)
	}
	if got := key(httptest.NewRequest(http.MethodGet, "/", nil)); got == "" {
		t.Error("ClientKey returned an empty key")
	}
}

// TestRateLimitRefillsOverTime is the recovery path. A permanently exhausted
// bucket would turn a burst into an outage; the token bucket refills at
// perMinute/60 per second. The tolerance is wide (1s wait for a 60/min = 1
// token/s limiter) so this cannot flake on a loaded CI box.
func TestRateLimitRefillsOverTime(t *testing.T) {
	rl := NewRateLimit(6000, 1, time.Minute) // 100 tokens/s -> 1 token every 10ms
	h := rl.Middleware(func(*http.Request) string { return "k" })(okHandler())

	send := func() int {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
		return rec.Code
	}

	if send() != http.StatusOK {
		t.Fatal("the first request was rejected")
	}
	if send() != http.StatusTooManyRequests {
		t.Fatal("the second request was not rejected with burst=1")
	}

	time.Sleep(40 * time.Millisecond)
	if code := send(); code != http.StatusOK {
		t.Errorf("after refill window the request got %d, want 200: the bucket must refill", code)
	}
}

// TestClientKeyIgnoresSpoofedForwardedForWithoutTrustProxy is the anti-evasion
// guard.
//
// Trusting X-Forwarded-For unconditionally lets any caller pick its own bucket
// by sending a random value, which disables the limiter completely. The opt-in
// has to stay opt-in.
func TestClientKeyIgnoresSpoofedForwardedForWithoutTrustProxy(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.RemoteAddr = "203.0.113.9:5555"
	r.Header.Set("X-Forwarded-For", "1.1.1.1, 2.2.2.2")
	r.Header.Set("X-Real-IP", "3.3.3.3")

	if got := ClientKey(false)(r); got != "203.0.113.9" {
		t.Errorf("ClientKey(false) = %q, want the socket address; a spoofed header must be ignored", got)
	}
	// With trustProxy on the key is the PAIR (peer, client): the peer is always
	// part of it, so a header can never move a caller into — or out of — another
	// caller's budget, and the loopback debug port is accounted separately from
	// the proxy's own traffic. The client half is X-Real-IP here, which is the
	// single-value header a correct proxy *overwrites*; it is preferred over XFF
	// precisely because it cannot carry a caller-chosen list.
	if got := ClientKey(true)(r); got != "203.0.113.9|3.3.3.3" {
		t.Errorf("ClientKey(true) = %q, want \"203.0.113.9|3.3.3.3\" (X-Real-IP wins over the XFF list)", got)
	}

	// With trustProxy on and only X-Real-IP present, same key.
	r2 := httptest.NewRequest(http.MethodGet, "/", nil)
	r2.RemoteAddr = "203.0.113.9:5555"
	r2.Header.Set("X-Real-IP", "3.3.3.3")
	if got := ClientKey(true)(r2); got != "203.0.113.9|3.3.3.3" {
		t.Errorf("ClientKey(true) with only X-Real-IP = %q", got)
	}
}

// TestClientKeyUsesTheLastForwardedHop is the X-Forwarded-For fix.
//
// The header is a list that every proxy *appends* to, so the entries to the left
// are whatever the caller sent and only the rightmost one is an address our own
// proxy observed. The previous implementation took the FIRST entry, which handed
// the bucket key to the caller: one request with a fresh X-Forwarded-For got a
// fresh bucket, and the login limit (and the stream limit with it) went to
// effectively zero. nginx's $proxy_add_x_forwarded_for produces exactly the
// "caller value first, $remote_addr last" shape, which is why the header in this
// test is written the way nginx writes it.
func TestClientKeyUsesTheLastForwardedHop(t *testing.T) {
	key := ClientKey(true)

	cases := []struct {
		name string
		xff  []string // one entry per header line
		want string
	}{
		{
			name: "nginx appends the real client last",
			xff:  []string{"1.1.1.1, 203.0.113.9"},
			want: "10.0.0.5|203.0.113.9",
		},
		{
			name: "a chain of appending proxies",
			xff:  []string{"9.9.9.9, 8.8.8.8, 203.0.113.9"},
			want: "10.0.0.5|203.0.113.9",
		},
		{
			name: "several header lines, concatenated in order",
			xff:  []string{"1.1.1.1", "203.0.113.9"},
			want: "10.0.0.5|203.0.113.9",
		},
		{
			name: "a single segment is the proxy's own value",
			xff:  []string{"203.0.113.9"},
			want: "10.0.0.5|203.0.113.9",
		},
		{
			name: "trailing whitespace is not a value",
			xff:  []string{"1.1.1.1,  203.0.113.9  "},
			want: "10.0.0.5|203.0.113.9",
		},
		{
			name: "IPv6 client",
			xff:  []string{"2001:db8::1, 2001:db8::2"},
			want: "10.0.0.5|2001:db8::2",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, "/", nil)
			r.RemoteAddr = "10.0.0.5:44321"
			for _, v := range tc.xff {
				r.Header.Add("X-Forwarded-For", v)
			}
			if got := key(r); got != tc.want {
				t.Errorf("ClientKey(true) = %q, want %q — the LAST hop is the only address the trusted proxy chose", got, tc.want)
			}
		})
	}
}

// TestClientKeyFallsBackToTheSocketOnUnusableHeaders keeps a broken proxy chain
// from being a licence to choose your own key: anything in the header that is
// not an IP is ignored, and with nothing usable left the socket decides.
func TestClientKeyFallsBackToTheSocketOnUnusableHeaders(t *testing.T) {
	key := ClientKey(true)
	for _, xff := range []string{"unknown", ", ,", "not-an-ip, also-not", "999.999.999.999"} {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.RemoteAddr = "10.0.0.5:44321"
		r.Header.Set("X-Forwarded-For", xff)
		if got := key(r); got != "10.0.0.5" {
			t.Errorf("ClientKey(true) with XFF=%q = %q, want the socket address", xff, got)
		}
	}
}

// TestClientKeySeparatesTheProxyFromADirectCaller is the TRUST_PROXY=false
// half of the finding, closed in code: with the deployment's own proxy
// accounting for "172.18.0.3 -> 203.0.113.9", anything reaching the port
// directly cannot spend that user's budget, and cannot be charged to it either.
func TestClientKeySeparatesTheProxyFromADirectCaller(t *testing.T) {
	key := ClientKey(true)
	viaProxy := httptest.NewRequest(http.MethodGet, "/", nil)
	viaProxy.RemoteAddr = "172.18.0.3:51000"
	viaProxy.Header.Set("X-Forwarded-For", "203.0.113.9")

	direct := httptest.NewRequest(http.MethodGet, "/", nil)
	direct.RemoteAddr = "203.0.113.9:51001"
	direct.Header.Set("X-Forwarded-For", "203.0.113.9")

	if key(viaProxy) == key(direct) {
		t.Errorf("a direct caller and the proxy's own traffic share the bucket %q; the peer must be part of the key", key(direct))
	}

	// And the same forwarded client through two different peers stays separate.
	other := httptest.NewRequest(http.MethodGet, "/", nil)
	other.RemoteAddr = "172.18.0.4:51000"
	other.Header.Set("X-Forwarded-For", "203.0.113.9")
	if key(viaProxy) == key(other) {
		t.Error("two proxies claiming the same client share a bucket")
	}
}

// TestSpoofedForwardedForCannotBypassTheLimiterThroughTheProxy is the end-to-end
// form of TestClientKeyUsesTheLastForwardedHop: rotating the header in the shape
// nginx writes it must not produce a fresh budget.
func TestSpoofedForwardedForCannotBypassTheLimiterThroughTheProxy(t *testing.T) {
	rl := NewRateLimit(60, 2, time.Minute)
	h := rl.Middleware(ClientKey(true))(okHandler())

	allowed := 0
	for i := 0; i < 10; i++ {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/auth/login", nil)
		req.RemoteAddr = "172.18.0.3:1234"
		// What nginx sends: the caller's value first, $remote_addr last.
		req.Header.Set("X-Forwarded-For", "10.0.0."+strconv.Itoa(i)+", 198.51.100.7")
		h.ServeHTTP(rec, req)
		if rec.Code == http.StatusOK {
			allowed++
		}
	}
	if allowed != 2 {
		t.Fatalf("%d of 10 requests were allowed across 10 spoofed X-Forwarded-For values; "+
			"the first entry of the chain is caller-controlled and must not be the key", allowed)
	}
}

// TestSpoofedForwardedForCannotBypassTheLimiter is the same property end to end:
// rotating the header must not produce a fresh budget.
func TestSpoofedForwardedForCannotBypassTheLimiter(t *testing.T) {
	rl := NewRateLimit(60, 2, time.Minute)
	h := rl.Middleware(ClientKey(false))(okHandler())

	allowed := 0
	for i := 0; i < 10; i++ {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/auth/login", nil)
		req.RemoteAddr = "198.51.100.7:1234"
		req.Header.Set("X-Forwarded-For", "10.0.0."+strconv.Itoa(i))
		h.ServeHTTP(rec, req)
		if rec.Code == http.StatusOK {
			allowed++
			continue
		}
	}
	if allowed != 2 {
		t.Fatalf("%d requests were allowed across 10 spoofed X-Forwarded-For values; the header is being trusted without trustProxy, which disables the limiter", allowed)
	}
}

// TestClientKeyHandlesAMalformedRemoteAddr keeps the limiter from panicking on a
// unix socket or an empty address (both occur with some proxies and in tests).
func TestClientKeyHandlesAMalformedRemoteAddr(t *testing.T) {
	key := ClientKey(false)
	for _, addr := range []string{"", "unix", "1.2.3.4", "1.2.3.4:80", "[::1]:443"} {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.RemoteAddr = addr
		if got := key(r); got == "" {
			t.Errorf("ClientKey(RemoteAddr=%q) = %q, want a usable bucket key", addr, got)
		}
	}
}

// TestBucketsAreEvictedWhenIdle bounds the limiter's memory.
//
// Every distinct key (normally a source IP) gets an entry. Without eviction an
// attacker rotating source addresses grows the map without limit, which is a
// slow OOM. Entries idle beyond the TTL are dropped — but only once the map has
// actually reached maxBuckets, because the sweep runs inside get().
func TestBucketsAreEvictedWhenIdle(t *testing.T) {
	rl := NewRateLimit(60, 1, time.Millisecond)
	rl.maxBuckets = 10

	for i := 0; i < 10; i++ {
		rl.get("key-" + strconv.Itoa(i))
	}
	rl.mu.Lock()
	before := len(rl.buckets)
	rl.mu.Unlock()
	if before != 10 {
		t.Fatalf("bucket count = %d, want 10 before the sweep", before)
	}

	// Everything is now idle past the TTL; the next get() must sweep it.
	time.Sleep(5 * time.Millisecond)
	rl.get("fresh")
	rl.mu.Lock()
	after := len(rl.buckets)
	rl.mu.Unlock()
	if after >= before {
		t.Errorf("bucket count = %d (was %d); idle keys were never evicted, so the map grows without bound", after, before)
	}
}

// TestBucketMapStaysBoundedUnderAFreshKeyFlood is the regression guard for the
// memory-exhaustion OOM: the limiter must never hold more buckets than its own
// ceiling, however many distinct keys arrive.
//
// The previous second-pass eviction dropped keys idle for longer than
// bucketTTL/2. An attacker rotating source addresses never produces such a key —
// every request creates a brand new bucket — so nothing was ever dropped and the
// map grew without bound (200 keys → 200 buckets at maxBuckets=10). The limiter
// was consuming the attacker's memory instead of limiting him. Eviction is now
// ordered by lastSeen, so maxBuckets is a real ceiling.
func TestBucketMapStaysBoundedUnderAFreshKeyFlood(t *testing.T) {
	rl := NewRateLimit(60, 1, time.Hour) // nothing can expire during the test
	rl.maxBuckets = 10

	const flood = 200
	for i := 0; i < flood; i++ {
		rl.get("key-" + strconv.Itoa(i))
	}
	rl.mu.Lock()
	n := len(rl.buckets)
	rl.mu.Unlock()

	if n > rl.maxBuckets {
		t.Fatalf("%d buckets retained after flooding %d fresh keys, want at most maxBuckets=%d: "+
			"a rotating-IP attacker can OOM the process", n, flood, rl.maxBuckets)
	}
	if n == 0 {
		t.Fatalf("every bucket was evicted; the limiter would have no state at all")
	}
}

// TestForcedEvictionKeepsTheMostRecentKeys pins *who* pays for a forced eviction.
// The victims must be the least recently seen keys, never the ones currently
// being rate-limited: evicting an active key hands it a fresh (full) bucket,
// which is a free budget reset for whoever rotates addresses fastest.
func TestForcedEvictionKeepsTheMostRecentKeys(t *testing.T) {
	rl := NewRateLimit(60, 1, time.Hour)
	rl.maxBuckets = 4

	// Fill the map *to* the ceiling, oldest first, then let one more arrival push
	// it over. The trigger in get() is `len(buckets) >= maxBuckets`, so with a
	// ceiling of 4 the eviction only runs once there are already 4 entries --
	// adding three and then a fourth leaves it at 3 >= 4, false, and the sweep
	// never happens. That is exactly what this test used to do: every assertion
	// below passed with no eviction at all, so the ordering it claims to pin was
	// untested.
	//
	// The timestamps are kept well inside bucketTTL so the expiry sweep -- which
	// runs first and would drop the same victims for a different reason -- does
	// not mask the ordering.
	base := time.Now()
	keys := []string{"key-0", "key-1", "key-2", "key-3"}
	for i, k := range keys {
		rl.get(k)
		rl.mu.Lock()
		rl.buckets[k].lastSeen = base.Add(-time.Duration(len(keys)-i) * time.Minute)
		rl.mu.Unlock()
	}

	rl.mu.Lock()
	filled := len(rl.buckets)
	rl.mu.Unlock()
	if filled != 4 {
		t.Fatalf("map holds %d buckets, want 4: the eviction trigger needs the ceiling reached", filled)
	}

	// A brand new arrival now forces the sweep.
	rl.get("key-4")

	rl.mu.Lock()
	_, oldest0 := rl.buckets["key-0"]
	_, oldest1 := rl.buckets["key-1"]
	_, newest3 := rl.buckets["key-3"]
	_, new4 := rl.buckets["key-4"]
	total := len(rl.buckets)
	rl.mu.Unlock()

	// The contract is *who* pays, not how many: the victims are ordered by
	// lastSeen, so the least recently seen key is always among them and the
	// most recently seen established key is never. The sweep evicts only
	// `len - max + headroom` rather than clearing the map, which keeps the
	// ceiling exact without throwing away live budgets wholesale.
	if oldest0 {
		t.Error("key-0, the least recently seen, survived a forced sweep")
	}
	if !oldest1 {
		t.Error("key-1 was evicted even though key-0 was older: the ordering is not by lastSeen")
	}
	if !newest3 {
		t.Error("key-3, one of the most recently seen, was evicted before an older key")
	}
	if !new4 {
		t.Error("the key that triggered the sweep was not added")
	}
	if total > 4 {
		t.Errorf("map holds %d buckets after a forced sweep, want at most the ceiling of 4", total)
	}
}

// TestNewRateLimitClampsNonsense keeps a misconfigured environment from
// producing a limiter that rejects every request (or one with no burst at all).
func TestNewRateLimitClampsNonsense(t *testing.T) {
	rl := NewRateLimit(0, 0, 0)
	if rl.perMinute <= 0 {
		t.Errorf("perMinute = %v, want a positive default", rl.perMinute)
	}
	if rl.burst < 1 {
		t.Errorf("burst = %d, want >= 1", rl.burst)
	}
	if rl.bucketTTL <= 0 {
		t.Errorf("bucketTTL = %v, want a positive default", rl.bucketTTL)
	}

	// The clamped limiter must still let at least one request through.
	h := rl.Middleware(func(*http.Request) string { return "k" })(okHandler())
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want 200: a misconfigured limiter must not lock everyone out", rec.Code)
	}
}

// TestSuccessfulRequestsCarryBudgetHeaders gives clients a way to throttle
// themselves before they hit a 429.
func TestSuccessfulRequestsCarryBudgetHeaders(t *testing.T) {
	rl := NewRateLimit(30, 5, time.Minute)
	h := rl.Middleware(func(*http.Request) string { return "k" })(okHandler())

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Header().Get("X-RateLimit-Limit") != "30" {
		t.Errorf("X-RateLimit-Limit = %q, want 30", rec.Header().Get("X-RateLimit-Limit"))
	}
	if _, err := strconv.Atoi(rec.Header().Get("X-RateLimit-Remaining")); err != nil {
		t.Errorf("X-RateLimit-Remaining = %q, want a number", rec.Header().Get("X-RateLimit-Remaining"))
	}
}

// TestUserOrClientKeySeparatesViewersBehindOneAddress is the production shape:
// behind a layer-4 passthrough every request arrives from 127.0.0.1, so a
// per-address stream bucket was one bucket for the whole site.
func TestUserOrClientKeySeparatesViewersBehindOneAddress(t *testing.T) {
	key := UserOrClientKey(ClientKey(true))
	rl := NewRateLimit(60, 2, time.Minute)
	handler := rl.Middleware(key)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	request := func(user *models.User) int {
		r := httptest.NewRequest(http.MethodGet, "/api/stream/hls", nil)
		r.RemoteAddr = "172.23.0.4:5000"
		r.Header.Set("X-Real-IP", "127.0.0.1")
		if user != nil {
			r = r.WithContext(context.WithValue(r.Context(), UserContextKey, user))
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, r)
		return rec.Code
	}

	alice, bob := &models.User{ID: 1}, &models.User{ID: 2}
	for i := 0; i < 2; i++ {
		if code := request(alice); code != http.StatusOK {
			t.Fatalf("alice request %d = %d, want 200", i, code)
		}
	}
	if code := request(alice); code != http.StatusTooManyRequests {
		t.Fatalf("alice past her burst = %d, want 429", code)
	}
	// Same address, different viewer: her budget is untouched.
	if code := request(bob); code != http.StatusOK {
		t.Fatalf("bob from the same address = %d, want 200: viewers still share one bucket", code)
	}
	// Anonymous requests keep the address key, so they share one bucket as before.
	if code := request(nil); code != http.StatusOK {
		t.Fatalf("first anonymous request = %d, want 200", code)
	}
	if key(httptest.NewRequest(http.MethodGet, "/", nil)) == "user:0" {
		t.Error("an anonymous request was keyed as a user")
	}
}
