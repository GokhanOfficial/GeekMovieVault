package proxy

import (
	"bytes"
	"errors"
	"fmt"
	"net/url"
	"strings"
)

// HLS playlist rewriting.
//
// A provider hands us a master playlist whose every resource reference points at
// a CDN host — often different hosts per segment
// (cdn1.example, cdn2.example, …) and a `.html` extension on MPEG-TS segments. The
// browser cannot fetch those: they are cross-origin (no CORS header), they leak
// the provider URL into the page's network log, and `text/html` served from our
// origin is the session-riding primitive config.IsMediaContentType exists to
// stop.
//
// So the proxy relays the playlist itself and rewrites every reference to an
// inner URL on this server. RewriteHLS is the pure function that does the
// rewriting: no network, no globals, no logging, so its rules can be tested
// exhaustively without an upstream.

// ErrNotAPlaylist is returned when the document does not start with #EXTM3U.
//
// It is a distinct error because the alternative — rewriting whatever we got —
// turns a provider's HTML error page into a "playlist" whose every line becomes a
// signed URL, and the player then reports a stream error with no useful cause.
// The caller answers 502 and logs it.
var ErrNotAPlaylist = errors.New("proxy: document is not an HLS playlist")

// RewriteContext is everything RewriteHLS needs to know about the manifest.
type RewriteContext struct {
	// BaseURL is the absolute URL the playlist was fetched from. Relative and
	// protocol-relative references resolve against it, which is what the HLS
	// specification says they do.
	BaseURL string

	// Sign maps an absolute upstream URL to the URL the client should request.
	// The rewriter knows nothing about the query shape, the signature or the
	// expiry; that belongs to the caller, which is also what keeps this function
	// testable without a secret.
	//
	// A nil Sign leaves references untouched, which is only useful in tests.
	Sign func(string) string

	// SignManifest, when set, is used instead of Sign for the references that are
	// themselves playlists — a variant named by #EXT-X-STREAM-INF, an alternate
	// audio track named by #EXT-X-MEDIA, a child rendition named by
	// #EXT-X-RENDITION-REPORT.
	//
	// The distinction is not cosmetic. A player asks for a variant playlist the
	// same way it asks for a segment: one HTTP GET of one signed URL. The server
	// has to know which of the two it is about to receive, because the answers are
	// different documents — a rewritten playlist, or the bytes relayed as-is — and
	// the only reliable signal is the one the *playlist* gave us. It cannot be the
	// URL: the measured master playlist names its variant as
	// `https://player.example/hls/<long opaque path>` with no `.m3u8` anywhere, so a
	// suffix check would stream a playlist's bytes into the player as if it were a
	// segment. This callback is how that knowledge survives from the parent
	// playlist into the child's URL. A nil value means "treat every reference the
	// same", which is what a caller with no inner route wants.
	SignManifest func(string) string
}

// RewriteHLS rewrites every resource reference in a playlist.
//
// It returns the rewritten document and the absolute upstream URLs it found, in
// order. The caller uses that list to record which hosts the playlist named: the
// provider's request headers (Referer, Cookie) may only be replayed towards those
// hosts and not to the internet at large. URLs are returned rather than hosts so
// the caller can decide that policy itself and so this function stays free of it.
//
// The output keeps the input's line endings byte for byte — mixed CRLF/LF in one
// playlist stays mixed — because a playlist is compared by players and some
// providers serve CRLF. Anything that is not a URI reference (comments, #EXTINF
// lines, empty lines) is copied through unchanged; `#EXT-X-STREAM-INF` is a tag
// whose URI is on the *next* line, so that line is rewritten as a plain URI.
func RewriteHLS(playlist []byte, ctx RewriteContext) ([]byte, []string, error) {
	// Strip UTF-8 BOM if present, then check the #EXTM3U marker.
	playlist = bytes.TrimPrefix(playlist, []byte{0xEF, 0xBB, 0xBF})
	// A playlist that does not begin with the marker is not a playlist. Leading
	// whitespace is tolerated because a provider sometimes prepends a blank line,
	// and refusing that would break a working stream for no gain.
	trimmed := bytes.TrimLeft(playlist, " \t\r\n")
	if !bytes.HasPrefix(trimmed, []byte("#EXTM3U")) {
		return nil, nil, ErrNotAPlaylist
	}

	base, err := url.Parse(ctx.BaseURL)
	if err != nil || base.Scheme == "" || base.Host == "" {
		return nil, nil, fmt.Errorf("proxy: rewrite HLS: base URL %q is not absolute", ctx.BaseURL)
	}

	// A signed reference adds the proxy query and a base64-encoded directory.
	// Cap the preallocation hint so a crafted playlist packed with #EXTINF:
	// tokens cannot trigger a huge upfront allocation.
	segments := min(bytes.Count(playlist, []byte("#EXTINF:")), 4096)
	refs := make([]string, 0, segments+1)
	rw := hlsRewriter{base: base, ctx: ctx, refs: &refs}
	if segments > 0 {
		// Resolve the directory once, including escaping and dot normalization.
		rw.directory = strings.TrimSuffix(base.ResolveReference(&url.URL{Path: "x"}).String(), "x")
	}
	extra := 0
	if ctx.Sign != nil {
		extra = segments * (80 + min(256, len(rw.directory)*4/3))
	}
	out := make([]byte, 0, len(playlist)+extra)

	// nextIsManifest carries #EXT-X-STREAM-INF across the line boundary. That tag
	// has no URI of its own; the URI that names the variant is the *next* line,
	// and it looks exactly like a segment line. Without this flag a master
	// playlist's variants would be signed as segments and proxied as bytes.
	nextIsManifest := false
	for rest := playlist; len(rest) > 0; {
		var line []byte
		var ending string
		if i := bytes.IndexByte(rest, '\n'); i >= 0 {
			line, rest = rest[:i], rest[i+1:]
			if len(line) > 0 && line[len(line)-1] == '\r' {
				line, ending = line[:len(line)-1], "\r\n"
			} else {
				ending = "\n"
			}
		} else {
			// A final line with no terminator keeps having none.
			line, rest = rest, nil
			ending = ""
		}

		trimmed := bytes.TrimSpace(line)
		switch {
		case len(trimmed) == 0:
			out = append(out, line...)
		case trimmed[0] == '#':
			if bytes.HasPrefix(trimmed, []byte("#EXT-X-")) {
				out = append(out, rw.tag(string(line))...)
			} else {
				out = append(out, line...)
			}
		default:
			out = rw.appendReference(out, line, trimmed, nextIsManifest)
		}
		nextIsManifest = bytes.HasPrefix(trimmed, []byte("#EXT-X-STREAM-INF:"))
		out = append(out, ending...)
	}
	return out, refs, nil
}

// hlsRewriter holds the per-playlist state the line rules share.
type hlsRewriter struct {
	directory string
	base      *url.URL
	ctx       RewriteContext
	refs      *[]string
}

// sign returns the inner URL for an absolute upstream URL.
//
// A manifest reference and a byte reference get different callbacks so the child
// request says which document it expects; see RewriteContext.SignManifest.
func (r hlsRewriter) sign(absolute string, isManifest bool) string {
	if isManifest {
		if r.ctx.SignManifest != nil {
			return r.ctx.SignManifest(absolute)
		}
		if r.ctx.Sign != nil {
			return r.ctx.Sign(absolute)
		}
		return absolute
	}
	if r.ctx.Sign != nil {
		return r.ctx.Sign(absolute)
	}
	return absolute
}

// uriAttributes are the tag attributes whose value is a resource reference.
//
// Each is a comma-separated attribute list inside the tag, and the URI is quoted.
// The tag is kept otherwise byte-identical: attribute order and any other
// attribute's quoting are the provider's choice and re-serialising them risks
// changing a playlist a player already accepts.
var uriAttributes = []string{"URI"}

// manifestURITags are the tags whose URI="…" names another *playlist*, not a
// segment or a key.
//
// #EXT-X-MEDIA names an alternate audio/subtitle rendition's own playlist,
// #EXT-X-I-FRAME-STREAM-INF an I-frame playlist, and #EXT-X-RENDITION-REPORT the
// playlist of a sibling rendition in a low-latency stream. #EXT-X-SESSION-DATA is
// deliberately absent: its URI points at a JSON metadata file, which is neither a
// playlist nor media, so it is relayed as bytes.
var manifestURITags = map[string]bool{
	"#EXT-X-MEDIA":              true,
	"#EXT-X-I-FRAME-STREAM-INF": true,
	"#EXT-X-IMAGE-STREAM-INF":   true,
	"#EXT-X-RENDITION-REPORT":   true,
}

// uriTags are the tags that carry a URI attribute at all.
var uriTags = map[string]bool{
	"#EXT-X-MEDIA":              true,
	"#EXT-X-KEY":                true,
	"#EXT-X-MAP":                true,
	"#EXT-X-I-FRAME-STREAM-INF": true,
	"#EXT-X-IMAGE-STREAM-INF":   true,
	"#EXT-X-SESSION-KEY":        true,
	"#EXT-X-SESSION-DATA":       true,
	"#EXT-X-PART":               true,
	"#EXT-X-PRELOAD-HINT":       true,
	"#EXT-X-RENDITION-REPORT":   true,
}

// tag rewrites URI="…" inside the tags that carry one.
func (r hlsRewriter) tag(s string) []byte {
	// The tags that carry a URI attribute. A comment line that happens to contain
	// `URI="…"` is not one of these and must not be touched.
	name := tagName(s)
	if !uriTags[name] {
		return []byte(s)
	}
	isManifest := manifestURITags[name]

	out := s
	for _, attr := range uriAttributes {
		out = replaceQuotedAttribute(out, attr, r, isManifest)
	}
	return []byte(out)
}

// tagName returns the tag up to the first colon, e.g. "#EXT-X-KEY".
func tagName(s string) string {
	t := strings.TrimSpace(s)
	if i := strings.IndexByte(t, ':'); i >= 0 {
		return t[:i]
	}
	return t
}

// replaceQuotedAttribute rewrites every `NAME="value"` occurrence in one tag.
//
// Deliberately a scanner rather than a split on commas: a URI may itself contain
// a comma (`/hls/a,b/seg.ts` is legal in a path), so splitting the attribute list
// would corrupt it. The rule implemented here is the HLS one — the value runs to
// the next unescaped double quote — which needs no knowledge of attribute order.
func replaceQuotedAttribute(s, attr string, r hlsRewriter, isManifest bool) string {
	needle := attr + `="`
	var b strings.Builder
	b.Grow(len(s))
	rest := s
	for {
		i := strings.Index(rest, needle)
		if i < 0 {
			b.WriteString(rest)
			return b.String()
		}
		// `URI=` must be an attribute start, not the tail of e.g. `X-URI=`.
		if i > 0 {
			prev := rest[i-1]
			if prev != ',' && prev != ':' {
				b.WriteString(rest[:i+len(needle)])
				rest = rest[i+len(needle):]
				continue
			}
		}
		b.WriteString(rest[:i+len(needle)])
		rest = rest[i+len(needle):]

		end := strings.IndexByte(rest, '"')
		if end < 0 {
			// Unterminated: leave the line alone rather than corrupting it.
			b.WriteString(rest)
			return b.String()
		}
		value := rest[:end]
		rest = rest[end:]

		rewritten, ok := resolveHLSReference(value, r.base)
		if !ok {
			b.WriteString(value)
			continue
		}
		*r.refs = append(*r.refs, rewritten)
		b.WriteString(r.sign(rewritten, isManifest))
	}
}

// Only bare, unreserved filenames can bypass net/url. Escapes, paths,
// queries, fragments and dot segments all use the general resolver.
func simpleFilename(raw []byte) bool {
	for _, c := range raw {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.' || c == '~') {
			return false
		}
	}
	return string(raw) != "." && string(raw) != ".."
}

func (r hlsRewriter) appendReference(out, line, raw []byte, isManifest bool) []byte {
	var absolute string
	if r.directory != "" && simpleFilename(raw) {
		absolute = r.directory + string(raw)
	} else {
		var ok bool
		absolute, ok = resolveHLSReference(string(raw), r.base)
		if !ok {
			return append(out, line...)
		}
	}
	*r.refs = append(*r.refs, absolute)
	lead := len(line) - len(bytes.TrimLeft(line, " \t"))
	out = append(out, line[:lead]...)
	return append(out, r.sign(absolute, isManifest)...)
}

// resolveHLSReference turns a reference as written in the playlist into an
// absolute URL.
//
// Three forms occur, and the protocol-relative one is the reason this is not a
// single url.Parse call: `//cdn.example/seg.ts` inherits the *scheme* of the
// playlist, and url.Parse leaves it schemeless.
func resolveHLSReference(ref string, base *url.URL) (string, bool) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return "", false
	}
	if strings.HasPrefix(ref, "#") {
		// A tag or comment; not a reference.
		return "", false
	}
	if strings.HasPrefix(ref, "//") {
		ref = base.Scheme + ":" + ref
	}
	u, err := url.Parse(ref)
	if err != nil {
		return "", false
	}
	resolved := base.ResolveReference(u)
	if resolved.Scheme == "" || resolved.Host == "" {
		// Nothing a browser could fetch; leave the line as the provider wrote it
		// rather than producing a signed URL for something that is not a URL.
		return "", false
	}
	return resolved.String(), true
}

// HLSContentTypes are the media types a playlist may arrive as. Compared on the
// media type alone, so a `; charset=utf-8` parameter does not defeat the check.
var HLSContentTypes = map[string]bool{
	"application/vnd.apple.mpegurl": true,
	"application/x-mpegurl":         true,
	"audio/mpegurl":                 true,
	"application/mpegurl":           true,
	"audio/x-mpegurl":               true,
}

// IsHLSContentType reports whether an upstream content type names a playlist.
func IsHLSContentType(raw string) bool {
	mt := strings.TrimSpace(raw)
	if i := strings.IndexByte(mt, ';'); i >= 0 {
		mt = mt[:i]
	}
	return HLSContentTypes[strings.ToLower(strings.TrimSpace(mt))]
}

// LooksLikePlaylist reports whether a document body starts with the HLS marker.
//
// Some CDNs serve a playlist as text/plain or text/html with no useful type; the
// marker is the only reliable signal, and the rewriter refuses anything else
// anyway.
func LooksLikePlaylist(body []byte) bool {
	body = bytes.TrimPrefix(body, []byte{0xEF, 0xBB, 0xBF})
	return bytes.HasPrefix(bytes.TrimLeft(body, " \t\r\n"), []byte("#EXTM3U"))
}

// PlaylistMarker is the first line every HLS playlist must carry, exported so the
// handler's own checks and the rewriter cannot disagree about it.
const PlaylistMarker = "#EXTM3U"
