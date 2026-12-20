// Package provider is the HTTP client for the Node sidecar that runs
// provider bundles. It resolves a title (or a single episode) into
// stream candidates and hands the API a client-safe view of them.
//
// The security boundary lives here: a Candidate carries the real upstream URL
// and any headers needed to fetch it, and those fields are server-side only —
// they must never be serialised into a response body. Clients get Source
// values, which have no URL and no headers by construction, and reach the
// stream through /api/stream/play with the opaque id built by SourceID. That
// keeps the CDN host and the provider's credentials out of the browser and
// keeps every playback request visible in one place, where the host allow-list
// and the SSRF guards can be applied.
package provider

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

// Format is the container the candidate points at. It decides how the stream is
// served: an HLS playlist needs its nested playlists and segments proxied and
// its relative URIs rewritten, while an MP4 is passed through as a byte range.
// Guessing from the URL suffix is not an option — provider bundles return
// signed URLs whose path carries no extension.
type Format string

const (
	FormatHLS Format = "hls"
	FormatMP4 Format = "mp4"
)

// Candidate is one resolved stream. URL and Headers are server-side only:
// they must never be serialised into a response body.
//
// Headers exists because several providers only answer with a Referer or a
// cookie tied to the page the link came from; dropping them makes the URL look
// valid but return 403 from the CDN. Keeping them here (and never in Source) is
// what lets the proxy send them without the browser ever seeing them.
type Candidate struct {
	Provider string            `json:"provider"`
	URL      string            `json:"url"`
	Headers  map[string]string `json:"headers,omitempty"`
	Quality  string            `json:"quality"`
	Format   Format            `json:"format"`
	Lang     string            `json:"lang"`
	// Display is the provider's human name, as the manifest gave it ("Imu",
	// "Provider A"). It is empty when the sidecar did not supply one, and the
	// render site falls back to Provider — not this struct and not the API, so
	// there is exactly one naming rule.
	Display string `json:"provider_name"`
}

// Source is the client-facing view of a Candidate. It carries no URL and no
// headers by construction — the only way to reach the stream is through
// /api/stream/play with the opaque ID.
//
// This is a separate struct rather than a Candidate with the fields blanked,
// so a leak requires someone to deliberately add a URL field here; a scrubber
// would have to be remembered at every call site.
type Source struct {
	ID       string `json:"id"`
	Provider string `json:"provider"`
	// Display is the provider's human name. The UI renders this; Provider is the
	// namespaced working key and is not meant for a viewer to read.
	Display string `json:"display"`
	Quality string `json:"quality"`
	Format  Format `json:"format"`
	Lang    string `json:"lang"`
	// NeedsHeaders reports WHETHER the candidate carries headers, never what they
	// are. It exists because the direct-download button tells the viewer "bu
	// bağlantı sağlayıcı başlığı taşımaz" — a warning that is false for a provider
	// that needs no Referer, and a label that lies is worse than no label.
	//
	// A bare bool rather than the map: this struct is what reaches the browser, and
	// a `map[string]string` field here would be the exact leak the type exists to
	// make impossible. The omitempty keeps headerless candidates indistinguishable
	// from the pre-existing shape.
	NeedsHeaders bool  `json:"headers,omitempty"`
	UsageBytes   int64 `json:"usage_bytes,omitempty"`
}

// SourcesResult is a partial-tolerant fan-out result.
//
// A single slow or broken provider must not fail the whole request: measured
// resolution ranges from a few seconds to the deadline, and one dead bundle
// would otherwise make a playable title look unavailable. Partial plus Missing
// let the UI say "kaynak bulunamadı" for the failed ones instead of showing a
// hard error over results that did come back.
type SourcesResult struct {
	Sources []Source `json:"sources"`
	// Partial is true when at least one provider timed out or errored but
	// others answered.
	Partial bool `json:"partial"`
	// Missing names the providers that failed, for the UI to say
	// "kaynak bulunamadı" instead of showing a hard error.
	Missing []string `json:"missing_providers"`
}

// sourceIDHashLen is the number of hex characters of the URL digest kept in an
// id. 64 bits is far more than a per-title candidate list needs (a handful of
// entries), and short enough to stay readable in a URL and in a log line.
const sourceIDHashLen = 16

// SourceID builds the opaque id for a candidate:
//
//	provider + ":" + quality + ":" + first 16 hex chars of sha256(url)
//
// with any non-alphanumeric character in provider/quality replaced by "-", and
// an empty quality replaced by "auto". The result matches
// ^[a-z0-9-]+:[a-z0-9-]+:[0-9a-f]{16}$.
//
// The URL is hashed rather than embedded because the id travels through the URL
// of /api/stream/play and may end up in a log or a share link; it must not carry
// a signed CDN link. The provider and quality stay in clear so an operator
// reading a log can tell which bundle answered. Determinism matters as much as
// the secrecy: the same candidate must produce the same id on the request that
// lists sources and on the later request that plays one, or the play call looks
// the candidate up and finds nothing.
//
// The provider and quality segments are lowercased before sanitising, because
// the id's documented charset is lowercase: a bundle named "SuperFlix" would
// otherwise produce "SuperFlix:..." and fail the very pattern the callers (and
// the play route) validate against, turning a playable title into "no source".
//
// An empty provider falls back to "unknown" for the same reason quality falls
// back to "auto": idSegment("") is "", and a bare empty segment fails the
// documented pattern ([a-z0-9-]+ needs at least one character), so a sidecar
// entry that omitted its name would mint an id the library itself rejects. The
// fallback keeps every id this function returns well-formed and keeps the hash —
// which is what actually identifies the candidate — unchanged.
func SourceID(c Candidate) string {
	quality := c.Quality
	if quality == "" {
		quality = "auto"
	}
	provider := idSegment(c.Provider)
	if provider == "" {
		provider = "unknown"
	}
	sum := sha256.Sum256([]byte(c.URL))
	digest := hex.EncodeToString(sum[:])
	return provider + ":" + idSegment(quality) + ":" + digest[:sourceIDHashLen]
}

// NewSource is the ONLY way a Candidate becomes a client-facing Source.
//
// It exists because there are two such paths — the collected listing
// (buildSourcesResult) and the per-event relay (handler/sources_stream.go) — and
// each one that spelled the fields out itself was a chance for them to disagree.
// They already did once: the `headers` flag was added to one and not the other, so
// a streamed row said "this link carries no provider headers" while the same row
// from the JSON route said the opposite.
//
// Adding a field to Source means adding it HERE, and the compiler then points at
// nowhere else.
func NewSource(c Candidate) Source {
	return Source{
		ID:       SourceID(c),
		Provider: c.Provider,
		Display:  c.Display,
		Quality:  c.Quality,
		Format:   c.Format,
		Lang:     c.Lang,
		// A flag, not the map. The row's direct-link note depends on it; the
		// headers themselves must never travel.
		NeedsHeaders: len(c.Headers) > 0,
	}
}

// idSegment reduces a provider or quality name to the id's [a-z0-9-] charset.
// Separators such as ':', '/', ' ' and '_' all collapse to '-'; a stray ':' is
// the dangerous one, because it would add a fourth colon-separated segment and
// make the id unparseable by whoever splits it.
func idSegment(raw string) string {
	var b strings.Builder
	b.Grow(len(raw))
	for _, r := range strings.ToLower(raw) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			continue
		}
		b.WriteByte('-')
	}
	return b.String()
}
