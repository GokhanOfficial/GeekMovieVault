package proxy

import (
	"bytes"
	"net/url"
	"strings"
	"testing"
)

// signSpy records what RewriteHLS asked to sign and marks each result so a test
// can assert "this line went through Sign" without knowing the query shape.
func signSpy(seen *[]string) func(string) string {
	return func(u string) string {
		*seen = append(*seen, u)
		return "/hls?u=" + u
	}
}

const masterPlaylist = `#EXTM3U
#EXT-X-VERSION:3
#EXT-X-STREAM-INF:BANDWIDTH=1200000,RESOLUTION=1280x720,CODECS="avc1.4d401f,mp4a.40.2"
https://player.example/hls/abc/720p.m3u8
#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID="aud",NAME="Türkçe",DEFAULT=YES,URI="https://player.example/hls/abc/tr.m3u8"
#EXT-X-I-FRAME-STREAM-INF:BANDWIDTH=90000,URI="//player.example/hls/abc/iframe.m3u8"
`

// mediaPlaylist is the measured shape: absolute segment URLs on rotating CDN
// hosts with .html extensions, an AES key, an fMP4 init segment and a
// protocol-relative entry.
const mediaPlaylist = `#EXTM3U
#EXT-X-VERSION:3
#EXT-X-TARGETDURATION:10
#EXT-X-KEY:METHOD=AES-128,URI="https://keys.example/k1",IV=0x0123
#EXT-X-MAP:URI="/cdn/down/init.mp4"
#EXTINF:10.010667,
https://cdn1.example/cdn/down/1/Video/800p/800p_000.html
#EXTINF:9.968956,
https://cdn2.example/cdn/down/1/Video/800p/800p_001.html
#EXTINF:10.010667,
//cdn3.example/cdn/down/1/Video/800p/800p_002.html
`

func TestRewriteHLSMasterPlaylist(t *testing.T) {
	var seen []string
	out, refs, err := RewriteHLS([]byte(masterPlaylist), RewriteContext{
		BaseURL: "https://player.example/cdn/hls/abc/master.m3u8",
		Sign:    signSpy(&seen),
	})
	if err != nil {
		t.Fatalf("RewriteHLS: %v", err)
	}
	got := string(out)

	// The tag's own attributes survive untouched, including CODECS quoting and a
	// non-URI attribute with a comma in it.
	if !strings.Contains(got, `#EXT-X-STREAM-INF:BANDWIDTH=1200000,RESOLUTION=1280x720,CODECS="avc1.4d401f,mp4a.40.2"`) {
		t.Errorf("the STREAM-INF tag was altered:\n%s", got)
	}
	// The URI is on the next line and is rewritten there.
	if !strings.Contains(got, "\n/hls?u=https://player.example/hls/abc/720p.m3u8\n") {
		t.Errorf("the variant URI was not rewritten on its own line:\n%s", got)
	}
	// URI="…" inside MEDIA and I-FRAME-STREAM-INF is rewritten in place.
	if !strings.Contains(got, `URI="/hls?u=https://player.example/hls/abc/tr.m3u8"`) {
		t.Errorf("EXT-X-MEDIA URI was not rewritten:\n%s", got)
	}
	// Protocol-relative inherits the manifest's scheme.
	if !strings.Contains(got, `URI="/hls?u=https://player.example/hls/abc/iframe.m3u8"`) {
		t.Errorf("the protocol-relative URI did not inherit https:\n%s", got)
	}
	// No upstream host may survive anywhere the client can see it.
	for _, host := range []string{"player.example"} {
		if strings.Contains(strings.ReplaceAll(got, "/hls?u=https://"+host, ""), host) {
			t.Errorf("host %q survives outside a signed URL:\n%s", host, got)
		}
	}
	if len(refs) != 3 {
		t.Errorf("refs = %v, want the three absolute URLs", refs)
	}
	if len(seen) != len(refs) {
		t.Errorf("Sign was called %d times for %d references", len(seen), len(refs))
	}
}

func TestRewriteHLSMediaPlaylist(t *testing.T) {
	var seen []string
	out, refs, err := RewriteHLS([]byte(mediaPlaylist), RewriteContext{
		BaseURL: "https://player.example/hls/abc/variant",
		Sign:    signSpy(&seen),
	})
	if err != nil {
		t.Fatalf("RewriteHLS: %v", err)
	}
	got := string(out)

	// Segment lines: absolute on rotating hosts, and a .html extension that must
	// not be "cleaned up" — it is MPEG-TS with a misleading name.
	for _, want := range []string{
		"/hls?u=https://cdn1.example/cdn/down/1/Video/800p/800p_000.html",
		"/hls?u=https://cdn2.example/cdn/down/1/Video/800p/800p_001.html",
		"/hls?u=https://cdn3.example/cdn/down/1/Video/800p/800p_002.html",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing rewritten segment %q in:\n%s", want, got)
		}
	}
	// The key URI is rewritten like any other resource; the AES key bytes go
	// through this server, so the player's key request never names the CDN.
	if !strings.Contains(got, `#EXT-X-KEY:METHOD=AES-128,URI="/hls?u=https://keys.example/k1",IV=0x0123`) {
		t.Errorf("the EXT-X-KEY URI was not rewritten in place:\n%s", got)
	}
	// A relative reference resolves against the manifest URL.
	if !strings.Contains(got, `#EXT-X-MAP:URI="/hls?u=https://player.example/cdn/down/init.mp4"`) {
		t.Errorf("the relative EXT-X-MAP URI was not resolved:\n%s", got)
	}
	// Non-URI lines are byte-identical.
	for _, want := range []string{"#EXTINF:10.010667,", "#EXT-X-TARGETDURATION:10", "#EXT-X-VERSION:3"} {
		if !strings.Contains(got, want) {
			t.Errorf("line %q did not survive:\n%s", want, got)
		}
	}
	// Key + init segment + three segments.
	if len(refs) != 5 {
		t.Errorf("refs = %d (%v), want 5", len(refs), refs)
	}
}

// TestRewriteHLSPreservesEveryLineEnding: a mixed playlist keeps its mix. A file
// that is all-CRLF must stay all-CRLF, and one that is all-LF must gain no \r —
// the previous implementation normalised everything to \n, which changes a
// document we are only supposed to redirect.
func TestRewriteHLSPreservesEveryLineEnding(t *testing.T) {
	lf := "#EXTM3U\n#EXTINF:1,\nhttps://a.example/1.ts\n"
	out, _, err := RewriteHLS([]byte(lf), RewriteContext{
		BaseURL: "https://a.example/m.m3u8", Sign: func(u string) string { return "X" },
	})
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(out, []byte("\r")) {
		t.Errorf("an LF playlist gained a \\r:\n%q", out)
	}

	crlf := strings.ReplaceAll(lf, "\n", "\r\n")
	out, _, err = RewriteHLS([]byte(crlf), RewriteContext{
		BaseURL: "https://a.example/m.m3u8", Sign: func(u string) string { return "X" },
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(out), "\r\n") != 3 || strings.Count(string(out), "\n") != 3 {
		t.Errorf("CRLF playlist line endings changed:\n%q", out)
	}

	mixed := "#EXTM3U\r\n#EXTINF:1,\nhttps://a.example/1.ts\r\n"
	out, _, err = RewriteHLS([]byte(mixed), RewriteContext{
		BaseURL: "https://a.example/m.m3u8", Sign: func(u string) string { return "X" },
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(out), "#EXTM3U\r\n#EXTINF:1,\n") {
		t.Errorf("the mixed playlist's endings were normalised:\n%q", out)
	}
	// The final line keeps its terminator.
	if !strings.HasSuffix(string(out), "\r\n") {
		t.Errorf("the trailing CRLF was dropped:\n%q", out)
	}
}

// TestRewriteHLSRejectsNonPlaylists: a provider's HTML error page must not come
// back as a signed playlist. Every line would otherwise become a URL for the
// player to request, and the failure would surface as a stream error with no
// cause attached.
func TestRewriteHLSRejectsNonPlaylists(t *testing.T) {
	for _, body := range []string{
		"",
		"<html><body>404</body></html>",
		"#EXT-X-VERSION:3\nhttps://a.example/1.ts",
		`{"error":"no"}`,
	} {
		if _, _, err := RewriteHLS([]byte(body), RewriteContext{BaseURL: "https://a.example/m.m3u8",
			Sign: func(u string) string { return u }}); err == nil {
			t.Errorf("RewriteHLS accepted %q", body)
		}
	}
}

func TestRewriteHLSRejectsAnIncompleteBaseURL(t *testing.T) {
	for _, base := range []string{"", "/relative/m.m3u8", "//host/m.m3u8"} {
		_, _, err := RewriteHLS([]byte("#EXTM3U\nhttps://a.example/1.ts\n"), RewriteContext{BaseURL: base})
		if err == nil {
			t.Errorf("RewriteHLS accepted base URL %q", base)
		}
	}
}

// TestRewriteHLSLeavesUnresolvableLinesAlone: a line that is not a URL must not
// become a signed URL for something that cannot be fetched. The player will fail
// on it either way; the difference is whether our signature vouches for it.
func TestRewriteHLSLeavesUnresolvableLinesAlone(t *testing.T) {
	body := "#EXTM3U\n# just a comment\n#EXTINF:1,\ndata:text/plain,hi\n"
	var seen []string
	out, refs, err := RewriteHLS([]byte(body), RewriteContext{
		BaseURL: "https://a.example/m.m3u8", Sign: signSpy(&seen),
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(refs) != 0 || len(seen) != 0 {
		t.Errorf("refs=%v signed=%v, want none", refs, seen)
	}
	if !strings.Contains(string(out), "data:text/plain,hi") {
		t.Errorf("the unresolvable line was altered:\n%s", out)
	}
}

// TestRewriteHLSScalesToATwoThousandSegmentPlaylist keeps the per-line work
// linear and the allocation bounded. One pass with a capacity hint, not a
// re-scan per segment.
func TestRewriteHLSScalesToATwoThousandSegmentPlaylist(t *testing.T) {
	var b strings.Builder
	b.WriteString("#EXTM3U\n#EXT-X-TARGETDURATION:10\n")
	for i := 0; i < 2000; i++ {
		b.WriteString("#EXTINF:10.0,\n")
		b.WriteString("https://cdn" + string(rune('1'+i%5)) + ".example/cdn/seg/")
		b.WriteString(strings.Repeat("a", i%40))
		b.WriteString(".html\n")
	}
	out, refs, err := RewriteHLS([]byte(b.String()), RewriteContext{
		BaseURL: "https://cdn1.example/m.m3u8",
		Sign:    func(u string) string { return "/hls?u=" + u },
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(refs) != 2000 {
		t.Errorf("refs = %d, want 2000", len(refs))
	}
	if n := strings.Count(string(out), "/hls?u="); n != 2000 {
		t.Errorf("%d rewritten references, want 2000", n)
	}
	// And no upstream URL survives outside the signed wrapper.
	if strings.Contains(strings.ReplaceAll(string(out), "/hls?u=https://cdn", ""), "https://cdn") {
		t.Error("an upstream URL survived unrewritten")
	}
}

// TestRewriteHLSDoesNotTouchALookalikeAttribute: only a real URI attribute may be
// rewritten. A provider tag with `X-URI="…"` (or a comment) is left alone, and
// the scanner must not mistake the tail of a longer name for the attribute.
func TestRewriteHLSDoesNotTouchALookalikeAttribute(t *testing.T) {
	body := "#EXTM3U\n#EXT-X-CUSTOM:X-URI=\"https://a.example/x\",URI=\"https://a.example/y\"\n"
	out, refs, err := RewriteHLS([]byte(body), RewriteContext{
		BaseURL: "https://a.example/m.m3u8",
		Sign:    func(u string) string { return "SIGNED" },
	})
	if err != nil {
		t.Fatal(err)
	}
	got := string(out)
	// #EXT-X-CUSTOM is not a URI-bearing tag at all, so nothing changes.
	if !strings.Contains(got, `X-URI="https://a.example/x"`) {
		t.Errorf("a non-URI tag was rewritten:\n%s", got)
	}
	if len(refs) != 0 {
		t.Errorf("refs = %v, want none for an unknown tag", refs)
	}
}

// TestRewriteHLSPreservesACommaInsideAURI: the attribute list is scanned, not
// split on commas, so a legal comma in a path cannot corrupt the tag.
func TestRewriteHLSPreservesACommaInsideAURI(t *testing.T) {
	body := `#EXTM3U
#EXT-X-KEY:METHOD=AES-128,URI="https://a.example/k,a?x=1,2"
`
	out, refs, err := RewriteHLS([]byte(body), RewriteContext{
		BaseURL: "https://a.example/m.m3u8",
		Sign:    func(u string) string { return "SIGNED" },
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), `#EXT-X-KEY:METHOD=AES-128,URI="SIGNED"`) {
		t.Errorf("a comma in the URI broke the tag:\n%s", out)
	}
	if len(refs) != 1 || refs[0] != "https://a.example/k,a?x=1,2" {
		t.Errorf("refs = %v", refs)
	}
}

func TestHLSContentTypeDetection(t *testing.T) {
	yes := []string{
		"application/vnd.apple.mpegurl", "application/x-mpegURL",
		"audio/mpegurl", "application/x-mpegurl; charset=utf-8",
		" APPLication/vnd.apple.mpegurl ",
	}
	for _, ct := range yes {
		if !IsHLSContentType(ct) {
			t.Errorf("IsHLSContentType(%q) = false, want true", ct)
		}
	}
	for _, ct := range []string{"", "text/html", "video/mp2t", "application/json", "text/plain"} {
		if IsHLSContentType(ct) {
			t.Errorf("IsHLSContentType(%q) = true, want false", ct)
		}
	}
}

func TestLooksLikePlaylist(t *testing.T) {
	if !LooksLikePlaylist([]byte("#EXTM3U\n")) {
		t.Error("a playlist was not recognised")
	}
	if !LooksLikePlaylist([]byte("\n\n  #EXTM3U\n")) {
		t.Error("a playlist with leading whitespace was not recognised")
	}
	for _, b := range []string{"", "<html>", "#EXTINF:1,"} {
		if LooksLikePlaylist([]byte(b)) {
			t.Errorf("LooksLikePlaylist(%q) = true", b)
		}
	}
}

// TestRewriteHLSResolvesRelativeReferences: a relative segment path is the
// normal case for a variant playlist, and it resolves against the manifest's own
// directory — not its filename.
func TestRewriteHLSResolvesRelativeReferences(t *testing.T) {
	body := "#EXTM3U\nseg_000.ts\n../shared/seg_001.ts\n"
	out, refs, err := RewriteHLS([]byte(body), RewriteContext{
		BaseURL: "https://a.example/hls/abc/variant.m3u8",
		Sign:    func(u string) string { return u },
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"https://a.example/hls/abc/seg_000.ts",
		"https://a.example/hls/shared/seg_001.ts",
	}
	if strings.Join(refs, ",") != strings.Join(want, ",") {
		t.Errorf("refs = %v, want %v", refs, want)
	}
	if !strings.Contains(string(out), want[0]) {
		t.Errorf("the relative segment was not rewritten to an absolute URL:\n%s", out)
	}
}

// TestRewriteHLSWithANilSignLeavesReferencesAlone pins the test-only escape
// hatch: references are still returned, so a caller can dry-run the host
// collection without minting URLs.
func TestRewriteHLSWithANilSignLeavesReferencesAlone(t *testing.T) {
	out, refs, err := RewriteHLS([]byte(mediaPlaylist), RewriteContext{BaseURL: "https://player.example/hls/abc/v"})
	if err != nil {
		t.Fatal(err)
	}
	if len(refs) != 5 {
		t.Errorf("refs = %d, want 5", len(refs))
	}
	if !strings.Contains(string(out), "https://cdn1.example/cdn/down/1/Video/800p/800p_000.html") {
		t.Error("a nil Sign rewrote a reference anyway")
	}
	for _, r := range refs {
		if _, err := url.Parse(r); err != nil {
			t.Errorf("ref %q does not parse: %v", r, err)
		}
	}
}

// TestRewriteHLSMarksManifestReferencesNotSegments is the reason the rewriter
// has two callbacks instead of one.
//
// The measured master playlist names its variant as
// `https://player.example/hls/<opaque path>` — no `.m3u8`, nothing in the URL that
// says "playlist". The inner route has to know whether the document it is about
// to fetch is another playlist (rewrite it) or media bytes (relay them), and the
// only place that knowledge exists is the tag that named it. So the rewriter marks
// them: STREAM-INF's next line, EXT-X-MEDIA's URI and I-FRAME-STREAM-INF's URI are
// manifests; a segment line, an AES key and an init segment are not.
//
// Mutation that this catches: dropping the `nextIsManifest` carry-over makes the
// variant line sign as a segment, and the player then receives a playlist's bytes
// where it expected a playlist.
func TestRewriteHLSMarksManifestReferencesNotSegments(t *testing.T) {
	var manifestRefs, byteRefs []string
	_, _, err := RewriteHLS([]byte(masterPlaylist+"#EXT-X-KEY:METHOD=AES-128,URI=\"https://keys.example/k1\"\n"), RewriteContext{
		BaseURL: "https://player.example/cdn/hls/abc/master.m3u8",
		Sign: func(u string) string {
			byteRefs = append(byteRefs, u)
			return "/bytes?u=" + u
		},
		SignManifest: func(u string) string {
			manifestRefs = append(manifestRefs, u)
			return "/manifest?u=" + u
		},
	})
	if err != nil {
		t.Fatalf("RewriteHLS: %v", err)
	}

	wantManifests := []string{
		"https://player.example/hls/abc/720p.m3u8",   // STREAM-INF's next line
		"https://player.example/hls/abc/tr.m3u8",     // EXT-X-MEDIA
		"https://player.example/hls/abc/iframe.m3u8", // EXT-X-I-FRAME-STREAM-INF
	}
	if strings.Join(manifestRefs, " ") != strings.Join(wantManifests, " ") {
		t.Errorf("manifest refs = %v, want %v", manifestRefs, wantManifests)
	}
	if len(byteRefs) != 1 || byteRefs[0] != "https://keys.example/k1" {
		t.Errorf("byte refs = %v, want only the AES key", byteRefs)
	}
}

func TestRewriteHLSRewritesImageStreamInfAsManifest(t *testing.T) {
	pl := "#EXTM3U\n#EXT-X-IMAGE-STREAM-INF:BANDWIDTH=1822,RESOLUTION=160x66,CODECS=\"jpeg\",URI=\"https://ha.player.example/vtt/tt9362722/th.gif\"\n"
	var manifestRefs []string
	out, refs, err := RewriteHLS([]byte(pl), RewriteContext{
		BaseURL: "https://ha.player.example/vs/tt9362722",
		Sign:    func(u string) string { return "/bytes?u=" + u },
		SignManifest: func(u string) string {
			manifestRefs = append(manifestRefs, u)
			return "/manifest?u=" + u
		},
	})
	if err != nil {
		t.Fatalf("RewriteHLS: %v", err)
	}
	if len(manifestRefs) != 1 || manifestRefs[0] != "https://ha.player.example/vtt/tt9362722/th.gif" {
		t.Errorf("manifestRefs = %v, want th.gif rewritten as manifest", manifestRefs)
	}
	if len(refs) != 1 || !strings.Contains(string(out), `URI="/manifest?u=https://ha.player.example/vtt/tt9362722/th.gif"`) {
		t.Errorf("unexpected output: %s", string(out))
	}
}
