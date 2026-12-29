package provider

// client_test.go exercises the client against httptest servers that speak the
// shapes in sidecar/CONTRACT.md, never against the real sidecar. The live check
// belongs to the sidecar's own registry-check.mjs (task 2); a unit test that dialled the
// compose network would fail on a developer laptop and pass in CI for reasons
// that have nothing to do with this code.
//
// The JSON literals below are copied from the contract: the /streams example,
// the /healthz example (including the `broken` entry with loaded:false and an
// error string) and the /providers example. Where the contract shows one
// example, the shapes it names in prose are covered too — a `{}` failure body,
// a proxy 503 with no body, and a candidate with every field empty.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"geekmovievault/internal/config"
)

// --- helpers ---

// newTestConfig is a config whose media policy allows the public hosts the test
// candidates use and nothing else. Keeping the allow-list closed is deliberate:
// with an empty list every public host is allowed, which would hide a bug in
// which host the client actually checks.
func newTestConfig(t *testing.T) *config.Config {
	t.Helper()
	return &config.Config{
		ProviderBaseURL:     "http://provider.invalid:8090",
		ProviderTimeout:     20 * time.Second,
		ProviderTotalBudget: 25 * time.Second,
		MediaHosts:          "cdn.example.test,*.cdn1.example",
	}
}

// newTestClient points a client at a test server and shortens the fan-out
// budget, so a test that exercises the client deadline does not wait 27 seconds
// for it.
func newTestClient(t *testing.T, srv *httptest.Server, opts ...Option) *Client {
	t.Helper()
	base := []Option{
		WithBaseURL(srv.URL),
		WithHTTPClient(srv.Client()),
	}
	return NewClient(newTestConfig(t), append(base, opts...)...)
}

// streamsServer serves one fixed /streams answer and counts how many times it
// was asked. The count is what the cache tests assert on.
func streamsServer(t *testing.T, status int, body string) (*httptest.Server, *atomic.Int64) {
	t.Helper()
	var hits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/streams" {
			t.Errorf("unexpected path %q, want /streams", r.URL.Path)
		}
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv, &hits
}

// happyBody is CONTRACT.md's /streams example: one HLS candidate with headers, a
// second provider that timed out, and partial:true.
const happyBody = `{
  "streams": [
    {"provider": "provider-a", "url": "https://cdn.example.test/cdn/hls/abc/master.m3u8?md5=sig",
     "headers": {"User-Agent": "Mozilla/5.0", "Referer": "https://provider-a.example/"},
     "quality": "1080p", "format": "hls", "lang": ""},
    {"provider": "provider-b", "url": "https://cdn.example.test/media/def.mp4?md5=sig2",
     "headers": {}, "quality": "720p", "format": "mp4", "lang": "tr"}
  ],
  "partial": true,
  "failed": [{"provider": "provider-c", "error": "timeout"}]
}`

func decodeSourcesResult(t *testing.T, result SourcesResult) string {
	t.Helper()
	raw, err := json.Marshal(result)
	if err != nil {
		t.Fatalf("marshal SourcesResult: %v", err)
	}
	return string(raw)
}

// --- happy path ---

func TestSourcesHappyPathHasNoURLAndNoHeaders(t *testing.T) {
	srv, _ := streamsServer(t, http.StatusOK, happyBody)
	client := newTestClient(t, srv)

	result, err := client.Sources(context.Background(), StreamRequest{TMDBID: 603, MediaType: "movie"})
	if err != nil {
		t.Fatalf("Sources: %v", err)
	}
	if len(result.Sources) != 2 {
		t.Fatalf("got %d sources, want 2: %+v", len(result.Sources), result.Sources)
	}

	// The id must be provider:quality:<16 hex> — the same shape SourceID mints and
	// the play route validates. Asserting only that two ids differ would pass
	// even if the client invented its own id format, and the play request would
	// then look up an id the listing never produced.
	for _, source := range result.Sources {
		if !sourceIDPattern.MatchString(source.ID) {
			t.Errorf("source id %q does not match %s", source.ID, sourceIDPattern)
		}
	}

	// The security contract: the serialised client-facing result must contain
	// neither the CDN host nor any URL key. This is what stops a signed provider
	// link from reaching the browser.
	serialised := decodeSourcesResult(t, result)
	if strings.Contains(serialised, "cdn.example.test") {
		t.Errorf("SourcesResult leaked the CDN host: %s", serialised)
	}
	if strings.Contains(serialised, `"url"`) {
		t.Errorf("SourcesResult has a url field: %s", serialised)
	}
	// `headers` is now a BOOL (Source.NeedsHeaders) saying whether the candidate
	// carries any, so the row can warn that a copied direct link will not carry
	// them. The guard is therefore on the SHAPE, not the name: a body where any
	// `headers` value is not a bool is a header map or a header value, and that is
	// the leak. Weakening this to a name check would have let a
	// `map[string]string` through the moment the flag was added.
	for _, headerValue := range regexp.MustCompile(`"headers":([^,}]+)`).FindAllStringSubmatch(serialised, -1) {
		if headerValue[1] != "true" && headerValue[1] != "false" {
			t.Errorf("SourcesResult has a non-boolean headers value %s: %s", headerValue[1], serialised)
		}
	}
	// And no header NAME or VALUE may appear anywhere, whatever field carried it.
	for _, forbidden := range []string{"Referer", "Cookie", "User-Agent", "sec-fetch"} {
		if strings.Contains(serialised, forbidden) {
			t.Errorf("SourcesResult leaked the header %q: %s", forbidden, serialised)
		}
	}
	if strings.Contains(serialised, "md5=") {
		t.Errorf("SourcesResult leaked the signed query: %s", serialised)
	}

	// But the server-side candidate must still carry both, or the proxy has
	// nothing to replay.
	streams, err := client.Streams(context.Background(), StreamRequest{TMDBID: 603, MediaType: "movie"})
	if err != nil {
		t.Fatalf("Streams: %v", err)
	}
	if len(streams.Candidates) != 2 {
		t.Fatalf("got %d candidates, want 2", len(streams.Candidates))
	}
	first := streams.Candidates[0]
	if first.URL != "https://cdn.example.test/cdn/hls/abc/master.m3u8?md5=sig" {
		t.Errorf("candidate URL = %q, want the signed URL preserved", first.URL)
	}
	if first.Headers["Referer"] != "https://provider-a.example/" {
		t.Errorf("candidate headers = %+v, want the Referer preserved for the proxy", first.Headers)
	}
}

func TestSourcesPartialAndMissing(t *testing.T) {
	srv, _ := streamsServer(t, http.StatusOK, happyBody)
	client := newTestClient(t, srv)

	result, err := client.Sources(context.Background(), StreamRequest{TMDBID: 603, MediaType: "movie"})
	if err != nil {
		t.Fatalf("Sources: %v", err)
	}
	if !result.Partial {
		t.Errorf("Partial = false, want true: the body has a failed entry")
	}
	if len(result.Missing) != 1 || result.Missing[0] != "provider-c" {
		t.Fatalf("Missing = %v, want [provider-c]", result.Missing)
	}
}

// TestSourcesDerivesPartialRatherThanTrustingTheWireFlag pins the one place the
// two definitions of "partial" can be made to disagree.
//
// CONTRACT.md defines `partial` as exactly "failed is non-empty", and this client
// derives it from failed rather than decoding the flag. Every other fixture has
// the two consistent, so a mutation that decoded the wire flag and trusted it
// passed the whole suite. Here they contradict: partial:true with an empty failed
// list. Deriving says false — which is what the contract means, because there is
// no provider to report as missing.
func TestSourcesDerivesPartialRatherThanTrustingTheWireFlag(t *testing.T) {
	body := `{"streams":[{"provider":"a","url":"https://cdn.example.test/x.m3u8","quality":"1080p","format":"hls"}],"partial":true,"failed":[]}`
	srv, _ := streamsServer(t, http.StatusOK, body)

	result, err := newTestClient(t, srv).Sources(context.Background(), StreamRequest{TMDBID: 1, MediaType: "movie"})
	if err != nil {
		t.Fatalf("Sources: %v", err)
	}
	if result.Partial {
		t.Errorf("Partial = true for a body with partial:true and failed:[]; it must be derived from failed, not copied from the wire")
	}
	if len(result.Missing) != 0 {
		t.Errorf("Missing = %v, want none", result.Missing)
	}
}

// TestStreamsResponseBodyIsBounded pins maxResponseBytes. readBounded is correct
// — it reads limit+1 and errors rather than truncating — but raising the limit to
// 40 MiB passed every test before this one existed.
func TestStreamsResponseBodyIsBounded(t *testing.T) {
	// 1 byte over the cap, so the reader must reject rather than accept it.
	huge := strings.Repeat("x", maxResponseBytes+1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(huge))
	}))
	t.Cleanup(srv.Close)

	_, err := newTestClient(t, srv).Streams(context.Background(), StreamRequest{TMDBID: 1, MediaType: "movie"})
	if err == nil {
		t.Fatalf("Streams accepted a %d-byte body; the cap is %d", len(huge), maxResponseBytes)
	}
	if !errors.Is(err, ErrUnavailable) {
		t.Errorf("Streams error = %v, want ErrUnavailable for an over-sized body", err)
	}
}

// TestSourcesNoFailuresIsNotPartial pins the other side of the contract's rule:
// a fan-out with streams and no failures, and one with neither, are both
// successful complete answers.
func TestSourcesNoFailuresIsNotPartial(t *testing.T) {
	for name, body := range map[string]string{
		"streams":    `{"streams":[{"provider":"a","url":"https://cdn.example.test/x.m3u8","quality":"1080p","format":"hls"}],"partial":false,"failed":[]}`,
		"no streams": `{"streams":[],"partial":false,"failed":[]}`,
	} {
		t.Run(name, func(t *testing.T) {
			srv, _ := streamsServer(t, http.StatusOK, body)
			result, err := newTestClient(t, srv).Sources(context.Background(), StreamRequest{TMDBID: 1, MediaType: "movie"})
			if err != nil {
				t.Fatalf("Sources: %v", err)
			}
			if result.Partial {
				t.Errorf("Partial = true, want false when failed is empty")
			}
			if result.Missing == nil {
				t.Errorf("Missing is nil, want an empty non-nil slice so JSON is [] and not null")
			}
			if result.Sources == nil {
				t.Errorf("Sources is nil, want an empty non-nil slice")
			}
		})
	}
}

// --- ordering ---

func TestSourcesOrdering(t *testing.T) {
	// Deliberately out of order and interleaved: the expected result is HLS
	// before MP4, then 1080p, 720p, and unknown last within each format.
	//
	// The two `gamma` entries are identical in every ordering key but the URL, so
	// the final tiebreak (source id) is the only thing that can order them. That
	// pair is what makes the "stable across calls" claim testable at all: without
	// it, every remaining tie would be between different providers.
	const body = `{
	  "streams": [
	    {"provider": "zeta",  "url": "https://cdn.example.test/a.mp4",    "quality": "1080p", "format": "mp4"},
	    {"provider": "gamma", "url": "https://cdn.example.test/z1.mp4",   "quality": "720p",  "format": "mp4"},
	    {"provider": "alpha", "url": "https://cdn.example.test/b.m3u8",   "quality": "720p",  "format": "hls"},
	    {"provider": "alpha", "url": "https://cdn.example.test/c.m3u8",   "quality": "1080p", "format": "hls"},
	    {"provider": "beta",  "url": "https://cdn.example.test/d.m3u8",   "quality": "",      "format": "hls"},
	    {"provider": "gamma", "url": "https://cdn.example.test/z0.mp4",   "quality": "720p",  "format": "mp4"},
	    {"provider": "beta",  "url": "https://cdn.example.test/e.mp4",    "quality": "",      "format": "mp4"}
	  ],
	  "partial": false, "failed": []
	}`
	srv, _ := streamsServer(t, http.StatusOK, body)
	result, err := newTestClient(t, srv).Sources(context.Background(), StreamRequest{TMDBID: 1, MediaType: "movie"})
	if err != nil {
		t.Fatalf("Sources: %v", err)
	}

	type key struct{ provider, quality string }
	want := []key{
		{"alpha", "1080p"}, // HLS, highest quality
		{"alpha", "720p"},  // HLS, next quality
		{"beta", ""},       // HLS, unknown quality sorts last within the format
		{"zeta", "1080p"},  // MP4, highest quality
		{"gamma", "720p"},  // MP4, equal quality to the next: id tiebreak
		{"gamma", "720p"},  // ...
		{"beta", ""},       // MP4, unknown quality
	}
	if len(result.Sources) != len(want) {
		t.Fatalf("got %d sources, want %d", len(result.Sources), len(want))
	}
	for i, want := range want {
		got := result.Sources[i]
		if got.Provider != want.provider || got.Quality != want.quality {
			t.Errorf("position %d = %s/%q, want %s/%q (full list: %+v)",
				i, got.Provider, got.Quality, want.provider, want.quality, result.Sources)
		}
	}

	// The two gamma entries tie on format, quality and provider; the id decides,
	// so the relative order does not depend on which one the server happened to
	// emit first.
	if result.Sources[4].ID > result.Sources[5].ID {
		t.Errorf("same-provider tie is not ordered by id: %q then %q", result.Sources[4].ID, result.Sources[5].ID)
	}
}

func TestQualityRank(t *testing.T) {
	cases := map[string]int{
		"1080p":   1080,
		"720p":    720,
		"480p":    480,
		"1080":    1080,
		"1080p60": 1080,
		"":        -1,
		"auto":    -1,
		// The labels a real bundle emits, and the ranks they must get. The previous
		// version of this test asserted "4K" → 4 and explained it away as a
		// limitation, on the claim that "bundles that mean 4K emit 2160p". That
		// Some providers emit "4K UHD" and "2K QHD" verbatim, so the best stream
		// in the list would otherwise sort last without width-class handling.
		// below 480p and the player led with the worst one. These two cases pin the
		// corrected mapping.
		"4K UHD":           2160,
		"2K QHD":           1440,
		"4k":               2160,
		"uhd":              2160,
		"UHD 4K":           2160,
		"2160p":            2160,
		"1440p":            1440,
		"4K":               2160,
		"2K":               1440,
		"1080p · 1918×802": 1080,
		"1080p · Otomatik": 1080,
		"1918×802":         1080,
		"1920x800":         1080,
		"1280×536":         720,
		"3840x1600":        2160,
		"2560x1080":        1440,
		"854x480":          480,
		"640x360":          360,
	}
	for in, want := range cases {
		if got := qualityRank(in); got != want {
			t.Errorf("qualityRank(%q) = %d, want %d", in, got, want)
		}
	}
	// A hostile quality must not overflow into a negative rank that would sort it
	// above a real 1080p.
	if got := qualityRank("99999999999999999999p"); got <= 1080 {
		t.Errorf("qualityRank(long digits) = %d, want a saturated positive rank", got)
	}
}

// --- URL policy ---

func TestSourcesDropsNonHTTPS(t *testing.T) {
	const body = `{"streams":[
	  {"provider":"plainhttp","url":"http://cdn.example.test/x.mp4","quality":"1080p","format":"mp4"},
	  {"provider":"good","url":"https://cdn.example.test/y.mp4","quality":"720p","format":"mp4"}
	],"partial":true,"failed":[]}`
	srv, _ := streamsServer(t, http.StatusOK, body)
	result, err := newTestClient(t, srv).Sources(context.Background(), StreamRequest{TMDBID: 1, MediaType: "movie"})
	if err != nil {
		t.Fatalf("Sources: %v", err)
	}
	if len(result.Sources) != 1 || result.Sources[0].Provider != "good" {
		t.Fatalf("Sources = %+v, want only the https candidate", result.Sources)
	}
	if !slicesContain(result.Missing, "plainhttp") {
		t.Errorf("Missing = %v, want it to name the rejected provider", result.Missing)
	}
	if !result.Partial {
		t.Errorf("Partial = false, want true: a candidate was refused")
	}

	// The rejection reason is the policy's own text and must not echo the URL: the
	// Failure list is server-side, but it is built from provider-supplied strings
	// and one log line away from disk.
	streams, err := newTestClient(t, srv).Streams(context.Background(), StreamRequest{TMDBID: 1, MediaType: "movie"})
	if err != nil {
		t.Fatalf("Streams: %v", err)
	}
	var reason string
	for _, failure := range streams.Failed {
		if failure.Provider == "plainhttp" {
			reason = failure.Error
		}
	}
	if reason == "" {
		t.Fatalf("no Failure recorded for the rejected provider: %+v", streams.Failed)
	}
	if strings.Contains(reason, "http://cdn.example.test/x.mp4") || strings.Contains(reason, "md5") {
		t.Errorf("rejection reason echoed the URL: %q", reason)
	}
	if !strings.Contains(reason, "https") {
		t.Errorf("rejection reason = %q, want it to say the scheme is wrong", reason)
	}
}

func TestSourcesDropsLinkLocalLiteral(t *testing.T) {
	// 169.254.169.254 is the cloud metadata service. Two variants, because the
	// policy's two gates answer differently and each must hold:
	//   - http:// fails the scheme test first;
	//   - https:// passes the scheme test and must be stopped by the address check.
	// A client that only checked the scheme would let the second one through, and
	// the proxy would then fetch the instance's credentials.
	const body = `{"streams":[
	  {"provider":"scheme-first","url":"http://169.254.169.254/latest/meta-data/","quality":"1080p","format":"mp4"},
	  {"provider":"address-check","url":"https://169.254.169.254/latest/meta-data/","quality":"1080p","format":"mp4"},
	  {"provider":"good","url":"https://cdn.example.test/ok.mp4","quality":"720p","format":"mp4"}
	],"partial":true,"failed":[]}`

	srv, _ := streamsServer(t, http.StatusOK, body)
	client := newTestClient(t, srv)

	result, err := client.Sources(context.Background(), StreamRequest{TMDBID: 1, MediaType: "movie"})
	if err != nil {
		t.Fatalf("Sources: %v", err)
	}
	if len(result.Sources) != 1 || result.Sources[0].Provider != "good" {
		t.Fatalf("Sources = %+v, want only the public candidate", result.Sources)
	}
	serialised := decodeSourcesResult(t, result)
	if strings.Contains(serialised, "169.254.169.254") {
		t.Fatalf("link-local address reached the client-facing result: %s", serialised)
	}

	// Both reason paths, asserted separately, so a mutation that drops one gate is
	// caught rather than hidden behind the other.
	streams, err := client.Streams(context.Background(), StreamRequest{TMDBID: 1, MediaType: "movie"})
	if err != nil {
		t.Fatalf("Streams: %v", err)
	}
	reasons := map[string]string{}
	for _, failure := range streams.Failed {
		reasons[failure.Provider] = failure.Error
	}
	for _, provider := range []string{"scheme-first", "address-check"} {
		if reasons[provider] == "" {
			t.Errorf("provider %q was not recorded as failed: %+v", provider, streams.Failed)
		}
	}
	if !strings.Contains(reasons["scheme-first"], "https") {
		t.Errorf("http variant reason = %q, want the scheme gate", reasons["scheme-first"])
	}
	if !strings.Contains(reasons["address-check"], "non-routable") {
		t.Errorf("https variant reason = %q, want the non-routable address gate", reasons["address-check"])
	}
}

// TestSourcesRejectsHostOutsideAllowList checks the allow-list half of the
// policy, which an empty MediaHosts would silently disable.
func TestSourcesRejectsHostOutsideAllowList(t *testing.T) {
	const body = `{"streams":[
	  {"provider":"elsewhere","url":"https://evil.test/x.mp4","quality":"1080p","format":"mp4"},
	  {"provider":"allowed","url":"https://cdn.cdn1.example/y.mp4","quality":"720p","format":"mp4"}
	],"partial":true,"failed":[]}`
	srv, _ := streamsServer(t, http.StatusOK, body)
	result, err := newTestClient(t, srv).Sources(context.Background(), StreamRequest{TMDBID: 1, MediaType: "movie"})
	if err != nil {
		t.Fatalf("Sources: %v", err)
	}
	if len(result.Sources) != 1 || result.Sources[0].Provider != "allowed" {
		t.Fatalf("Sources = %+v, want only the allow-listed host", result.Sources)
	}
	if !slicesContain(result.Missing, "elsewhere") {
		t.Errorf("Missing = %v, want it to name the rejected provider", result.Missing)
	}
}

// --- headers ---

func TestFilterHeadersDropsCRLFAndNonAllowListed(t *testing.T) {
	// The sidecar already drops these (sidecar/src/normalize.js). The client does
	// it again because the header is replayed by THIS process on an outbound
	// request, and a boundary that only exists on the far side of a network hop is
	// removable by a deployment change.
	in := map[string]string{
		"User-Agent":      "Mozilla/5.0",
		"Referer":         "https://provider-a.example/\r\nX-Injected: yes",
		"Origin":          "https://provider-a.example",
		"Cookie":          "session=abc",
		"Accept":          "*/*",
		"Accept-Language": "tr",
		"X-Forwarded-For": "127.0.0.1", // not on the allow-list
		"Host":            "evil.test", // must never be replayable
	}
	got := filterHeaders(in)

	if _, ok := got["X-Forwarded-For"]; ok {
		t.Errorf("X-Forwarded-For survived the allow-list")
	}
	if _, ok := got["Host"]; ok {
		t.Errorf("Host survived the allow-list")
	}
	if _, ok := got["Referer"]; ok {
		t.Errorf("a Referer containing CR/LF survived: the proxy would send an injected header")
	}
	if got["User-Agent"] != "Mozilla/5.0" {
		t.Errorf("User-Agent = %q, want the allow-listed value", got["User-Agent"])
	}
	for _, name := range []string{"Origin", "Cookie", "Accept", "Accept-Language"} {
		if _, ok := got[name]; !ok {
			t.Errorf("allow-listed header %q was dropped", name)
		}
	}
	for name, value := range got {
		if strings.ContainsAny(value, "\r\n") {
			t.Errorf("header %q still contains CR or LF: %q", name, value)
		}
	}

	// A bundle's own spelling must be canonicalised to one key. Asserted with a
	// lowercase-only input because a map holding both spellings has no defined
	// winner — iteration order decides — so that is not a behaviour this code
	// can promise or a test can pin.
	lower := filterHeaders(map[string]string{"user-agent": "UA", "accept-language": "tr"})
	if got := lower["User-Agent"]; got != "UA" {
		t.Errorf("lowercase user-agent became %q, want the canonical User-Agent key", got)
	}
	if _, ok := lower["user-agent"]; ok {
		t.Errorf("headers kept the bundle's own spelling alongside the canonical one: %+v", lower)
	}
	if lower["Accept-Language"] != "tr" {
		t.Errorf("lowercase accept-language did not reach the canonical key: %+v", lower)
	}
}

// TestStreamsStripsInjectedHeaderEndToEnd pins that the filtering happens on the
// wire path, not only inside the helper: an httptest answer carrying the
// injection reaches the Candidate with the header removed and the candidate kept.
func TestStreamsStripsInjectedHeaderEndToEnd(t *testing.T) {
	const body = `{"streams":[{"provider":"p","url":"https://cdn.example.test/x.m3u8",
	  "headers":{"Referer":"https://ok.test/\r\nX-Injected: yes","User-Agent":"UA"},
	  "quality":"1080p","format":"hls"}],"partial":false,"failed":[]}`
	srv, _ := streamsServer(t, http.StatusOK, body)
	streams, err := newTestClient(t, srv).Streams(context.Background(), StreamRequest{TMDBID: 1, MediaType: "movie"})
	if err != nil {
		t.Fatalf("Streams: %v", err)
	}
	if len(streams.Candidates) != 1 {
		t.Fatalf("candidate was dropped; the header should be dropped instead: %+v", streams)
	}
	headers := streams.Candidates[0].Headers
	if _, ok := headers["Referer"]; ok {
		t.Errorf("the CR/LF Referer survived: %+v", headers)
	}
	if headers["User-Agent"] != "UA" {
		t.Errorf("the clean header was lost too: %+v", headers)
	}
}

// --- format inference ---

func TestInferFormat(t *testing.T) {
	cases := []struct {
		declared, url string
		want          Format
	}{
		{"hls", "https://h/x.mp4", FormatHLS},  // trust the sidecar over the path
		{"mp4", "https://h/x.m3u8", FormatMP4}, // ditto
		{"HLS", "https://h/x", FormatHLS},      // case-insensitive
		{"", "https://h/path/master.m3u8?md5=a", FormatHLS},
		{"", "https://h/path/MOVIE.M3U8", FormatHLS},
		{"", "https://h/path/file.mp4", FormatMP4},
		{"", "https://h/path/no-extension", FormatMP4},
		{"", "https://h/path?format=.m3u8", FormatMP4}, // the query is not a path
		{"garbage", "https://h/path/master.m3u8", FormatHLS},
	}
	for _, tc := range cases {
		if got := inferFormat(tc.declared, tc.url); got != tc.want {
			t.Errorf("inferFormat(%q, %q) = %q, want %q", tc.declared, tc.url, got, tc.want)
		}
	}
}

// --- request shape ---

func TestStreamsSendsTheContractBody(t *testing.T) {
	var got streamsRequestBody
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if ct := r.Header.Get("Content-Type"); ct != "application/json" {
			t.Errorf("Content-Type = %q, want application/json", ct)
		}
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Errorf("decode request body: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"streams":[],"partial":false,"failed":[]}`))
	}))
	t.Cleanup(srv.Close)

	_, err := newTestClient(t, srv).Streams(context.Background(), StreamRequest{
		TMDBID: 1399, MediaType: "series", Season: 1, Episode: 2, Filter: []string{"provider-a"},
	})
	if err != nil {
		t.Fatalf("Streams: %v", err)
	}
	// The id is a decimal STRING on the wire: the bundles take the number and
	// nothing else, and a JSON number would be a contract violation even though
	// Go would happily encode one.
	if got.ID != "1399" {
		t.Errorf("id = %q, want the numeric id as a string", got.ID)
	}
	if got.Type != "series" {
		t.Errorf("type = %q, want series", got.Type)
	}
	if got.Season == nil || *got.Season != 1 || got.Episode != 2 {
		t.Errorf("season/episode = %d/%d, want 1/2", *got.Season, got.Episode)
	}
	if len(got.Providers) != 1 || got.Providers[0] != "provider-a" {
		t.Errorf("providers = %v, want [provider-a]", got.Providers)
	}
}

// TestStreamsOmitsSeasonAndEpisodeForFilm pins the "0/absent for films" rule:
// sending season:0 would be a different request shape from the contract's.
func TestStreamsOmitsSeasonAndEpisodeForFilm(t *testing.T) {
	var raw map[string]json.RawMessage
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&raw); err != nil {
			t.Errorf("decode request body: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"streams":[],"partial":false,"failed":[]}`))
	}))
	t.Cleanup(srv.Close)

	if _, err := newTestClient(t, srv).Streams(context.Background(), StreamRequest{TMDBID: 603, MediaType: "movie"}); err != nil {
		t.Fatalf("Streams: %v", err)
	}
	for _, field := range []string{"season", "episode", "providers"} {
		if _, ok := raw[field]; ok {
			t.Errorf("film request body contains %q: %v", field, raw)
		}
	}
}

func TestStreamsRejectsInvalidRequestLocally(t *testing.T) {
	srv, hits := streamsServer(t, http.StatusOK, `{"streams":[],"partial":false,"failed":[]}`)
	client := newTestClient(t, srv)

	for name, req := range map[string]StreamRequest{
		"zero id":      {TMDBID: 0, MediaType: "movie"},
		"negative id":  {TMDBID: -1, MediaType: "movie"},
		"tv is bundle": {TMDBID: 1, MediaType: "tv"},
		"empty type":   {TMDBID: 1, MediaType: ""},
		"negative ep":  {TMDBID: 1, MediaType: "series", Season: 1, Episode: -1},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := client.Streams(context.Background(), req); !errors.Is(err, ErrBadRequest) {
				t.Fatalf("Streams(%+v) error = %v, want ErrBadRequest", req, err)
			}
		})
	}
	if hits.Load() != 0 {
		t.Errorf("%d requests reached the server for locally rejected input; want 0", hits.Load())
	}
}

// --- error taxonomy and deadlines ---

func TestStreamsServiceDownIsUnavailable(t *testing.T) {
	srv, _ := streamsServer(t, http.StatusServiceUnavailable, "")
	_, err := newTestClient(t, srv).Streams(context.Background(), StreamRequest{TMDBID: 1, MediaType: "movie"})
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("error = %v, want ErrUnavailable (a proxy 503 has no contract body)", err)
	}
}

func TestErrorCodesMapToSentinels(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
		want   error
	}{
		{"internal_error", 500, `{"error":"internal_error"}`, ErrUnavailable},
		{"provider_error", 502, `{"error":"provider_error","detail":"bundle threw"}`, ErrUnavailable},
		{"timeout", 504, `{"error":"timeout","detail":"p did not answer in time"}`, ErrTimeout},
		{"bad_request", 400, `{"error":"bad_request","detail":"\"type\" must be one of movie, series, anime"}`, ErrBadRequest},
		{"not_found", 404, `{"error":"not_found"}`, ErrBadRequest},
		{"method_not_allowed", 405, `{"error":"method_not_allowed"}`, ErrBadRequest},
		{"payload_too_large", 413, `{"error":"payload_too_large"}`, ErrBadRequest},
		// Judgement call, documented in classifyStatus: provider_unavailable is a
		// definitive "this provider cannot answer", so retrying is pointless.
		{"provider_unavailable", 404, `{"error":"provider_unavailable","detail":"provider x cannot list a catalogue"}`, ErrSourceGone},
		// No envelope at all: a proxy in front of the sidecar.
		{"bare 502", 502, ``, ErrUnavailable},
		{"bare 400", 400, `not json`, ErrBadRequest},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv, _ := streamsServer(t, tc.status, tc.body)
			_, err := newTestClient(t, srv).Streams(context.Background(), StreamRequest{TMDBID: 1, MediaType: "movie"})
			if !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
		})
	}
}

// TestStreamsHangPastBudgetIsAPartialSuccess is the contract's most important
// success path: a sidecar that never answers must not become an error, because
// the handler would then show a failure page over a title that may simply be
// slow.
func TestStreamsHangPastBudgetIsAPartialSuccess(t *testing.T) {
	srv := newHangingServer(t)

	client := newTestClient(t, srv, WithBudget(50*time.Millisecond))

	start := time.Now()
	result, err := client.Sources(context.Background(), StreamRequest{TMDBID: 1, MediaType: "movie"})
	elapsed := time.Since(start)

	if err != nil {
		t.Fatalf("Sources: %v, want a partial result and no error", err)
	}
	if elapsed > 3*time.Second {
		t.Errorf("Sources took %s, want it cut off near the budget", elapsed)
	}
	if !result.Partial {
		t.Errorf("Partial = false, want true for a cut-off fan-out")
	}
	// Missing is a list of PROVIDER names for the UI to render, and "sidecar" is
	// not a provider — it is this client's label for the exchange itself. It must
	// still count towards Partial, but it must not appear here or the viewer sees
	// a site that does not exist in the "could not be reached" list.
	if len(result.Missing) != 0 {
		t.Errorf("Missing = %v, want none: sidecarFailureProvider is not a provider", result.Missing)
	}
	if len(result.Sources) != 0 {
		t.Errorf("Sources = %+v, want none", result.Sources)
	}
}

// TestStreamsCallerDeadlineIsAnErrorNotAPartialResult pins the precedence that
// the /sources handler depends on.
//
// The caller-context branch in Streams runs BEFORE the cut-off branch, so a
// caller that imposes its own deadline shorter than the client's budget gets a
// plain context.DeadlineExceeded — not the partial answer. That is deliberate:
// cancellation means the request is abandoned, and it is why the handler must pass
// r.Context() and let the client own the 25 s budget rather than wrapping it in a
// second, equal WithTimeout. With an equal deadline the caller's would always fire
// first, and every slow fan-out would become an error instead of a partial list.
//
// This test pins the current behaviour so the constraint is visible from this
// package; it does not endorse changing it.
func TestStreamsCallerDeadlineIsAnErrorNotAPartialResult(t *testing.T) {
	srv := newHangingServer(t)
	client := newTestClient(t, srv, WithBudget(10*time.Second))

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	result, err := client.Streams(ctx, StreamRequest{TMDBID: 1, MediaType: "movie"})
	if err == nil {
		t.Fatalf("Streams with a caller deadline shorter than the budget returned no error; "+
			"got %+v — if this now returns a partial result, the handler contract changed and "+
			"the /sources task must be told", result)
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Streams error = %v, want it to wrap context.DeadlineExceeded", err)
	}
	if errors.Is(err, ErrTimeout) {
		t.Errorf("caller deadline classified as ErrTimeout; the handler would report a partial success")
	}
}

// TestStreamsCallerCancellationIsNotAPartialResult separates "the viewer left"
// from "the sidecar was slow": the handler must not render sources for a request
// whose context is already dead.
//
// The cancellation happens MID-FLIGHT, not before the call. Cancelling first made
// the old version of this test vacuous: it asserted only that some error came
// back, so mapping cancellation to ErrUnavailable still passed. What is actually
// being pinned is the classification, and it has to be asserted by identity.
func TestStreamsCallerCancellationIsNotAPartialResult(t *testing.T) {
	srv := newHangingServer(t)

	ctx, cancel := context.WithCancel(context.Background())
	client := newTestClient(t, srv, WithBudget(10*time.Second))

	// Cancel once the request is genuinely in flight, so the error comes from the
	// transport rather than from a pre-cancelled context that never dialled.
	errCh := make(chan error, 1)
	go func() {
		_, err := client.Streams(ctx, StreamRequest{TMDBID: 1, MediaType: "movie"})
		errCh <- err
	}()
	time.Sleep(100 * time.Millisecond)
	cancel()

	select {
	case err := <-errCh:
		if err == nil {
			t.Fatalf("Streams with a cancelled context returned no error")
		}
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Streams error = %v, want it to wrap context.Canceled", err)
		}
		if errors.Is(err, ErrTimeout) {
			t.Errorf("cancellation classified as ErrTimeout; the handler would render it as a partial success")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Streams did not return after the caller cancelled")
	}
}

// newHangingServer answers nothing for long enough that only a client-side
// deadline can end the request, and never holds Cleanup hostage.
//
// The handler must not block on r.Context(): net/http does not cancel a
// request's context until the body has been read, so a handler parked there
// keeps httptest.Server.Close waiting forever and turns a client-deadline test
// into a ten-minute test timeout. A handler that simply sleeps for the length of
// the test has the same effect from the client's side and lets Close proceed once
// its own timer fires.
func newHangingServer(t *testing.T) *httptest.Server {
	t.Helper()
	done := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-done:
		case <-time.After(10 * time.Second):
		}
	}))
	t.Cleanup(func() {
		close(done)
		srv.Close()
	})
	return srv
}

func TestStreamsUndecodableSuccessIsUnavailable(t *testing.T) {
	// A 200 whose body is not the contract is not "no results": treating it as an
	// empty answer would silently turn every title into "no sources found".
	srv, _ := streamsServer(t, http.StatusOK, `{"streams": [`)
	_, err := newTestClient(t, srv).Streams(context.Background(), StreamRequest{TMDBID: 1, MediaType: "movie"})
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("error = %v, want ErrUnavailable", err)
	}
}

// TestStreamsSidecar504IsAnErrorNotAPartialAnswer separates "the sidecar's own
// deadline fired" from "our deadline fired". The contract gives /streams a 504
// `timeout` code for a request the service could not answer at all; turning that
// into an empty partial success would show "no sources found" for an outage.
func TestStreamsSidecar504IsAnErrorNotAPartialAnswer(t *testing.T) {
	srv, _ := streamsServer(t, http.StatusGatewayTimeout, `{"error":"timeout","detail":"fan-out exceeded its deadline"}`)
	result, err := newTestClient(t, srv).Streams(context.Background(), StreamRequest{TMDBID: 1, MediaType: "movie"})
	if !errors.Is(err, ErrTimeout) {
		t.Fatalf("error = %v, want ErrTimeout", err)
	}
	if result.truncated {
		t.Errorf("a sidecar 504 was marked truncated; only this client's own deadline may be")
	}
}

// --- Resolve ---

func TestResolveFindsKnownID(t *testing.T) {
	srv, _ := streamsServer(t, http.StatusOK, happyBody)
	client := newTestClient(t, srv)
	req := StreamRequest{TMDBID: 603, MediaType: "movie"}

	listing, err := client.Sources(context.Background(), req)
	if err != nil {
		t.Fatalf("Sources: %v", err)
	}
	if len(listing.Sources) == 0 {
		t.Fatalf("no sources to resolve")
	}

	candidate, err := client.Resolve(context.Background(), req, listing.Sources[0].ID)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if candidate.URL == "" {
		t.Fatalf("resolved candidate has no URL")
	}
	if got := SourceID(candidate); got != listing.Sources[0].ID {
		t.Errorf("resolved candidate mints id %q, want the listed %q", got, listing.Sources[0].ID)
	}
}

// TestResolveUnknownIDIsSourceGone pins that an id naming a stream this fan-out did
// not produce is refused.
//
// NOTE on what this can and cannot assert, because the re-signed-URL fallback
// widened it. The fallback resolves an unknown DIGEST when exactly one candidate
// matches the id's provider and quality. So an id like
// "provider-a:1080p:0000000000000000" now RESOLVES — it is indistinguishable from
// a stale signature for the one provider-a 1080p candidate, which is precisely
// the case the fallback exists to serve. That is a deliberate widening, and this
// test now asserts the boundary that remains: an id for a provider that is not in
// the answer still fails.
//
// The widening is not a privilege escalation — the caller is authenticated and can
// read every id from /sources, so forging a digest yields a stream it was already
// offered. It IS a real weakening of "an id names exactly one stream", and the
// reason the fallback requires exactly one match.
func TestResolveUnknownIDIsSourceGone(t *testing.T) {
	srv, _ := streamsServer(t, http.StatusOK, happyBody)
	client := newTestClient(t, srv)
	_, err := client.Resolve(context.Background(), StreamRequest{TMDBID: 603, MediaType: "movie"}, "nosuchprovider:1080p:0000000000000000")
	if !errors.Is(err, ErrSourceGone) {
		t.Fatalf("error = %v, want ErrSourceGone", err)
	}
}

// TestResolveWrongQualityIsSourceGone is the quality half of the same boundary: a
// provider that IS in the answer, asked for a quality it did not offer.
func TestResolveWrongQualityIsSourceGone(t *testing.T) {
	srv, _ := streamsServer(t, http.StatusOK, happyBody)
	client := newTestClient(t, srv)
	// provider-a answered 1080p only; the body has no provider-a 4320p.
	_, err := client.Resolve(context.Background(), StreamRequest{TMDBID: 603, MediaType: "movie"}, "provider-a:4320p:0000000000000000")
	if !errors.Is(err, ErrSourceGone) {
		t.Fatalf("error = %v, want ErrSourceGone", err)
	}
}

func TestResolveEmptyIDIsSourceGone(t *testing.T) {
	srv, hits := streamsServer(t, http.StatusOK, happyBody)
	_, err := newTestClient(t, srv).Resolve(context.Background(), StreamRequest{TMDBID: 603, MediaType: "movie"}, "")
	if !errors.Is(err, ErrSourceGone) {
		t.Fatalf("error = %v, want ErrSourceGone", err)
	}
	if hits.Load() != 0 {
		t.Errorf("%d requests reached the server for an empty id; want 0", hits.Load())
	}
}

// --- cache ---

// fakeClock is the time source WithClock installs. The mutex is not paranoia:
// Resolve and Sources are called concurrently by real handlers, and the test's
// own goroutines share it.
type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func newFakeClock() *fakeClock {
	return &fakeClock{now: time.Date(2026, 10, 27, 0, 0, 0, 0, time.UTC)}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

func TestSourcesCacheWithinTTL(t *testing.T) {
	// Both TTLs are pinned by literal, not by the constant. Advancing by
	// "sourcesTTL - time.Minute" moves with the constant, so a change to the number
	// passed the whole suite while the brief fixes it. These assertions are what make
	// the rest of the test mean anything.
	//
	// Requirement 7 fixes the first at an hour; truncatedTTL exists so a list that is
	// short because we stopped does not stand for that hour (task6_test.go).
	if sourcesTTL != 60*time.Minute {
		t.Fatalf("sourcesTTL = %s, want the documented 60m", sourcesTTL)
	}
	if truncatedTTL != 15*time.Minute {
		t.Fatalf("truncatedTTL = %s, want 15m", truncatedTTL)
	}

	srv, hits := streamsServer(t, http.StatusOK, happyBody)
	clock := newFakeClock()
	client := newTestClient(t, srv, WithClock(clock.Now))
	req := StreamRequest{TMDBID: 603, MediaType: "movie"}

	first, err := client.Sources(context.Background(), req)
	if err != nil {
		t.Fatalf("first Sources: %v", err)
	}
	clock.Advance(59 * time.Minute)
	second, err := client.Sources(context.Background(), req)
	if err != nil {
		t.Fatalf("second Sources: %v", err)
	}

	if got := hits.Load(); got != 1 {
		t.Fatalf("%d HTTP requests, want 1: the second call is inside the TTL", got)
	}
	if len(first.Sources) != len(second.Sources) {
		t.Errorf("the cached answer differs from the first: %d vs %d sources", len(first.Sources), len(second.Sources))
	}

	// The cached result is copied on the way out. A caller that appends to it must
	// not rewrite what the next caller sees — that would be a concurrent write to a
	// shared slice in production.
	second.Sources = append(second.Sources, Source{ID: "injected:auto:0000000000000000"})
	second.Missing = append(second.Missing, "injected")
	third, err := client.Sources(context.Background(), req)
	if err != nil {
		t.Fatalf("third Sources: %v", err)
	}
	if len(third.Sources) != len(first.Sources) {
		t.Errorf("a caller's append mutated the cache entry: %d sources, want %d", len(third.Sources), len(first.Sources))
	}
	if slicesContain(third.Missing, "injected") {
		t.Errorf("a caller's append to Missing mutated the cache entry: %v", third.Missing)
	}
}

func TestSourcesCacheAfterTTLRefetches(t *testing.T) {
	srv, hits := streamsServer(t, http.StatusOK, happyBody)
	clock := newFakeClock()
	client := newTestClient(t, srv, WithClock(clock.Now))
	req := StreamRequest{TMDBID: 603, MediaType: "movie"}

	if _, err := client.Sources(context.Background(), req); err != nil {
		t.Fatalf("first Sources: %v", err)
	}
	clock.Advance(61 * time.Minute)
	if _, err := client.Sources(context.Background(), req); err != nil {
		t.Fatalf("second Sources: %v", err)
	}
	if got := hits.Load(); got != 2 {
		t.Fatalf("%d HTTP requests, want 2: the entry is past its TTL", got)
	}
}

// TestSourcesCacheKeyDistinguishesEpisodes pins that an Episode 2 answer is not
// served for Episode 3: the key's season/episode fields are the difference
// between two episodes of one show, and dropping them would show the wrong
// stream for every episode but the first.
func TestSourcesCacheKeyDistinguishesEpisodes(t *testing.T) {
	srv, hits := streamsServer(t, http.StatusOK, happyBody)
	client := newTestClient(t, srv)

	base := StreamRequest{TMDBID: 1399, MediaType: "series", Season: 1, Episode: 1}
	if _, err := client.Sources(context.Background(), base); err != nil {
		t.Fatalf("Sources ep1: %v", err)
	}
	next := base
	next.Episode = 2
	if _, err := client.Sources(context.Background(), next); err != nil {
		t.Fatalf("Sources ep2: %v", err)
	}
	if got := hits.Load(); got != 2 {
		t.Errorf("%d HTTP requests, want 2: different episodes are different keys", got)
	}
}

// TestConcurrentColdMissesCollapseIntoOneFanOut is the stampede rule.
//
// A fan-out is the most expensive thing this process does — a dozen third-party
// requests taking seconds to tens of seconds. Without collapsing, N viewers
// opening the same title on a cold cache each start their own, paying the
// providers N times for one identical answer and running straight into their
// rate limits. Every waiter must share one upstream call.
func TestConcurrentColdMissesCollapseIntoOneFanOut(t *testing.T) {
	// The handler holds each request open until the test releases it, so every
	// goroutine is inside the fan-out at the same moment rather than queueing
	// behind the cache. `sync.Once` because the cleanup below releases it too, and
	// a double close panics.
	var hits atomic.Int64
	var releaseOnce sync.Once
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		<-release
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_, _ = w.Write([]byte(happyBody))
	}))
	t.Cleanup(func() {
		releaseOnce.Do(func() { close(release) })
		srv.Close()
	})

	client := newTestClient(t, srv)
	req := StreamRequest{TMDBID: 603, MediaType: "movie"}

	const waiters = 12
	var wg sync.WaitGroup
	errs := make([]error, waiters)
	results := make([]SourcesResult, waiters)
	for i := range waiters {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i], errs[i] = client.Sources(context.Background(), req)
		}()
	}

	// Give every goroutine time to reach the flight before any answer is allowed.
	time.Sleep(50 * time.Millisecond)
	releaseOnce.Do(func() { close(release) })
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("waiter %d: %v", i, err)
		}
	}
	if got := hits.Load(); got != 1 {
		t.Errorf("%d fan-outs for one title, want 1: concurrent cold misses must collapse", got)
	}
	// Every waiter still gets an answer, and each gets its own copy.
	for i, got := range results {
		if len(got.Sources) != len(results[0].Sources) {
			t.Errorf("waiter %d got %d sources, want %d", i, len(got.Sources), len(results[0].Sources))
		}
	}
	if t.Failed() {
		return
	}
	results[0].Sources = append(results[0].Sources, Source{ID: "injected:auto:0000000000000000"})
	again, err := client.Sources(context.Background(), req)
	if err != nil {
		t.Fatalf("follow-up Sources: %v", err)
	}
	if len(again.Sources) != 2 {
		t.Errorf("follow-up got %d sources, want 2: a waiter's append must not reach the shared answer", len(again.Sources))
	}
}

// TestCallerCancellationEscapesAFlightImmediately keeps the collapsing from
// trapping a viewer. The flight is detached so a departing tab cannot abort work
// the other waiters need — but the tab itself must still return at once rather
// than waiting out a fan-out it no longer wants.
func TestCallerCancellationEscapesAFlightImmediately(t *testing.T) {
	srv := newHangingServer(t)
	client := newTestClient(t, srv, WithBudget(10*time.Second))
	req := StreamRequest{TMDBID: 603, MediaType: "movie"}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := client.Sources(ctx, req)
		done <- err
	}()

	time.Sleep(50 * time.Millisecond)
	cancel()

	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("error = %v, want context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("a cancelled caller waited on the detached flight instead of returning")
	}
}

// TestResolveReturnsACopyOfTheCachedCandidate pins that a caller cannot rewrite
// the cache through the Candidate it was handed. Without the copy, deleting or
// changing a header on one playback would change it for every later playback of
// the same title — the kind of bug that only appears after the cache warms, and
// then intermittently.
func TestResolveReturnsACopyOfTheCachedCandidate(t *testing.T) {
	srv, _ := streamsServer(t, http.StatusOK, happyBody)
	client := newTestClient(t, srv)
	req := StreamRequest{TMDBID: 603, MediaType: "movie"}

	listing, err := client.Sources(context.Background(), req)
	if err != nil {
		t.Fatalf("Sources: %v", err)
	}
	// Find the provider-a id, which is the candidate that carries headers.
	var id string
	for _, source := range listing.Sources {
		if source.Provider == "provider-a" {
			id = source.ID
		}
	}
	if id == "" {
		t.Fatalf("no provider-a source in %+v", listing.Sources)
	}

	first, err := client.Resolve(context.Background(), req, id)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if first.Headers == nil {
		t.Fatalf("resolved candidate has no headers to mutate")
	}
	first.Headers["Referer"] = "https://mutated.test/"

	second, err := client.Resolve(context.Background(), req, id)
	if err != nil {
		t.Fatalf("second Resolve: %v", err)
	}
	if second.Headers["Referer"] != "https://provider-a.example/" {
		t.Errorf("second Resolve saw the mutated header %q: the cache entry was shared",
			second.Headers["Referer"])
	}
}

// TestResolveColdCacheDoesNotAliasTheStoredEntry is the MISS-path half of the
// test above, and it is the half that mattered.
//
// The other test resolves a WARM cache, so it exercises the cache-hit path only —
// which is why the alias on the miss path survived it. A miss is the FIRST
// playback of every title: the fan-out answer is stored and, before the fix, the
// very same byte-for-byte value was returned, so the caller and the cache shared
// one Candidates slice and one Headers map each. Measured: annotating
// first.Headers right after a cold resolve changed what the next resolve
// returned.
func TestResolveColdCacheDoesNotAliasTheStoredEntry(t *testing.T) {
	srv, _ := streamsServer(t, http.StatusOK, happyBody)
	client := newTestClient(t, srv)
	req := StreamRequest{TMDBID: 603, MediaType: "movie"}

	// Build the id from a throwaway client so this test's client has a COLD cache
	// when it resolves: the point is that the first resolve stores and returns at
	// once.
	warm, _ := streamsServer(t, http.StatusOK, happyBody)
	warmListing, err := newTestClient(t, warm).Sources(context.Background(), req)
	if err != nil {
		t.Fatalf("listing Sources: %v", err)
	}
	var id string
	for _, source := range warmListing.Sources {
		if source.Provider == "provider-a" {
			id = source.ID
		}
	}
	if id == "" {
		t.Fatalf("no provider-a source in %+v", warmListing.Sources)
	}

	first, err := client.Resolve(context.Background(), req, id)
	if err != nil {
		t.Fatalf("cold Resolve: %v", err)
	}
	if first.Headers == nil {
		t.Fatalf("resolved candidate has no headers to mutate")
	}
	first.Headers["Referer"] = "https://mutated.test/"

	// Same client, so this second resolve is a cache HIT over the entry the cold
	// resolve stored. If the cold resolve had aliased it, the mutation is visible.
	second, err := client.Resolve(context.Background(), req, id)
	if err != nil {
		t.Fatalf("warm Resolve: %v", err)
	}
	if got := second.Headers["Referer"]; got == "https://mutated.test/" {
		t.Errorf("cold Resolve handed out the stored entry: the cache now has Referer %q", got)
	}
}

// TestResolveFallsBackToProviderAndQuality covers the re-signed-URL problem.
//
// Providers sign per request (`?md5=…&expires=…`), so sha256(url) — and the id
// built from it — changes between two fan-outs while the stream has not. Without
// the fallback, Resolve answered ErrSourceGone for a source the caller had just
// been shown, and the handler rendered a 404. Live-verified against the real
// sidecar on TMDB 603: two fan-outs minted provider-a:1080p:84d0d92d8ef47d09
// and provider-a:1080p:f35c9bcc3d164047 for one stream.
func TestResolveFallsBackToProviderAndQuality(t *testing.T) {
	// A body whose single provider-a candidate has a different signature from the
	// id we will ask for.
	resigned := `{"streams":[{"provider":"provider-a","url":"https://cdn.cdn1.example/hls/abc/master.m3u8?md5=NEWSIG&expires=999","quality":"1080p","format":"hls","lang":"tr","headers":{"Referer":"https://provider-a.example/"}}],"failed":[]}`
	srv, _ := streamsServer(t, http.StatusOK, resigned)
	client := newTestClient(t, srv)

	// An id for the SAME provider and quality but the OLD signature.
	staleID := SourceID(Candidate{
		Provider: "provider-a",
		Quality:  "1080p",
		URL:      "https://cdn.cdn1.example/hls/abc/master.m3u8?md5=OLDSIG&expires=111",
	})

	got, err := client.Resolve(context.Background(), StreamRequest{TMDBID: 603, MediaType: "movie"}, staleID)
	if err != nil {
		t.Fatalf("Resolve with a re-signed URL: %v, want the fallback to find it", err)
	}
	if got.Provider != "provider-a" || got.Quality != "1080p" {
		t.Errorf("Resolve returned %+v, want the provider-a 1080p candidate", got)
	}
}

// TestSourcesFilteredRequestDoesNotPoisonTheCache pins the one way the shared
// key could go wrong. An answer that only asked one provider must never be
// stored under the unfiltered key: the next request that asks for every provider
// would receive an incomplete list that looks complete, with nothing in the
// response saying anything is missing.
func TestSourcesFilteredRequestDoesNotPoisonTheCache(t *testing.T) {
	srv, hits := streamsServer(t, http.StatusOK, happyBody)
	client := newTestClient(t, srv)

	filtered := StreamRequest{TMDBID: 603, MediaType: "movie", Filter: []string{"provider-a"}}
	if _, err := client.Sources(context.Background(), filtered); err != nil {
		t.Fatalf("filtered Sources: %v", err)
	}

	// The unfiltered request must reach the server, not reuse the filtered answer.
	if _, err := client.Sources(context.Background(), StreamRequest{TMDBID: 603, MediaType: "movie"}); err != nil {
		t.Fatalf("unfiltered Sources: %v", err)
	}
	if got := hits.Load(); got != 2 {
		t.Fatalf("%d HTTP requests, want 2: a filtered answer must not be served to an unfiltered request", got)
	}

	// And the reverse: a cached unfiltered answer must not be handed to a request
	// that named a provider, because it would contain providers the caller
	// explicitly excluded.
	if _, err := client.Sources(context.Background(), filtered); err != nil {
		t.Fatalf("second filtered Sources: %v", err)
	}
	if got := hits.Load(); got != 3 {
		t.Errorf("%d HTTP requests, want 3: a filtered request must bypass the cache rather than reuse an unfiltered answer", got)
	}
}

// --- Health and Providers ---

func TestHealthDecodesContractShape(t *testing.T) {
	// CONTRACT.md's /healthz example, verbatim, including the failed bundle.
	const body = `{
	  "ok": true,
	  "providers": [
	    {"id": "provider-a", "loaded": true, "has": ["getStreams", "getCatalog", "getMeta"], "categories": ["movie"]},
	    {"id": "provider-b", "loaded": true, "has": ["getStreams"], "categories": ["series"]},
	    {"id": "broken", "loaded": false, "has": [], "categories": ["movie"], "error": "exports no usable getStreams"}
	  ]
	}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/healthz" || r.Method != http.MethodGet {
			t.Errorf("got %s %s, want GET /healthz", r.Method, r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)

	health, err := newTestClient(t, srv).Health(context.Background())
	if err != nil {
		t.Fatalf("Health: %v", err)
	}
	if !health.OK {
		t.Errorf("OK = false, want true")
	}
	if len(health.Providers) != 3 {
		t.Fatalf("got %d providers, want 3", len(health.Providers))
	}
	if got := health.Providers[0]; got.ID != "provider-a" || !got.Loaded || len(got.Has) != 3 || got.Error != "" {
		t.Errorf("provider[0] = %+v, want a loaded provider with no error", got)
	}
	broken := health.Providers[2]
	if broken.Loaded {
		t.Errorf("broken provider Loaded = true, want false")
	}
	if broken.Error != "exports no usable getStreams" {
		t.Errorf("broken provider Error = %q, want the loader's message", broken.Error)
	}
	// `error` is omitted when empty, per the contract.
	raw, err := json.Marshal(health.Providers[0])
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(raw), `"error"`) {
		t.Errorf("a loaded provider serialised an error field: %s", raw)
	}
}

func TestProvidersDecodesContractShape(t *testing.T) {
	const body = `{"providers": [
	  {"id": "provider-a", "categories": ["movie"], "has": ["getStreams","getCatalog","getMeta"], "loaded": true},
	  {"id": "provider-b", "categories": ["series"], "has": ["getStreams"], "loaded": true}
	]}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/providers" || r.Method != http.MethodGet {
			t.Errorf("got %s %s, want GET /providers", r.Method, r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)

	providers, err := newTestClient(t, srv).Providers(context.Background())
	if err != nil {
		t.Fatalf("Providers: %v", err)
	}
	if len(providers) != 2 {
		t.Fatalf("got %d providers, want 2", len(providers))
	}
	if providers[0].ID != "provider-a" || providers[0].Categories[0] != "movie" || !providers[0].Loaded {
		t.Errorf("providers[0] = %+v, want the contract entry", providers[0])
	}
}

func TestHealthServiceDownIsUnavailable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(srv.Close)

	_, err := newTestClient(t, srv).Health(context.Background())
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("error = %v, want ErrUnavailable", err)
	}
}

// TestClientWithoutServerIsUnavailable is the "the provider service is down"
// case the methods exist for: a closed listener is a connection refusal, not a
// timeout and not a partial answer.
func TestClientWithoutServerIsUnavailable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	url := srv.URL
	srv.Close() // nothing is listening any more

	client := NewClient(newTestConfig(t), WithBaseURL(url), WithBudget(time.Second))
	_, err := client.Health(context.Background())
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("Health error = %v, want ErrUnavailable", err)
	}
	_, err = client.Streams(context.Background(), StreamRequest{TMDBID: 1, MediaType: "movie"})
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("Streams error = %v, want ErrUnavailable", err)
	}
}

// --- log hygiene ---

func TestLogSafeURLDropsQueryAndFragment(t *testing.T) {
	cases := map[string]string{
		"https://player.example/cdn/hls/abc/master.m3u8?md5=deadbeef&expires=1": "https://player.example/cdn/hls/abc/master.m3u8",
		"https://cdn.example.test/x.mp4#frag":                                   "https://cdn.example.test/x.mp4",
		"not a url":                                                             "<unparsable-url>",
	}
	for in, want := range cases {
		if got := logSafeURL(in); got != want {
			t.Errorf("logSafeURL(%q) = %q, want %q", in, got, want)
		}
	}
}

// --- constructor ---

func TestNewClientDefaults(t *testing.T) {
	// A caller building a client from a struct literal must not end up with an
	// empty base URL (every request would fail with "unsupported protocol
	// scheme") or a zero budget (an already-expired deadline).
	client := NewClient(&config.Config{})
	if client.baseURL != defaultBaseURL {
		t.Errorf("baseURL = %q, want %q", client.baseURL, defaultBaseURL)
	}
	if client.budget != defaultTotalBudget {
		t.Errorf("budget = %s, want %s", client.budget, defaultTotalBudget)
	}
	if client.http == nil {
		t.Fatalf("http client is nil")
	}
	// The HTTP timeout must sit above the request deadline, or a budget expiry
	// would surface as a transport error instead of the contract's partial answer.
	if client.http.Timeout <= client.requestDeadline() {
		t.Errorf("http timeout %s is not above the request deadline %s", client.http.Timeout, client.requestDeadline())
	}

	// A configured base URL with a trailing slash must not produce "//streams".
	trimmed := NewClient(&config.Config{ProviderBaseURL: "http://provider:8090/"})
	if trimmed.baseURL != "http://provider:8090" {
		t.Errorf("baseURL = %q, want the trailing slash trimmed", trimmed.baseURL)
	}

	// And the documented defaults come from config, not from a second copy here.
	loaded := config.Load()
	fromConfig := NewClient(loaded)
	if fromConfig.budget != loaded.ProviderTotalBudget {
		t.Errorf("budget = %s, want the configured %s", fromConfig.budget, loaded.ProviderTotalBudget)
	}
	if fromConfig.budget <= loaded.ProviderTimeout {
		t.Errorf("budget %s must stay above the per-provider deadline %s", fromConfig.budget, loaded.ProviderTimeout)
	}
}

var _ Sources = (*Client)(nil)

func TestCacheKeySeparatesOrderAndCap(t *testing.T) {
	title := StreamRequest{TMDBID: 603, MediaType: "movie"}
	withAB := StreamRequest{TMDBID: 603, MediaType: "movie", Order: []string{"a", "b"}}
	for _, tc := range []struct {
		name string
		a, b StreamRequest
		same bool
	}{
		{"different Order", withAB, StreamRequest{TMDBID: 603, MediaType: "movie", Order: []string{"b", "a"}}, false},
		{"same Order Cap 0 vs 1", withAB, StreamRequest{TMDBID: 603, MediaType: "movie", Order: []string{"a", "b"}, Cap: 1}, false},
		{"empty Order Cap 10 vs 40", StreamRequest{TMDBID: 603, MediaType: "movie", Cap: 10}, StreamRequest{TMDBID: 603, MediaType: "movie", Cap: 40}, false},
		{"Order set vs empty", withAB, title, false},
		{"order beyond Cap shares key", StreamRequest{TMDBID: 603, MediaType: "movie", Order: []string{"a", "b"}, Cap: 2}, StreamRequest{TMDBID: 603, MediaType: "movie", Order: []string{"a", "b", "c"}, Cap: 2}, true},
		{"Cap 2 vs Cap 3", StreamRequest{TMDBID: 603, MediaType: "movie", Order: []string{"a", "b"}, Cap: 2}, StreamRequest{TMDBID: 603, MediaType: "movie", Order: []string{"a", "b"}, Cap: 3}, false},
		{"different title", withAB, StreamRequest{TMDBID: 604, MediaType: "movie", Order: []string{"a", "b"}}, false},
	} {
		if got := cacheKey(tc.a) == cacheKey(tc.b); got != tc.same {
			t.Errorf("%s: same=%v, want %v", tc.name, got, tc.same)
		}
	}
}

func TestFilterBypassesCacheOrderDoesNotAndWireBody(t *testing.T) {
	var seen []byte
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		seen, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_, _ = w.Write([]byte(happyBody))
	}))
	t.Cleanup(srv.Close)
	client := newTestClient(t, srv)

	req := StreamRequest{TMDBID: 603, MediaType: "movie", Filter: []string{"12-provider-a"}, Order: []string{"12-provider-a", "13-provider-b"}, Cap: 40}
	for range 2 {
		if _, err := client.Sources(context.Background(), req); err != nil {
			t.Fatalf("filtered Sources: %v", err)
		}
	}
	if hits.Load() != 2 {
		t.Fatalf("filtered Sources hits = %d, want 2", hits.Load())
	}
	var decoded map[string]any
	if err := json.Unmarshal(seen, &decoded); err != nil {
		t.Fatalf("decode wire body: %v", err)
	}
	if _, present := decoded["imdb"]; present {
		t.Errorf("wire body unexpectedly sent imdb: %s", seen)
	}
	if capVal, _ := decoded["cap"].(float64); int(capVal) != 40 {
		t.Errorf("wire cap = %v, want 40", decoded["cap"])
	}

	ordered := StreamRequest{TMDBID: 603, MediaType: "movie", Order: []string{"provider-a"}, Cap: 40}
	for range 2 {
		if _, err := client.Sources(context.Background(), ordered); err != nil {
			t.Fatalf("ordered Sources: %v", err)
		}
	}
	if hits.Load() != 3 {
		t.Fatalf("ordered Sources hits = %d, want 3 (second call cached)", hits.Load())
	}
}

func TestStreamsTruncationAndTTL(t *testing.T) {
	const cutOffBody = `{"streams":[{"provider":"provider-a","url":"https://cdn.example.test/a/master.m3u8","quality":"1080p","format":"hls"}],"failed":[{"provider":"provider-b","error":"cut off: budget"}]}`
	const ordinaryFailureBody = `{"streams":[{"provider":"provider-a","url":"https://cdn.example.test/a/master.m3u8","quality":"1080p","format":"hls"}],"failed":[{"provider":"provider-b","error":"timeout"}]}`
	const proseBody = `{"streams":[],"failed":[{"provider":"x","error":"the stream was cut off mid-air"}]}`

	for _, tc := range []struct {
		name          string
		body          string
		wantTruncated bool
	}{
		{"cut off prefix marks truncated", cutOffBody, true},
		{"ordinary timeout is not truncated", ordinaryFailureBody, false},
		{"prose containing cut off is not truncated", proseBody, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, _ := streamsServer(t, http.StatusOK, tc.body)
			streams, err := newTestClient(t, srv).Streams(context.Background(), StreamRequest{TMDBID: 603, MediaType: "movie"})
			if err != nil {
				t.Fatalf("Streams: %v", err)
			}
			if streams.truncated != tc.wantTruncated {
				t.Errorf("truncated = %v, want %v", streams.truncated, tc.wantTruncated)
			}
		})
	}

	t.Run("truncated answer uses 15m TTL", func(t *testing.T) {
		srv, hits := streamsServer(t, http.StatusOK, cutOffBody)
		clock := newFakeClock()
		client := newTestClient(t, srv, WithClock(clock.Now))
		req := StreamRequest{TMDBID: 603, MediaType: "movie"}

		first, err := client.Sources(context.Background(), req)
		if err != nil || !first.Partial {
			t.Fatalf("first Sources: partial=%v err=%v", first.Partial, err)
		}
		clock.Advance(14 * time.Minute)
		if _, err := client.Sources(context.Background(), req); err != nil || hits.Load() != 1 {
			t.Fatalf("at 14m: hits=%d err=%v, want 1", hits.Load(), err)
		}
		clock.Advance(2 * time.Minute)
		if _, err := client.Sources(context.Background(), req); err != nil || hits.Load() != 2 {
			t.Fatalf("at 16m: hits=%d err=%v, want 2", hits.Load(), err)
		}
	})
}

func TestNormaliseCandidateKeepsTheDisplayName(t *testing.T) {
	const body = `{"streams":[
		{"provider":"12-provider-a","provider_name":"Provider A","url":"https://cdn.example.test/a/master.m3u8","quality":"1080p","format":"hls"},
		{"provider":"13-provider-b","url":"https://cdn.example.test/b/master.m3u8","quality":"720p","format":"hls"}
	],"failed":[]}`
	srv, _ := streamsServer(t, http.StatusOK, body)
	result, err := newTestClient(t, srv).Sources(context.Background(), StreamRequest{TMDBID: 603, MediaType: "movie"})
	if err != nil || len(result.Sources) != 2 {
		t.Fatalf("Sources = %+v, err=%v", result.Sources, err)
	}
	byProvider := map[string]Source{}
	for _, s := range result.Sources {
		byProvider[s.Provider] = s
	}
	if byProvider["12-provider-a"].Display != "Provider A" || byProvider["13-provider-b"].Display != "" {
		t.Errorf("Display names = %+v", byProvider)
	}
}

// slicesContain is a local helper so the test file does not need the slices
// package for one call.
func slicesContain(haystack []string, needle string) bool {
	for _, candidate := range haystack {
		if candidate == needle {
			return true
		}
	}
	return false
}

func TestClearCacheRejectsStaleInFlightStoreAndSplitsSingleflight(t *testing.T) {
	t.Run("in-flight request started before ClearCache does not repopulate cache", func(t *testing.T) {
		entered := make(chan struct{})
		release := make(chan struct{})
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			close(entered)
			<-release
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"streams":[{"provider":"provider-stale","url":"https://cdn.example.test/old.m3u8","quality":"1080p","format":"hls"}],"failed":[]}`))
		}))
		defer srv.Close()

		client := newTestClient(t, srv)
		req := StreamRequest{TMDBID: 603, MediaType: "movie"}

		done := make(chan error, 1)
		go func() {
			_, err := client.Sources(context.Background(), req)
			done <- err
		}()

		<-entered
		client.ClearCache()
		close(release)

		if err := <-done; err != nil {
			t.Fatalf("Sources: %v", err)
		}
		if got, ok := client.CachedSources(req); ok {
			t.Fatalf("stale in-flight request repopulated cache after ClearCache: %+v", got)
		}
	})

	t.Run("post-ClearCache caller does not join pre-ClearCache singleflight", func(t *testing.T) {
		firstEntered := make(chan struct{})
		releaseFirst := make(chan struct{})
		var calls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			n := calls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			if n == 1 {
				close(firstEntered)
				<-releaseFirst
				_, _ = w.Write([]byte(`{"streams":[{"provider":"provider-stale","url":"https://cdn.example.test/old.m3u8","quality":"1080p","format":"hls"}],"failed":[]}`))
				return
			}
			_, _ = w.Write([]byte(`{"streams":[{"provider":"provider-fresh","url":"https://cdn.example.test/new.m3u8","quality":"1080p","format":"hls"}],"failed":[]}`))
		}))
		defer srv.Close()

		client := newTestClient(t, srv)
		req := StreamRequest{TMDBID: 603, MediaType: "movie"}

		firstDone := make(chan error, 1)
		go func() {
			_, err := client.Sources(context.Background(), req)
			firstDone <- err
		}()

		<-firstEntered
		client.ClearCache()

		freshCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		fresh, err := client.Sources(freshCtx, req)
		if err != nil {
			close(releaseFirst)
			t.Fatalf("post-ClearCache Sources blocked or failed (likely joined stale singleflight): %v", err)
		}
		if len(fresh.Sources) != 1 || fresh.Sources[0].Provider != "provider-fresh" {
			close(releaseFirst)
			t.Fatalf("post-ClearCache Sources = %+v, want provider-fresh", fresh.Sources)
		}

		close(releaseFirst)
		if err := <-firstDone; err != nil {
			t.Fatalf("first Sources: %v", err)
		}

		cached, ok := client.CachedSources(req)
		if !ok || len(cached.Sources) != 1 || cached.Sources[0].Provider != "provider-fresh" {
			t.Fatalf("cached sources = %+v (ok=%v), want provider-fresh intact", cached.Sources, ok)
		}
	})
}
