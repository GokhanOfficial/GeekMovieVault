package handler

import (
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"geekmovievault/internal/auth"
	"geekmovievault/internal/config"
	"geekmovievault/internal/provider"
	"geekmovievault/internal/proxy"
)

// Playback tests: GET /api/stream/play and GET /api/stream/hls.
//
// Two constraints shape all of these.
//
//   - The media URL policy refuses loopback and plain http unconditionally, and
//     no MEDIA_HOSTS entry can undo that (the address check runs before the
//     allow-list). Every test that has to reach an httptest upstream therefore
//     injects the policy, exactly as the proxy package's own tests do, and says so.
//   - The httptest TLS server's certificate is self-signed, so the streamer's
//     manifest client has to trust it. That is also injected, by
//     proxy.WithManifestClient, rather than weakened in production code.

// playbackHandler builds a handler whose streamer can reach local test upstreams.
//
// The candidate the fake provider resolves is replaced per test; everything else
// (catalogue, database, auth middleware) is the shared harness.
func playbackHandler(t *testing.T, mutate func(*fakeSources, *proxy.Streamer)) (*Handler, *fakeSources) {
	t.Helper()
	h, _, fake := newTestHandlerWithSources(t)

	cfg := &config.Config{
		ProxyChunkSize:            1024,
		ProxyMaxConns:             10,
		ProxyMaxConcurrentStreams: 2,
		ProxyIdleTimeout:          time.Second,
		ProxyRetryCount:           0,
		ProxyRetryDelay:           time.Millisecond,
		JWTSecret:                 h.Config.JWTSecret,
		JWTExpiryDays:             14,
	}
	// The handler's own Config is used by Play (policy + secret) and by the HLS
	// signature. The policy is opened for local hosts only through the injected
	// functions below; Config keeps validating https, so a candidate URL that is
	// not https is still refused.
	cfg.MediaHosts = "*"
	h.Config = cfg

	h.Streamer = proxy.NewStreamer(cfg, h.DB,
		proxy.WithManifestClient(trustingClient()),
		proxy.WithHTTPClient(trustingClient()),
		// Mirror the one rule every test still depends on: https only. Everything
		// else the real policy does (non-routable address ranges) is about reaching
		// the container network, and a loopback httptest server is exactly what a
		// test must be able to reach — see the file comment.
		proxy.WithURLPolicy(func(raw string) error {
			if !strings.HasPrefix(strings.ToLower(raw), "https://") {
				return errors.New("test policy: https only")
			}
			return nil
		}),
		proxy.WithHostPolicy(func(string) error { return nil }),
	)

	if mutate != nil {
		mutate(fake, h.Streamer)
	}
	return h, fake
}

// trustingClient is an http client that accepts the httptest server's self-signed
// certificate and rewrites nothing.
func trustingClient() *http.Client {
	return &http.Client{
		Timeout: 10 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // test-only, loopback
		},
	}
}

// hlsServer starts a TLS upstream and returns it.
func hlsServer(t *testing.T, handler http.HandlerFunc) *httptest.Server {
	t.Helper()
	srv := httptest.NewTLSServer(handler)
	t.Cleanup(srv.Close)
	return srv
}

// playURL builds a /api/stream/play request for one candidate.
func playURL(sourceID, media, mediaType, extra string) string {
	u := "/api/stream/play?src=" + url.QueryEscape(sourceID) + "&media=" + url.QueryEscape(media)
	if mediaType != "" {
		u += "&type=" + url.QueryEscape(mediaType)
	}
	return u + extra
}

// resolvedIDs returns a copy of the source ids Resolve was asked for, so a test can
// assert both "it ran" and "it ran for this id" without racing the fake's map.
func (f *fakeSources) resolvedIDs() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, len(f.resolveCalls))
	copy(out, f.resolveCalls)
	return out
}

// --- authentication ---

// TestPlayRefusesAnAnonymousCaller keeps the one route that resolves a provider URL
// behind a session. `download` is not an exemption: the retired route taught that
// lesson, and this one spends a third party's bandwidth.
func TestPlayRefusesAnAnonymousCaller(t *testing.T) {
	h, fake := playbackHandler(t, nil)

	rec := doGet(h.Play, playURL("stub:1080p:abcdef0123456789", "tmdb:movie:603", "movie", "&download=1"))
	statusIs(t, rec, http.StatusUnauthorized)
	bodyContains(t, rec, "giriş")

	if got := len(fake.resolvedIDs()); got != 0 {
		t.Errorf("%d provider resolves ran for an anonymous request", got)
	}
	var logs int
	if err := h.DB.Get(&logs, "SELECT COUNT(*) FROM download_logs"); err != nil {
		t.Fatal(err)
	}
	if logs != 0 {
		t.Errorf("%d download_logs rows were created for a rejected request", logs)
	}
}

// TestPlayRejectsAMalformedSourceID keeps junk from becoming a fan-out request.
//
// The id is provider:quality:hash. Three segments, and the first two are lowercase
// slugs — anything else never came from this server, and forwarding it would spend
// a resolve only to learn that.
func TestPlayRejectsAMalformedSourceID(t *testing.T) {
	h, fake := playbackHandler(t, nil)
	user := newUser(t, h.DB, "alice", false)

	for _, id := range []string{
		"",                            // absent
		"stub:1080p",                  // 2 segments
		"stub:1080p:aaa:bbb",          // 4 segments
		"Stub:1080p:abcdef0123456789", // uppercase provider
		"stub:1080P:abcdef0123456789", // uppercase quality
		"st ub:1080p:abcdef0123456789",
		"stub:1080p:ABCDEF0123456789", // uppercase hash
		"::",
		strings.Repeat("a", 201) + ":b:c",
	} {
		rec := doGet(h.Play, playURL(id, "tmdb:movie:603", "movie", ""), withUser(&user))
		statusIs(t, rec, http.StatusBadRequest)
		bodyContains(t, rec, "kimliği")
	}
	if got := len(fake.resolvedIDs()); got != 0 {
		t.Errorf("%d provider resolves ran for a malformed source id", got)
	}
}

// TestPlayRequiresSeasonAndEpisodeTogether mirrors /sources: the sidecar rejects a
// half-specified episode, so forwarding it spends a request to learn what the
// handler already knows.
func TestPlayRequiresSeasonAndEpisodeTogether(t *testing.T) {
	h, _ := playbackHandler(t, nil)
	user := newUser(t, h.DB, "alice", false)
	id := "stub:1080p:abcdef0123456789"

	for _, extra := range []string{"&season=1", "&episode=2", "&season=0&episode=2"} {
		rec := doGet(h.Play, playURL(id, "tmdb:serie:1396", "serie", extra), withUser(&user))
		statusIs(t, rec, http.StatusBadRequest)
		bodyContains(t, rec, "season")
	}
	rec := doGet(h.Play, playURL(id, "tmdb:movie:603", "movie", "&season=1&episode=1"), withUser(&user))
	statusIs(t, rec, http.StatusBadRequest)
	bodyContains(t, rec, "film")
}

// TestPlayAnswersAGoneSourceWith404 is the documented recovery path: the provider
// re-signs its URLs between the list and the click, so the id names nothing and the
// client's answer is "refresh the list", not "the server is broken".
func TestPlayAnswersAGoneSourceWith404(t *testing.T) {
	h, fake := playbackHandler(t, func(f *fakeSources, _ *proxy.Streamer) {
		f.resolveErr = provider.ErrSourceGone
	})
	user := newUser(t, h.DB, "alice", false)

	rec := doGet(h.Play, playURL("stub:1080p:abcdef0123456789", "tmdb:movie:603", "movie", ""), withUser(&user))
	statusIs(t, rec, http.StatusNotFound)
	bodyContains(t, rec, "artık mevcut değil")
	if got := len(fake.resolvedIDs()); got != 1 {
		t.Errorf("Resolve ran %d times, want 1", got)
	}
}

// TestPlayAnswersAStaleSourceWith409 is Part C's handler half.
//
// The two failures are different things and the client acts on them differently:
// 404 means the row the viewer clicked is not in the answer at all, 409 means the
// row is out of date and refreshing the list will fix it. Only the second one is
// recoverable, and the code is stable so a client can branch on it rather than
// parsing Turkish.
func TestPlayAnswersAStaleSourceWith409(t *testing.T) {
	h, fake := playbackHandler(t, func(f *fakeSources, _ *proxy.Streamer) {
		f.resolveErr = provider.ErrSourceAmbiguous
	})
	user := newUser(t, h.DB, "alice", false)

	rec := doGet(h.Play, playURL("stub:1080p:abcdef0123456789", "tmdb:movie:603", "movie", ""), withUser(&user))
	statusIs(t, rec, http.StatusConflict)
	bodyContains(t, rec, `"code":"source_stale"`)
	bodyContains(t, rec, "kaynak listesini yenileyin")
	if got := len(fake.resolvedIDs()); got != 1 {
		t.Errorf("Resolve ran %d times, want 1", got)
	}
}

// TestPlayMapsProviderFailuresToTheRightStatus keeps the client able to tell a
// retryable outage from a rejection. A blanket 502 would make the UI say the same
// thing for "try again in a minute" and "this title cannot be played".
func TestPlayMapsProviderFailuresToTheRightStatus(t *testing.T) {
	cases := []struct {
		err  error
		want int
	}{
		{provider.ErrUnavailable, http.StatusServiceUnavailable},
		{provider.ErrTimeout, http.StatusGatewayTimeout},
		{provider.ErrBadRequest, http.StatusBadRequest},
		{errors.New("something else"), http.StatusBadGateway},
	}
	for _, tc := range cases {
		h, _ := playbackHandler(t, func(f *fakeSources, _ *proxy.Streamer) { f.resolveErr = tc.err })
		user := newUser(t, h.DB, "alice", false)
		rec := doGet(h.Play, playURL("stub:1080p:abcdef0123456789", "tmdb:movie:603", "movie", ""), withUser(&user))
		if rec.Code != tc.want {
			t.Errorf("%v → status %d, want %d", tc.err, rec.Code, tc.want)
		}
	}
}

// --- HLS playback ---

const testMaster = `#EXTM3U
#EXT-X-STREAM-INF:BANDWIDTH=1200000,RESOLUTION=1280x720
https://cdn.example/hls/abc/720p
#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID="aud",NAME="Türkçe",DEFAULT=YES,URI="https://cdn.example/hls/abc/tr.m3u8"
`

// TestPlayRewritesAMasterPlaylistAndLeaksNoUpstreamHost is the contract of the HLS
// path. The browser cannot fetch the CDN (cross-origin, no CORS, and text/html on
// our origin is a session-riding primitive), so every resource URL must point back
// at this server, signed — and no upstream host may appear anywhere a client can
// see.
func TestPlayRewritesAMasterPlaylistAndLeaksNoUpstreamHost(t *testing.T) {
	upstream := hlsServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/hls/abc/master.m3u8" {
			w.Header().Set("Content-Type", "application/x-mpegURL")
			_, _ = io.WriteString(w, testMaster)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	})

	h, _ := playbackHandler(t, func(f *fakeSources, _ *proxy.Streamer) {
		f.candidate = provider.Candidate{
			Provider: "stub",
			URL:      upstream.URL + "/hls/abc/master.m3u8",
			Headers:  map[string]string{"Referer": "https://stub.example/"},
			Quality:  "1080p",
			Format:   provider.FormatHLS,
			Lang:     "tr",
		}
	})
	user := newUser(t, h.DB, "alice", false)

	rec := doGet(h.Play, playURL("stub:1080p:abcdef0123456789", "tmdb:movie:603", "movie", ""), withUser(&user))
	statusIs(t, rec, http.StatusOK)

	if ct := rec.Header().Get("Content-Type"); ct != "application/vnd.apple.mpegurl; charset=utf-8" {
		t.Errorf("Content-Type = %q, want the HLS type", ct)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store (the signed URLs expire)", cc)
	}
	body := rec.Body.String()
	if !strings.HasPrefix(body, "#EXTM3U") {
		t.Fatalf("the body is not a playlist:\n%s", body)
	}

	// Every reference is an inner URL with all four signed parameters.
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if !strings.HasPrefix(line, "/api/stream/hls?") {
			t.Errorf("resource line is not an inner URL: %q", line)
			continue
		}
		q, err := url.Parse(line)
		if err != nil {
			t.Errorf("inner URL does not parse: %v", err)
			continue
		}
		for _, param := range []string{"u", "e", "p", "k"} {
			if q.Query().Get(param) == "" {
				t.Errorf("inner URL is missing %q: %s", param, line)
			}
		}
		if q.Query().Get("p") != "stub" {
			t.Errorf("provider tag = %q, want stub", q.Query().Get("p"))
		}
	}
	// URI="…" inside a tag is rewritten in place, not left absolute.
	if strings.Contains(body, `URI="https://`) {
		t.Errorf("a tag URI survived absolute:\n%s", body)
	}
	// No upstream host anywhere: the CDN name must not be visible to the client.
	for _, host := range []string{"cdn.example", "127.0.0.1", "localhost"} {
		if strings.Contains(body, host) {
			t.Errorf("host %q appears in the playlist body:\n%s", host, body)
		}
	}
}

// TestPlayRecordsManifestHostsSoSegmentsGetTheProviderHeaders is the widening the
// rotating playlist forces: segments live on cdn1..5.example, rotating per line, and
// none of those hosts is knowable before the playlist names them.
func TestPlayRecordsManifestHostsSoSegmentsGetTheProviderHeaders(t *testing.T) {
	var segmentReferer string
	upstream := hlsServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/master.m3u8":
			_, _ = io.WriteString(w, "#EXTM3U\n#EXTINF:10,\n"+upstreamURL(r)+"/seg.html\n")
		case r.URL.Path == "/seg.html":
			segmentReferer = r.Header.Get("Referer")
			w.Header().Set("Content-Type", "text/html")
			_, _ = io.WriteString(w, "\x47segment")
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})

	// The candidate names "stub", so that is the provider id whose headers the
	// registry records and the inner route looks up. Using a different id here would
	// make every URL travel without headers and the assertion below would fail for
	// the wrong reason.
	h, _ := playbackHandler(t, func(f *fakeSources, _ *proxy.Streamer) {
		f.candidate = provider.Candidate{
			Provider: "stub",
			URL:      upstream.URL + "/master.m3u8",
			Headers:  map[string]string{"Referer": "https://stub.example/"},
			Quality:  "1080p",
			Format:   provider.FormatHLS,
		}
	})
	user := newUser(t, h.DB, "alice", false)

	rec := doGet(h.Play, playURL("stub:1080p:abcdef0123456789", "tmdb:movie:603", "movie", ""), withUser(&user))
	statusIs(t, rec, http.StatusOK)

	inner := firstResourceLine(t, rec.Body.String())
	q, err := url.Parse(inner)
	if err != nil {
		t.Fatal(err)
	}
	segRec := doGet(h.HLS, inner)
	if segRec.Code != http.StatusOK {
		t.Fatalf("segment status = %d (body %s)", segRec.Code, segRec.Body.String())
	}
	// The segment host was named by the manifest, so it may receive the Referer.
	if segmentReferer != "https://stub.example/" {
		t.Errorf("segment Referer = %q, want the provider's", segmentReferer)
	}
	// And the segment is relayed as video, not as the text/html the CDN declared.
	if ct := segRec.Header().Get("Content-Type"); ct != "video/mp2t" {
		t.Errorf("segment Content-Type = %q, want video/mp2t", ct)
	}
	if segRec.Body.String() != "\x47segment" {
		t.Errorf("segment body = %q", segRec.Body.String())
	}
	// Signed but with no provider-host registration for anywhere else.
	if q.Query().Get("p") != "stub" {
		t.Errorf("provider tag = %q", q.Query().Get("p"))
	}
}

// upstreamURL recovers the server URL from inside its own handler.
func upstreamURL(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

// firstResourceLine returns the first non-comment, non-empty line of a playlist.
func firstResourceLine(t *testing.T, body string) string {
	t.Helper()
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		return line
	}
	t.Fatalf("the playlist names no resource:\n%s", body)
	return ""
}

// TestInnerHLSSignatureIsTheOnlyWayIn covers the whole boundary of /hls: an
// unsigned request, a tampered URL, a moved expiry and a wrong provider tag are all
// refused, and a signature minted for a different URL does not carry over.
func TestInnerHLSSignatureIsTheOnlyWayIn(t *testing.T) {
	upstream := hlsServer(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "bytes")
	})
	h, _ := playbackHandler(t, nil)

	secret := h.Config.JWTSecret
	expiry := auth.HLSURLExpiry(time.Minute)
	raw := upstream.URL + "/seg.html"

	mk := func(u string, e int64, p string) string {
		encoded := base64.RawURLEncoding.EncodeToString([]byte(u))
		sig := auth.SignHLSURL(secret, encoded, e, p)
		v := url.Values{}
		v.Set("u", encoded)
		v.Set("e", strconv.FormatInt(e, 10))
		v.Set("p", p)
		v.Set("k", sig)
		return "/api/stream/hls?" + v.Encode()
	}

	t.Run("valid", func(t *testing.T) {
		rec := doGet(h.HLS, mk(raw, expiry, "stub"))
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d (body %s)", rec.Code, rec.Body.String())
		}
		if rec.Body.String() != "bytes" {
			t.Errorf("body = %q", rec.Body.String())
		}
	})
	t.Run("unsigned", func(t *testing.T) {
		v := url.Values{}
		v.Set("u", base64.RawURLEncoding.EncodeToString([]byte(raw)))
		v.Set("e", strconv.FormatInt(expiry, 10))
		v.Set("p", "stub")
		rec := doGet(h.HLS, "/api/stream/hls?"+v.Encode())
		statusIs(t, rec, http.StatusForbidden)
	})
	t.Run("tampered URL", func(t *testing.T) {
		// The signature was minted for raw; swapping u for another URL must fail.
		encodedOther := base64.RawURLEncoding.EncodeToString([]byte(upstream.URL + "/other.html"))
		v := url.Values{}
		v.Set("u", encodedOther)
		v.Set("e", strconv.FormatInt(expiry, 10))
		v.Set("p", "stub")
		v.Set("k", auth.SignHLSURL(secret, base64.RawURLEncoding.EncodeToString([]byte(raw)), expiry, "stub"))
		rec := doGet(h.HLS, "/api/stream/hls?"+v.Encode())
		statusIs(t, rec, http.StatusForbidden)
	})
	t.Run("expired", func(t *testing.T) {
		past := time.Now().Add(-time.Minute).Unix()
		rec := doGet(h.HLS, mk(raw, past, "stub"))
		statusIs(t, rec, http.StatusForbidden)
		bodyContains(t, rec, "süresi doldu")
	})
	t.Run("another provider tag", func(t *testing.T) {
		// The signature binds the provider tag, so it cannot be swapped to make a
		// different provider's headers available to this URL.
		encoded := base64.RawURLEncoding.EncodeToString([]byte(raw))
		v := url.Values{}
		v.Set("u", encoded)
		v.Set("e", strconv.FormatInt(expiry, 10))
		v.Set("p", "other")
		v.Set("k", auth.SignHLSURL(secret, encoded, expiry, "stub"))
		rec := doGet(h.HLS, "/api/stream/hls?"+v.Encode())
		statusIs(t, rec, http.StatusForbidden)
	})
	t.Run("no signature format", func(t *testing.T) {
		encoded := base64.RawURLEncoding.EncodeToString([]byte(raw))
		v := url.Values{}
		v.Set("u", encoded)
		v.Set("e", strconv.FormatInt(expiry, 10))
		v.Set("p", "stub")
		v.Set("k", "not-a-signature")
		rec := doGet(h.HLS, "/api/stream/hls?"+v.Encode())
		statusIs(t, rec, http.StatusForbidden)
	})
}

// TestNestedPlaylistReusesTheParentExpiry keeps a player that reloads a variant
// playlist from extending its own lifetime: the variant's URLs carry the same
// `e`, so the chain dies when the master playlist's URLs do.
func TestNestedPlaylistReusesTheParentExpiry(t *testing.T) {
	upstream := hlsServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/master.m3u8":
			_, _ = io.WriteString(w, "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=1\n"+upstreamURL(r)+"/variant\n")
		case "/variant":
			_, _ = io.WriteString(w, "#EXTM3U\n#EXTINF:10,\n"+upstreamURL(r)+"/seg.html\n")
		case "/seg.html":
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = io.WriteString(w, "\x47seg")
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})

	h, _ := playbackHandler(t, func(f *fakeSources, _ *proxy.Streamer) {
		f.candidate = provider.Candidate{
			Provider: "stub", URL: upstream.URL + "/master.m3u8", Format: provider.FormatHLS,
		}
	})
	user := newUser(t, h.DB, "alice", false)

	rec := doGet(h.Play, playURL("stub:1080p:abcdef0123456789", "tmdb:movie:603", "movie", ""), withUser(&user))
	statusIs(t, rec, http.StatusOK)
	masterBody := rec.Body.String()

	variant := firstResourceLine(t, masterBody)
	masterQ, _ := url.Parse(variant)
	if masterQ.Query().Get("m") != "1" {
		t.Errorf("the STREAM-INF variant is not marked as a manifest: %s", variant)
	}

	nested := doGet(h.HLS, variant)
	statusIs(t, nested, http.StatusOK)
	segLine := firstResourceLine(t, nested.Body.String())
	segQ, err := url.Parse(segLine)
	if err != nil {
		t.Fatal(err)
	}
	if segQ.Query().Get("e") != masterQ.Query().Get("e") {
		t.Errorf("nested expiry = %q, want the parent's %q",
			segQ.Query().Get("e"), masterQ.Query().Get("e"))
	}
	if segQ.Query().Get("m") != "" {
		t.Errorf("a segment was marked as a manifest: %s", segLine)
	}

	segRec := doGet(h.HLS, segLine)
	statusIs(t, segRec, http.StatusOK)
	if segRec.Body.String() != "\x47seg" {
		t.Errorf("segment body = %q", segRec.Body.String())
	}
}

// TestSegmentOnAnUnrecordedHostGetsNoProviderHeaders is the other side of the
// widening. A signed URL is not a licence to send the provider's credentials
// anywhere: the host must be one the provider's own manifest named.
func TestSegmentOnAnUnrecordedHostGetsNoProviderHeaders(t *testing.T) {
	var mu sync.Mutex
	var gotReferer string
	stranger := hlsServer(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		gotReferer = r.Header.Get("Referer")
		mu.Unlock()
		_, _ = io.WriteString(w, "bytes")
	})

	h, _ := playbackHandler(t, nil)
	// A provider id no other test in this package uses. The registry is
	// process-wide and its entries outlive one test, so a shared id would let an
	// earlier test's recorded hosts answer this one's question.
	const lonely = "lonely-provider"
	rememberProviderHeaders(lonely, map[string]string{"Referer": "https://stub.example/"})

	secret := h.Config.JWTSecret
	expiry := auth.HLSURLExpiry(time.Minute)
	encoded := base64.RawURLEncoding.EncodeToString([]byte(stranger.URL + "/seg.html"))
	v := url.Values{}
	v.Set("u", encoded)
	v.Set("e", strconv.FormatInt(expiry, 10))
	v.Set("p", lonely)
	v.Set("k", auth.SignHLSURL(secret, encoded, expiry, lonely))

	rec := doGet(h.HLS, "/api/stream/hls?"+v.Encode())
	statusIs(t, rec, http.StatusOK)
	mu.Lock()
	defer mu.Unlock()
	if gotReferer != "" {
		t.Errorf("Referer = %q reached a host the manifest never named", gotReferer)
	}
}

// TestPlayCountsADownloadOncePerSession keeps the admin panel's usage report
// truthful for HLS: the same (user, media, type) inside 12 h must not create a row
// per attempt.
func TestPlayCountsADownloadOncePerSession(t *testing.T) {
	upstream := hlsServer(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, testMaster)
	})
	h, _ := playbackHandler(t, func(f *fakeSources, _ *proxy.Streamer) {
		f.candidate = provider.Candidate{
			Provider: "stub", URL: upstream.URL + "/master.m3u8", Format: provider.FormatHLS,
		}
	})
	user := newUser(t, h.DB, "alice", false)

	for i := 0; i < 3; i++ {
		rec := doGet(h.Play, playURL("stub:1080p:abcdef0123456789", "tmdb:movie:603", "movie", "&download=1"),
			withUser(&user))
		statusIs(t, rec, http.StatusOK)
		if cd := rec.Header().Get("Content-Disposition"); !strings.HasPrefix(cd, "attachment") {
			t.Errorf("Content-Disposition = %q, want attachment", cd)
		}
	}
	var logs int
	if err := h.DB.Get(&logs, "SELECT COUNT(*) FROM download_logs"); err != nil {
		t.Fatal(err)
	}
	if logs != 1 {
		t.Errorf("%d download_logs rows for three downloads of one title, want 1", logs)
	}
	// The row must also be CLOSED. Creating it and never updating it left every
	// row at completed=0 with 0 bytes, so the dashboard's transfer total was
	// structurally zero and updateDownloadLog had no caller at all.
	var completed int
	if err := h.DB.Get(&completed, "SELECT COUNT(*) FROM download_logs WHERE completed = 1"); err != nil {
		t.Fatal(err)
	}
	if completed != 1 {
		t.Errorf("%d rows marked completed, want 1: the play must close its own log row", completed)
	}
}

// TestPlayRecordsTheByteCountOfAnMp4Download is the half that can be measured:
// an MP4 play goes through ProxyStream, which knows exactly how many bytes it
// copied, and that number has to reach the row the dashboard sums.
func TestPlayRecordsTheByteCountOfAnMp4Download(t *testing.T) {
	const payload = "0123456789abcdef"
	upstream := hlsServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "video/mp4")
		_, _ = io.WriteString(w, payload)
	})
	h, _ := playbackHandler(t, func(f *fakeSources, _ *proxy.Streamer) {
		f.candidate = provider.Candidate{
			Provider: "stub", URL: upstream.URL + "/movie.mp4", Format: provider.FormatMP4,
		}
	})
	user := newUser(t, h.DB, "alice", false)

	rec := doGet(h.Play, playURL("stub:1080p:abcdef0123456789", "tmdb:movie:603", "movie", "&download=1"),
		withUser(&user))
	statusIs(t, rec, http.StatusOK)

	// The update runs in a goroutine after the copy, so poll rather than assume it
	// has landed by the time the handler returns.
	deadline := time.Now().Add(2 * time.Second)
	var bytes int64
	for time.Now().Before(deadline) {
		if err := h.DB.Get(&bytes, "SELECT COALESCE(SUM(bytes_transferred), 0) FROM download_logs"); err != nil {
			t.Fatal(err)
		}
		if bytes > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if bytes != int64(len(payload)) {
		t.Errorf("bytes_transferred = %d, want %d", bytes, len(payload))
	}
}

// TestPlayRejectsACandidateOutsideTheMediaPolicy keeps a hostile provider answer
// from being fetched: the URL is a third party's, and http is not https.
func TestPlayRejectsACandidateOutsideTheMediaPolicy(t *testing.T) {
	h, _ := playbackHandler(t, func(f *fakeSources, _ *proxy.Streamer) {
		f.candidate = provider.Candidate{
			Provider: "stub", URL: "http://cdn.example/plain.mp4", Format: provider.FormatMP4,
		}
	})
	user := newUser(t, h.DB, "alice", false)

	rec := doGet(h.Play, playURL("stub:1080p:abcdef0123456789", "tmdb:movie:603", "movie", ""), withUser(&user))
	statusIs(t, rec, http.StatusBadGateway)
	bodyContains(t, rec, "politika")
}

// TestPlayStreamsMP4WithRange is the byte path: the existing streamer, unchanged,
// so seeking keeps working.
func TestPlayStreamsMP4WithRange(t *testing.T) {
	upstream := hlsServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Range") != "bytes=0-1023" {
			t.Errorf("upstream Range = %q", r.Header.Get("Range"))
		}
		w.Header().Set("Content-Range", "bytes 0-1023/4096")
		w.Header().Set("Content-Type", "video/mp4")
		w.WriteHeader(http.StatusPartialContent)
		_, _ = io.WriteString(w, strings.Repeat("v", 1024))
	})

	h, _ := playbackHandler(t, func(f *fakeSources, _ *proxy.Streamer) {
		f.candidate = provider.Candidate{
			Provider: "stub", URL: upstream.URL + "/movie.mp4", Format: provider.FormatMP4,
		}
	})
	user := newUser(t, h.DB, "alice", false)

	rec := doGet(h.Play, playURL("stub:1080p:abcdef0123456789", "tmdb:movie:603", "movie", ""),
		withUser(&user), func(r *http.Request) { r.Header.Set("Range", "bytes=0-1023") })
	statusIs(t, rec, http.StatusPartialContent)
	if got := rec.Header().Get("Content-Range"); got != "bytes 0-1023/4096" {
		t.Errorf("Content-Range = %q", got)
	}
	if rec.Body.Len() != 1024 {
		t.Errorf("body = %d bytes, want 1024", rec.Body.Len())
	}
}

// TestHLSAnswersServiceUnavailableWithoutAStreamer pins the guard that was dead code.
//
// The nil check sat BELOW `h.Streamer.ValidateMediaURL(target)` in the same handler, so a
// deployment with proxy streaming disabled reached a nil dereference first: the recovered
// panic answers 500, and every playlist fetch the player makes repeats it. The 503 the
// check was written for only existed in the source text.
//
// The media policy is checked before the signature expiry for its own reasons (an
// anonymous caller must not be able to probe hosts), so the dereference is genuinely the
// first thing a signed request touches — this test sends a fully valid one.
func TestHLSAnswersServiceUnavailableWithoutAStreamer(t *testing.T) {
	h, _ := playbackHandler(t, nil)
	h.Streamer = nil

	expiry := auth.HLSURLExpiry(time.Minute)
	encoded := base64.RawURLEncoding.EncodeToString([]byte("https://example.test/seg.html"))
	v := url.Values{}
	v.Set("u", encoded)
	v.Set("e", strconv.FormatInt(expiry, 10))
	v.Set("p", "stub")
	v.Set("k", auth.SignHLSURL(h.Config.JWTSecret, encoded, expiry, "stub"))

	rec := doGet(h.HLS, "/api/stream/hls?"+v.Encode())

	statusIs(t, rec, http.StatusServiceUnavailable)
	bodyContains(t, rec, "yapılandırılmamış")
}

func BenchmarkRewriteHLS_2000Segments(b *testing.B) {
	h := &Handler{Config: &config.Config{JWTSecret: "a-jwt-secret-long-enough-for-the-tests-0123456789"}}
	var playlist strings.Builder
	playlist.WriteString("#EXTM3U\n")
	for i := range 2000 {
		fmt.Fprintf(&playlist, "#EXTINF:6.000,\nsegment-%05d.ts\n", i)
	}
	data := []byte(playlist.String())
	b.ReportAllocs()
	for b.Loop() {
		_, refs, err := proxy.RewriteHLS(data, h.hlsRewriteContext("https://cdn.example/video/index.m3u8", 1800000000, "provider-a"))
		if err != nil || len(refs) != 2000 {
			b.Fatal(err, len(refs))
		}
	}
}

func TestInnerHLSURLWireFormat(t *testing.T) {
	h := &Handler{Config: &config.Config{JWTSecret: "fixture-secret"}}
	for _, manifest := range []bool{false, true} {
		rw := h.hlsRewriteContext("https://cdn.test/index.m3u8", 1800000000, "a &b+")
		sign := rw.Sign
		if manifest {
			sign = rw.SignManifest
		}
		got := sign("https://cdn.test/a.ts?x=1")
		want := "/api/stream/hls?e=1800000000&k=iX6qkE6-cAl2Ufy-hUT-IA"
		if manifest {
			want += "&m=1"
		}
		want += "&p=a+%26b%2B&u=aHR0cHM6Ly9jZG4udGVzdC9hLnRzP3g9MQ"
		if got != want {
			t.Errorf("got %s", got)
		}
	}
}

// TestStreamProxyRetiredContract verifies the retired /api/stream/proxy route
// enforces auth before 410, creates no download_logs, never echoes caller input,
// and points authenticated callers at /api/media/{id}/sources.
func TestStreamProxyRetiredContract(t *testing.T) {
	h, _ := newTestHandler(t)
	user := newUser(t, h.DB, "alice", false)

	for _, target := range []string{
		"/api/stream/proxy?media_id=1&type=movie&download=1",
		"/api/stream/proxy?media_id=1&type=movie",
	} {
		rec := doGet(h.StreamProxy, target)
		statusIs(t, rec, http.StatusUnauthorized)
		if strings.Contains(rec.Body.String(), "/sources") {
			t.Errorf("anonymous %s leaked replacement route: %s", target, rec.Body.String())
		}
	}
	var logs int
	if err := h.DB.Get(&logs, "SELECT COUNT(*) FROM download_logs"); err != nil || logs != 0 {
		t.Fatalf("download_logs = %d (err=%v), want 0 for rejected requests", logs, err)
	}

	for _, target := range []string{
		"/api/stream/proxy?media_id=1&type=movie&video_idx=0&download=1",
		"/api/stream/proxy?media_id=1&type=movie&download=1&filename=../../etc/passwd",
		"/api/stream/proxy?url=https://evil.example/x.mkv",
		"/api/stream/proxy",
	} {
		rec := doGet(h.StreamProxy, target, withUser(&user))
		statusIs(t, rec, http.StatusGone)
		body := rec.Body.String()
		for _, forbidden := range []string{"evil.example", "cdn.example", "passwd", "http://", "https://", "video_idx", "media_id"} {
			if strings.Contains(body, forbidden) {
				t.Errorf("%s: body leaks %q: %s", target, forbidden, body)
			}
		}
		if !strings.Contains(body, "/api/media/{id}/sources") {
			t.Errorf("%s: body missing replacement route: %s", target, body)
		}
	}
}
