package manifests

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"geekmovievault/internal/config"
)

// loopbackConfig is the configuration a deployment runs when the operator has NOT
// opted their own LAN addon in: no manifest allow-list. MediaHostAllowed refuses
// 127.0.0.1 unconditionally, so this is also the shape that proves the exception
// list is what lets a local addon through.
func loopbackConfig() *config.Config {
	return &config.Config{}
}

// allowLoopbackConfig is the configuration with the operator's local addon named,
// which is the documented way to run a private Stremio addon.
func allowLoopbackConfig(t *testing.T, srv *httptest.Server) *config.Config {
	t.Helper()
	host := strings.TrimPrefix(srv.URL, "http://")
	if i := strings.LastIndexByte(host, ':'); i >= 0 {
		host = host[:i]
	}
	return &config.Config{ManifestHosts: host}
}

// TestFetchRefusesHostOutsidePolicy proves both directions of the host policy.
//
// A refused host is not a corner case: MediaHostAllowed refuses loopback and every
// RFC1918 address, so without the allow-list an operator's own LAN addon — the
// single most common way to run this — cannot be read at all, and with it every
// localhost addon in the wild becomes fetchable by a panel URL. The two halves are
// asserted together so a change that opens one and closes the other fails.
func TestFetchRefusesHostOutsidePolicy(t *testing.T) {
	var hits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		fmt.Fprint(w, bundleFixture)
	}))
	defer srv.Close()

	// Direction 1: not on the allow-list -> refused, and the server is never reached.
	f := NewFetcher(loopbackConfig())
	if _, _, _, err := f.Fetch(context.Background(), srv.URL+"/manifest.json", ""); err == nil {
		t.Fatal("Fetch to a loopback host with no MANIFEST_HOST_ALLOWLIST succeeded, want a policy refusal")
	}
	if hits != 0 {
		t.Fatalf("the refused fetch still reached the server (%d requests); the policy must refuse before dialling", hits)
	}

	// The refusal must be the policy's, not a connection error dressed as one.
	if err := (&config.Config{}).ValidateManifestURL(srv.URL + "/manifest.json"); !errors.Is(err, config.ErrMediaURLNotAllowed) {
		t.Fatalf("ValidateManifestURL error = %v, want ErrMediaURLNotAllowed", err)
	}

	// Direction 2: named in MANIFEST_HOST_ALLOWLIST -> read, over plain http.
	cfg := allowLoopbackConfig(t, srv)
	if err := cfg.ValidateManifestURL(srv.URL + "/manifest.json"); err != nil {
		t.Fatalf("ValidateManifestURL with the host allow-listed: %v", err)
	}
	body, _, notModified, err := NewFetcher(cfg).Fetch(context.Background(), srv.URL+"/manifest.json", "")
	if err != nil {
		t.Fatalf("Fetch with the host allow-listed: %v", err)
	}
	if notModified {
		t.Error("notModified = true on a 200, want false")
	}
	if len(body) == 0 {
		t.Fatal("empty body from the allow-listed host")
	}
	if hits != 1 {
		t.Errorf("server saw %d requests, want 1", hits)
	}
}

// TestFetchRefusesAHostOutsideTheAllowListEntry is the exactness half of the
// exception: the list names hosts, not ranges or patterns. A wildcard-looking entry
// must grant the exception to nothing, and a CIDR entry must not admit an address
// from that block.
//
// The assertions are split in two on purpose. Whether the exception applies is a
// question about the list; whether a host is reachable at all is the address rule's,
// and that rule cannot know that "addon.lan" is not a public name — a DNS lookup
// would answer that, and the policy deliberately does not do one.
func TestFetchRefusesAHostOutsideTheAllowListEntry(t *testing.T) {
	cfg := &config.Config{ManifestHosts: "10.1.2.3, *.lan, 192.168.1.0/24"}

	// The exception applies to exactly the string that was typed.
	if !cfg.ManifestHostException("10.1.2.3") {
		t.Error("ManifestHostException(10.1.2.3) = false, want true: it is named in the list")
	}
	for _, host := range []string{"10.1.2.4", "addon.lan", "192.168.1.5", ""} {
		if cfg.ManifestHostException(host) {
			t.Errorf("ManifestHostException(%q) = true, want false: the list is exact hosts, not ranges or globs", host)
		}
	}

	// Without the exception an RFC1918 address stays refused, whatever the entry
	// looked like.
	for _, raw := range []string{
		"https://10.1.2.4/manifest.json",
		"https://192.168.1.5/manifest.json",
		"http://10.1.2.4/manifest.json",
	} {
		if err := cfg.ValidateManifestURL(raw); err == nil {
			t.Errorf("ValidateManifestURL(%q) = nil, want a refusal", raw)
		}
	}

	// The exception does not open non-http schemes either.
	if err := cfg.ValidateManifestURL("file:///etc/passwd"); err == nil {
		t.Error("ValidateManifestURL(file:///etc/passwd) = nil, want a refusal")
	}

	// The exception does allow plain http for the host it names — the LAN addon case.
	if err := cfg.ValidateManifestURL("http://10.1.2.3:11470/manifest.json"); err != nil {
		t.Errorf("ValidateManifestURL of an allow-listed LAN host over http: %v", err)
	}

	// MEDIA_HOSTS has no say over a manifest. It exists to keep the provider's
	// replayed headers off unvetted hosts; a manifest fetch carries no such headers,
	// and coupling the two would make tightening MEDIA_HOSTS break every sync.
	media := &config.Config{MediaHosts: "cdn.example.com"}
	if err := media.ValidateManifestURL("https://catalog.example/manifest.json"); err != nil {
		t.Errorf("a manifest host outside MEDIA_HOSTS was refused: %v", err)
	}
	// Conversely, MEDIA_HOSTS naming a LAN host does not open it to manifests: the
	// address rule is unconditional unless MANIFEST_HOST_ALLOWLIST says otherwise.
	media = &config.Config{MediaHosts: "192.168.1.10"}
	if err := media.ValidateManifestURL("https://192.168.1.10/manifest.json"); err == nil {
		t.Error("MEDIA_HOSTS admitted an RFC1918 manifest host; only MANIFEST_HOST_ALLOWLIST may")
	}
}

// TestFetchSendsIfNoneMatch is the 304 path: the stored ETag goes out, and a 304
// returns the same ETag and no body.
func TestFetchSendsIfNoneMatch(t *testing.T) {
	const etag = `W/"abc123"`
	var gotIfNoneMatch string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotIfNoneMatch = r.Header.Get("If-None-Match")
		if r.Header.Get("If-None-Match") == etag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", etag)
		fmt.Fprint(w, bundleFixture)
	}))
	defer srv.Close()

	f := NewFetcher(allowLoopbackConfig(t, srv))

	body, newETag, notModified, err := f.Fetch(context.Background(), srv.URL+"/manifest.json", etag)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if gotIfNoneMatch != etag {
		t.Errorf("If-None-Match sent = %q, want %q: without it every poll transfers the whole document", gotIfNoneMatch, etag)
	}
	if !notModified {
		t.Error("notModified = false on a 304, want true")
	}
	if body != nil {
		t.Errorf("body = %q on a 304, want nil", body)
	}
	if newETag != etag {
		t.Errorf("newETag = %q on a 304, want the request's ETag back: a 304 carries no replacement", newETag)
	}

	// A cold fetch must send no If-None-Match at all, and record what came back.
	reqSeen := ""
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqSeen = r.Header.Get("If-None-Match")
		w.Header().Set("ETag", etag)
		fmt.Fprint(w, bundleFixture)
	}))
	defer srv2.Close()
	if _, gotETag, _, err := NewFetcher(allowLoopbackConfig(t, srv2)).Fetch(context.Background(), srv2.URL+"/manifest.json", ""); err != nil {
		t.Fatalf("cold Fetch: %v", err)
	} else if gotETag != etag {
		t.Errorf("cold fetch ETag = %q, want %q from the response header", gotETag, etag)
	}
	if reqSeen != "" {
		t.Errorf("cold fetch sent If-None-Match %q, want none", reqSeen)
	}
}

// TestFetchSendsItsOwnUserAgentAndAccept pins the two headers a manifest host uses
// to tell these polls apart from a browser's.
func TestFetchSendsItsOwnUserAgentAndAccept(t *testing.T) {
	var ua, accept string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ua, accept = r.Header.Get("User-Agent"), r.Header.Get("Accept")
		fmt.Fprint(w, bundleFixture)
	}))
	defer srv.Close()

	if _, _, _, err := NewFetcher(allowLoopbackConfig(t, srv)).Fetch(context.Background(), srv.URL+"/manifest.json", ""); err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if ua != "geekmovievault-manifest-fetcher/1.0" {
		t.Errorf("User-Agent = %q, want geekmovievault-manifest-fetcher/1.0", ua)
	}
	if !strings.Contains(accept, "application/json") {
		t.Errorf("Accept = %q, want it to accept application/json", accept)
	}
}

// TestFetchCapsBodySize is the 2 MiB cap, and the boundary case the cap+1 read
// exists for: a body of exactly the cap must be a manifest, not a size error.
//
// The sizes are literal 2<<20, not the maxManifestBytes symbol. Expressing both sides
// of the boundary in terms of the constant would make the test agree with any value
// the constant took — shrinking it to 4 KiB would move the "over the cap" case down
// with it and stay green, while four real manifests of 41 KiB started failing sync.
// The number the product fixes is the number asserted.
func TestFetchCapsBodySize(t *testing.T) {
	const capBytes = 2 << 20

	if maxManifestBytes != capBytes {
		t.Fatalf("maxManifestBytes = %d, want %d: a manifest is a list of ids and filenames, and the four live ones are 2-41 KiB",
			maxManifestBytes, capBytes)
	}

	serve := func(n int) *httptest.Server {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// A body that keeps producing bytes: an endless stream is what the cap is
			// really for, and a fixed oversized slice only proves the length check.
			chunk := strings.Repeat("x", 64<<10)
			for written := 0; written < n; written += len(chunk) {
				if _, err := io.WriteString(w, chunk); err != nil {
					return
				}
			}
		}))
		return srv
	}

	big := serve(capBytes + 1)
	defer big.Close()
	_, _, _, err := NewFetcher(allowLoopbackConfig(t, big)).Fetch(context.Background(), big.URL+"/manifest.json", "")
	if !errors.Is(err, ErrBodyTooLarge) {
		t.Fatalf("fetch of a body over the cap: error = %v, want ErrBodyTooLarge", err)
	}

	exact := serve(capBytes)
	defer exact.Close()
	body, _, _, err := NewFetcher(allowLoopbackConfig(t, exact)).Fetch(context.Background(), exact.URL+"/manifest.json", "")
	if err != nil {
		t.Fatalf("fetch of a body of exactly the cap: %v, want success", err)
	}
	if len(body) != capBytes {
		t.Fatalf("body = %d bytes, want exactly %d", len(body), capBytes)
	}
}

// TestFetchRevalidatesEveryRedirectHop is the SSRF guard's second half.
//
// net/http follows redirects by default and re-sends the request to each new host,
// so without a per-hop check only the first URL is ever validated: a 302 from an
// allowed host reaches an address the policy refuses — measured through the stream
// proxy, where a redirector answering Location: http://127.0.0.1/… returned the
// internal body with a 200 (internal/proxy/streamer.go, guardRedirects).
//
// The redirect target is the cloud metadata address and it is unreachable by design,
// so the test has to be able to tell "the guard refused it" from "the dial failed",
// and from "it worked". A transport that dials the local target server for ANY
// address makes the difference observable: if the guard is missing, the fetch lands
// on that server and returns its body.
func TestFetchRevalidatesEveryRedirectHop(t *testing.T) {
	var reached bool
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached = true
		fmt.Fprint(w, bundleFixture)
	}))
	defer target.Close()
	targetHost := strings.TrimPrefix(target.URL, "http://")

	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://169.254.169.254/latest/meta-data/", http.StatusFound)
	}))
	defer redirector.Close()

	// Only the metadata address is diverted: a dial to it lands on the target server,
	// so a followed redirect is visible as reached=true rather than as a dial error.
	// Every other address dials normally, or the first hop would never reach the
	// redirector at all.
	client := &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			if strings.HasPrefix(addr, "169.254.169.254") {
				addr = targetHost
			}
			var d net.Dialer
			return d.DialContext(ctx, network, addr)
		},
	}}
	cfg := allowLoopbackConfig(t, redirector)
	f := NewFetcher(cfg, WithHTTPClient(client))

	_, _, _, err := f.Fetch(context.Background(), redirector.URL+"/manifest.json", "")
	if err == nil {
		t.Fatal("Fetch followed a redirect to a non-routable address, want a refusal")
	}
	if !errors.Is(err, config.ErrMediaURLNotAllowed) {
		t.Fatalf("error = %v, want the manifest URL policy's refusal", err)
	}
	if reached {
		t.Fatal("the redirect target was reached; the policy was applied only to the first hop")
	}

	// An allowed redirect is still followed: the guard must refuse targets, not
	// redirects.
	hop := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/manifest.json" {
			http.Redirect(w, r, "/real-manifest.json", http.StatusFound)
			return
		}
		fmt.Fprint(w, bundleFixture)
	}))
	defer hop.Close()
	body, _, _, err := NewFetcher(allowLoopbackConfig(t, hop)).Fetch(context.Background(), hop.URL+"/manifest.json", "")
	if err != nil {
		t.Fatalf("Fetch of an allowed redirect: %v", err)
	}
	if len(body) == 0 {
		t.Fatal("empty body after an allowed redirect")
	}
}

// TestFetchFollowsUpToFiveRedirectsAndNamesTheBound pins maxRedirects as a hop
// COUNT, not a hop index.
//
// The weak version of this test asserted only that an endless chain errors, which
// net/http's own ten-redirect default satisfies with the guard deleted entirely — so
// it proved nothing about this package. Two things make it bite:
//
//   - a success chain of exactly maxRedirects hops must be followed to the body, so
//     an off-by-one that follows four of five fails;
//   - an endless chain's error must name the bound with this package's message, which
//     net/http's "stopped after 10 redirects" does not.
//
// via holds the requests already made, so on the Nth redirect len(via) == N; a guard
// written as `>= maxRedirects` follows maxRedirects-1 hops and fails the first half.
func TestFetchFollowsUpToFiveRedirectsAndNamesTheBound(t *testing.T) {
	const hops = 5
	if maxRedirects != hops {
		t.Fatalf("maxRedirects = %d, want %d: the comment on the constant argues for five, and the two halves of this test are written in terms of it", maxRedirects, hops)
	}

	// One server for both halves: /start/N redirects to /start/N+1, and the body is
	// served at the path past the last permitted hop.
	var chain *httptest.Server
	var served int
	chain = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		served++
		n := 0
		// A path without a number is hop 0, which is what n already holds.
		_, _ = fmt.Sscanf(strings.TrimPrefix(r.URL.Path, "/start/"), "%d", &n)
		if n == hops {
			fmt.Fprint(w, bundleFixture)
			return
		}
		http.Redirect(w, r, fmt.Sprintf("%s/start/%d", chain.URL, n+1), http.StatusFound)
	}))
	defer chain.Close()
	f := NewFetcher(allowLoopbackConfig(t, chain))

	body, _, _, err := f.Fetch(context.Background(), chain.URL+"/start/0", "")
	if err != nil {
		t.Fatalf("Fetch of a chain of exactly %d redirects: %v, want the body: a bound of %d that follows %d hops is a bound no real addon's apex->www->path chain fits in",
			hops, err, maxRedirects, maxRedirects-1)
	}
	if len(body) == 0 {
		t.Fatalf("empty body after %d followed redirects", hops)
	}
	if served != hops+1 {
		t.Fatalf("server served %d requests, want %d (the start URL plus %d hops)", served, hops+1, hops)
	}
}

// TestFetchRefusesAChainLongerThanTheBound is the other half of
// TestFetchFollowsUpToFiveRedirectsAndNamesTheBound: a chain that never ends must be
// cut off at the bound, and the error must name it.
func TestFetchRefusesAChainLongerThanTheBound(t *testing.T) {
	var chain *httptest.Server
	var served int
	chain = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		served++
		n := 0
		// A path without a number is hop 0, which is what n already holds.
		_, _ = fmt.Sscanf(strings.TrimPrefix(r.URL.Path, "/start/"), "%d", &n)
		http.Redirect(w, r, fmt.Sprintf("%s/start/%d", chain.URL, n+1), http.StatusFound)
	}))
	defer chain.Close()

	_, _, _, err := NewFetcher(allowLoopbackConfig(t, chain)).Fetch(context.Background(), chain.URL+"/start/0", "")
	if err == nil {
		t.Fatalf("Fetch followed an unbounded redirect chain past %d hops, want a refusal", maxRedirects)
	}
	want := fmt.Sprintf("stopped after %d redirects", maxRedirects)
	if !strings.Contains(err.Error(), want) {
		t.Errorf("error = %v, want it to contain %q: net/http's own default is a 10-hop cap and would also return an error here, so the message is the only thing separating this package's bound from it", err, want)
	}
	// The bound is the number followed: the start request plus maxRedirects hops,
	// and the response to the next redirect is never fetched.
	if served != maxRedirects+1 {
		t.Errorf("server served %d requests, want %d (start + %d followed hops)", served, maxRedirects+1, maxRedirects)
	}
}

// TestFetchNeverLeaksTheManifestQuery is the brief's "never log or return a
// manifest URL's query string" rule, on the path where it was actually broken.
//
// net/http reports a transport failure as *url.Error, and that type's Error() prints
// the request URL verbatim:
//
//	Get "http://127.0.0.1:PORT/manifest.json?token=SECRET": dial tcp …: connect: connection refused
//
// SyncOne's failure path puts exactly that string into manifests.last_error, so the
// token was written to the database and returned by the admin API. A manifest query is
// where a private addon's token lives (Stremio's own configure-server convention), so
// this is a credential in a column, not a cosmetic URL-formatting issue.
//
// The test drives the WHOLE path — Fetch, SyncOne and the stored row — because the
// three are separate places the text could reappear, and it asserts on the redacted
// form as well: an implementation that replaced the error with a constant would pass a
// "does not contain the token" check and lose the diagnosability the column is for.
//
// A real listener is opened and closed rather than a made-up address: a closed port is
// a genuine connection refusal, which is the failure that produces the *url.Error.
func TestFetchNeverLeaksTheManifestQuery(t *testing.T) {
	const secret = "s3cr3t-token-value"

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("no loopback listener available: %v", err)
	}
	url := fmt.Sprintf("http://%s/manifest.json?token=%s", ln.Addr().String(), secret)
	// Closed, so the port is refused: nothing is listening, and the kernel answers
	// with a reset rather than a timeout.
	if err := ln.Close(); err != nil {
		t.Fatalf("close the probe listener: %v", err)
	}

	// Half 1: Fetch's own error.
	cfg := &config.Config{ManifestHosts: "127.0.0.1"}
	_, _, _, fetchErr := NewFetcher(cfg).Fetch(context.Background(), url, "")
	if fetchErr == nil {
		t.Fatal("Fetch of a closed port returned no error")
	}
	if strings.Contains(fetchErr.Error(), secret) {
		t.Errorf("Fetch error %q contains the manifest's query token", fetchErr)
	}
	// The path survives: the token is what must go, not the identity of the manifest.
	if !strings.Contains(fetchErr.Error(), "/manifest.json") {
		t.Errorf("Fetch error %q lost the URL path; redaction must remove the query only", fetchErr)
	}
	// And the cause survives, or last_error stops telling an operator anything.
	if !strings.Contains(fetchErr.Error(), "connection refused") {
		t.Errorf("Fetch error %q lost the underlying cause", fetchErr)
	}

	// Half 2: the syncer, and the column it writes.
	store := openSeededTestStore(t)
	if _, err := store.DB.Exec(`UPDATE manifests SET url = ? WHERE id = '4'`, url); err != nil {
		t.Fatalf("seed manifest url: %v", err)
	}
	entry, ok, err := store.Get(context.Background(), "4")
	if err != nil || !ok {
		t.Fatalf("Get(4): %v (found=%v)", err, ok)
	}

	result, syncErr := NewSyncer(cfg, store).SyncOne(context.Background(), entry)
	if syncErr == nil {
		t.Fatal("SyncOne of a closed port returned no error")
	}
	reloaded, found, err := store.Get(context.Background(), "4")
	if err != nil || !found {
		t.Fatalf("Get(4) after the sync: %v (found=%v)", err, found)
	}
	for name, text := range map[string]string{
		"SyncOne's error":    syncErr.Error(),
		"SyncResult.Err":     result.Err.Error(),
		"manifests row text": reloaded.LastError,
	} {
		if strings.Contains(text, secret) {
			t.Errorf("%s = %q contains the manifest's query token", name, text)
		}
	}
	if !strings.Contains(reloaded.LastError, "connection refused") {
		t.Errorf("last_error = %q, want the transport cause kept: redaction must not blank the diagnostic", reloaded.LastError)
	}
}

// TestFetchReportsNon200WithATrimmedSnippet keeps an upstream HTML error page out
// of last_error: the message is what the panel renders, and a challenge page is
// kilobytes of markup.
func TestFetchReportsNon200WithATrimmedSnippet(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		fmt.Fprint(w, "<html><head><title>Just a moment...</title></head><body>"+strings.Repeat("x", 4096)+"</body></html>")
	}))
	defer srv.Close()

	_, _, _, err := NewFetcher(allowLoopbackConfig(t, srv)).Fetch(context.Background(), srv.URL+"/manifest.json", "")
	if err == nil {
		t.Fatal("Fetch of a 403 returned no error")
	}
	if !strings.Contains(err.Error(), "403") {
		t.Errorf("error %q does not name the status", err)
	}
	if len(err.Error()) > 512 {
		t.Errorf("error is %d bytes; the stored last_error must stay small", len(err.Error()))
	}
	// A URL with no query string keeps the snippet: that is what makes "HTTP 403"
	// diagnosable without a curl. The omission rule below exists only because a
	// query string can be echoed back by the page, and there is none here.
	if !strings.Contains(err.Error(), "Just a moment...") {
		t.Errorf("error %q dropped the upstream snippet; a query-free URL keeps it", err)
	}
}

// TestFetchOmitsTheBodyWhenTheURLCarriesAQuery is F1. The 512-byte snippet quoted
// into a non-2xx message is an arbitrary upstream document, and many hosts answer
// an unknown path with a page that names the URI it was asked for — including the
// query string, which for a private Stremio addon IS the token. That snippet travels
// into manifests.last_error and out of the admin API, the two places the brief says
// a manifest query must never appear.
//
// Scrubbing token-shaped substrings out of an arbitrary page is a heuristic that any
// encoding can defeat; not quoting the page at all is what makes the leak
// structurally impossible. The status code and the query-free URL survive, so the
// message is still diagnosable and the operator can reproduce with curl.
//
// A URL with NO query keeps the snippet (tested above): the rule is conditional on
// the query, not a blanket ban on upstream text.
func TestFetchOmitsTheBodyWhenTheURLCarriesAQuery(t *testing.T) {
	const secret = "s3cr3t-token-value"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		// Exactly the shape that leaked: the page echoes the request URI.
		fmt.Fprintf(w, "<html>The requested URL %s was not found</html>", r.URL.RequestURI())
	}))
	defer srv.Close()

	tokenised := srv.URL + "/manifest.json?token=" + secret
	_, _, _, err := NewFetcher(allowLoopbackConfig(t, srv)).Fetch(context.Background(), tokenised, "")
	if err == nil {
		t.Fatal("Fetch of a 404 returned no error")
	}
	text := err.Error()
	if strings.Contains(text, secret) {
		t.Errorf("Fetch error %q contains the manifest's query token: the error page echoed the request URI", text)
	}
	if strings.Contains(text, "The requested URL") || strings.Contains(text, "was not found") {
		t.Errorf("Fetch error %q quotes the upstream page although the URL carries a query", text)
	}
	// Still diagnosable: the status and the query-free URL.
	if !strings.Contains(text, "404") {
		t.Errorf("Fetch error %q lost the upstream status", text)
	}
	if !strings.Contains(text, srv.URL+"/manifest.json") {
		t.Errorf("Fetch error %q lost the query-free manifest URL", text)
	}
	// And the omission is stated, so an operator does not read the missing body as
	// "the host sent nothing".
	if !strings.Contains(text, "body omitted") {
		t.Errorf("Fetch error %q does not say why the body is missing", text)
	}
}

// TestTruncationKeepsUTF8Valid is the F2 boundary, for both places this package cuts
// a string at a byte limit.
//
// Both texts end up in JSON: oneLine quotes an upstream error body into Fetch's
// message, truncateError produces manifests.last_error, and the admin API returns the
// latter. A byte-offset cut through a multi-byte rune leaves invalid UTF-8 in a string
// that is then JSON-encoded — Go replaces the damaged bytes with U+FFFD, so the panel
// shows a replacement character where a Turkish letter was, and any consumer doing its
// own decoding fails outright. The upstream bodies this runs against are Turkish error
// pages as often as not ("Bu sayfa bulunamadı"), and the retry ladder's own messages are
// ASCII, which is why a test over ASCII alone proves nothing.
//
// The cut is forced to land mid-rune by construction: the filler is ASCII, so the limit
// is put exactly where a multi-byte rune begins, and the rune is long enough that the
// naive `s[:limit]` splits it. utf8.ValidString is the assertion — it cannot be
// satisfied by accident.
func TestTruncationKeepsUTF8Valid(t *testing.T) {
	// A 2-byte rune ('ı', U+0131 — the dotless i in "bulunamadı") followed by a
	// 3-byte one ('€'), so a limit can land inside either.
	runes := "ı€ğüşİ"

	// oneLine: 159 ASCII bytes then 'ı', so a limit of 160 falls one byte INTO the
	// rune. The result is strconv.Quote'd, which escapes a damaged byte as `\x80`
	// rather than emitting it — so the assertion is on the UNQUOTED value, which is
	// the text the escape stands for. Checking ValidString on the quoted form passes
	// even with the boundary logic deleted, because the escaping hides the damage.
	long := strings.Repeat("a", 159) + runes
	quoted := oneLine([]byte(long))
	if !strings.HasSuffix(quoted, "…") {
		t.Fatalf("oneLine(%d bytes) = %q, want it truncated and ellipsised", len(long), quoted)
	}
	unquoted, err := strconv.Unquote(strings.TrimSuffix(quoted, "…"))
	if err != nil {
		t.Fatalf("oneLine returned an unquotable string %q: %v", quoted, err)
	}
	if !utf8.ValidString(unquoted) {
		t.Errorf("oneLine truncated inside a rune: %q unquotes to invalid UTF-8 %q", quoted, unquoted)
	}
	if strings.Contains(quoted, `\x`) {
		t.Errorf("oneLine(%d bytes) = %q, want no escaped byte: an escaped continuation byte is a rune split in half", len(long), quoted)
	}

	// truncateError: every limit from 1 to the message length, because a fix that
	// only handles the one limit a test names is a fix that survives until the message
	// changes. The loop is cheap and covers every possible split point.
	msg := strings.Repeat(runes, 200)
	for limit := 1; limit <= len(msg); limit++ {
		got := truncateError(errors.New(msg), limit)
		if !utf8.ValidString(got) {
			t.Fatalf("truncateError(%d bytes, limit %d) returned invalid UTF-8: %q", len(msg), limit, got)
		}
		if len([]byte(got)) > limit+len("…") {
			t.Fatalf("truncateError(limit %d) = %d bytes, want at most %d plus the ellipsis", limit, len(got), limit)
		}
	}
	// A short message is returned whole, including its multi-byte runes.
	if got := truncateError(errors.New(runes), 512); got != runes {
		t.Errorf("truncateError of a message under the limit = %q, want it untouched", got)
	}
}
