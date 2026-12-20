package config

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"syscall"
	"time"
)

// Media URL policy — SSRF and credential-leak containment for the stream proxy.
//
// The video URL is *not* something this server chose: it comes out of a
// third-party scraper's JSON, and the streamer then attaches that bundle's
// per-stream request headers (Referer, User-Agent, Cookie) to whatever host it
// found there. That is two problems in one:
//
//   - SSRF. A hostile page a bundle scrapes can name http://169.254.169.254/...
//     (the cloud metadata service), http://127.0.0.1:8080/... (this very app) or
//     any RFC1918 address, and the server would fetch it and stream the answer to
//     the caller. The response is relayed from *this* process, so anything
//     reachable from inside the container network becomes readable by an
//     authenticated user, and often by an unauthenticated one via a redirect
//     chain.
//   - Header replay. The provider headers are what that CDN uses to decide
//     whether the request is legitimate. Attached to an attacker-chosen host they
//     are handed over on the first request -- no brute force, no second condition
//     -- and they include a Cookie for the providers that need one.
//
// So the URL is validated once, in the handler, before the handler builds a
// proxy.StreamOptions, and the streamer re-checks the host before it puts the
// headers on the wire. Both sides use this one implementation so the two can
// never disagree about what "allowed" means.

// ErrMediaURLNotAllowed is returned for a media URL that fails the policy. It
// is deliberately coarse: the detailed reason is logged server-side, never
// returned to the client, because this error text ends up in an HTTP body.
var ErrMediaURLNotAllowed = errors.New("media URL is not allowed")

// allowedMediaSchemes are the URL schemes a media link may use.
//
// https only. Plain http would put the replayed provider headers and the media
// bytes on the wire in the clear, and it is also the difference between "the
// bundle's page named this URL" and "someone on the path can rewrite it".
var allowedMediaSchemes = map[string]bool{"https": true}

// carrierContentTypes are the non-`video/*` types a media response may
// legitimately carry: the two adaptive-streaming manifests and a raw byte
// stream for formats with no registered type. Anything outside this set is
// replaced with application/octet-stream by the proxy, because every remaining
// type is one a browser can be talked into rendering.
var carrierContentTypes = map[string]bool{
	"application/vnd.apple.mpegurl": true,
	"application/x-mpegurl":         true, // non-standard spelling many CDNs emit; downgrading it breaks HLS
	"application/dash+xml":          true,
	"application/octet-stream":      true,
}

// IsMediaContentType reports whether a Content-Type may be relayed to the
// browser unchanged.
//
// The rule is "video/* or a streaming manifest or raw bytes", and the reason is
// session riding: this proxy answers on the *application's own origin*, so an
// upstream `Content-Type: text/html` makes the browser render the upstream's
// markup as a first-party page. The session cookie is HttpOnly, so script
// cannot read it — but it is sent automatically on every same-origin request,
// which is exactly what a same-origin page needs. The allow-list is the
// load-bearing half of that defence; X-Content-Type-Options: nosniff covers the
// declared-but-actually-something-else case.
//
// Parameters (charset=…) are ignored: a type is compared on its media type
// alone, so "video/mp4; codecs=avc1" is accepted.
func IsMediaContentType(raw string) bool {
	mt := mediaTypeOnly(raw)
	if mt == "" {
		return false
	}
	if strings.HasPrefix(mt, "video/") {
		return true
	}
	return carrierContentTypes[mt]
}

func mediaTypeOnly(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	// mime.ParseMediaType would be the canonical parser, but it lower-cases and
	// validates, and the only thing needed here is the part before ';', so a
	// split keeps this package free of the mime dependency.
	if i := strings.IndexByte(raw, ';'); i >= 0 {
		raw = raw[:i]
	}
	return strings.ToLower(strings.TrimSpace(raw))
}

// MediaHostPolicy returns the hostnames a media URL may point at, and whether
// the allow-list was left empty.
//
// An EMPTY MEDIA_HOSTS MEANS "ANY PUBLIC HOST", and that is a deliberate
// compatibility choice, not an oversight:
//
//   - The provider bundles hand out media links on CDN hosts that are not the
//     sidecar's host, are not in this repository and change whenever a provider
//     rotates a CDN (e.g. rotating segments across cdn1.example and
//     cdn2.example within one day). Defaulting to a hard-coded list would break
//     playback the moment anything rotated.
//   - The sharp edge — reaching 127.0.0.1, 169.254.0.0/16 or an RFC1918 address
//     from inside the container — is closed unconditionally, regardless of the
//     allow-list, by ValidateMediaURL.
//
// What an empty list does NOT buy is containment of the REPLAYED HEADERS: the
// per-stream Referer/User-Agent/Cookie a bundle supplies still follow any public
// host the scraped page names. Setting MEDIA_HOSTS to the provider CDN hosts is
// what closes that, so cmd/server logs a warning while the list is empty.
func (c *Config) MediaHostPolicy() (hosts []string, open bool) {
	open = true
	for _, raw := range strings.Split(c.MediaHosts, ",") {
		h := normaliseMediaHost(raw)
		if h == "" {
			continue
		}
		open = false
		hosts = append(hosts, h)
	}
	return hosts, open
}

// normaliseMediaHost lower-cases an allow-list entry and strips the scheme and
// any port, so "HTTPS://CDN.Example.com:8443/x" and "cdn.example.com" mean the
// same thing. Entries are compared as hosts, never as URLs, because that is the
// granularity the policy is about.
func normaliseMediaHost(raw string) string {
	h := strings.TrimSpace(raw)
	if h == "" {
		return ""
	}
	if i := strings.Index(h, "://"); i >= 0 {
		h = h[i+3:]
	}
	// Cut at the first path/query/fragment character, then at the port.
	if i := strings.IndexAny(h, "/?#"); i >= 0 {
		h = h[:i]
	}
	if strings.HasPrefix(h, "[") { // [::1]:8443
		if end := strings.Index(h, "]"); end >= 0 {
			return strings.ToLower(h[:end+1])
		}
	}
	if i := strings.LastIndexByte(h, ':'); i >= 0 {
		// A bare IPv6 literal has several colons and no port; a host:port has
		// exactly one.
		if strings.Count(h, ":") == 1 {
			h = h[:i]
		}
	}
	return strings.ToLower(strings.TrimSuffix(h, "."))
}

// ValidateMediaURL reports whether rawURL may be fetched by the stream proxy.
//
// Checked in order, cheapest and most decisive first:
//
//  1. it parses;
//  2. the scheme is https, so the replayed headers and the media bytes are not
//     sent in the clear;
//  3. there is a host, and it is not an IP literal in a range that must never
//     be reachable from a server: unspecified (0.0.0.0), loopback, link-local
//     (169.254.0.0/16 — the cloud metadata endpoint), RFC1918, unique-local,
//     multicast, and the RFC 6598 carrier-grade NAT range that is neither
//     public nor RFC1918 but is just as internal;
//  4. the host is on the allow-list (see MediaHostPolicy).
//
// Step 3 is unconditional, so it protects the "MEDIA_HOSTS is empty"
// deployments too, which is the configuration every current install is running.
func (c *Config) ValidateMediaURL(rawURL string) error {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return fmt.Errorf("%w: the upstream returned no link", ErrMediaURLNotAllowed)
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return fmt.Errorf("%w: not a parsable URL", ErrMediaURLNotAllowed)
	}
	scheme := strings.ToLower(u.Scheme)
	if !allowedMediaSchemes[scheme] {
		return fmt.Errorf("%w: scheme %q is not https", ErrMediaURLNotAllowed, scheme)
	}
	host := strings.ToLower(u.Hostname())
	if host == "" {
		return fmt.Errorf("%w: no host in the URL", ErrMediaURLNotAllowed)
	}
	return c.MediaHostAllowed(host)
}

// MediaHostAllowed applies steps 3 and 4 of ValidateMediaURL to a bare hostname.
//
// Split out because the stream proxy has the same question to ask from the other
// side — "may I put the provider's request headers on a request to this host?"
// — and it has a host, not a URL. One implementation, so the two answers cannot
// disagree.
func (c *Config) MediaHostAllowed(host string) error {
	host = strings.ToLower(strings.TrimSpace(host))
	if host == "" {
		return fmt.Errorf("%w: no host", ErrMediaURLNotAllowed)
	}
	if ip := net.ParseIP(host); ip != nil {
		if !isRoutableMediaIP(ip) {
			return fmt.Errorf("%w: %s is a non-routable address", ErrMediaURLNotAllowed, host)
		}
		// A public IP literal is fine and needs no allow-list entry: it is
		// already pinned to one address, and a hostname would be strictly
		// weaker. Anything that is not public was rejected above.
		return nil
	}
	// A hostname that is not plain LDH cannot be reasoned about: some resolvers
	// and browsers treat U+3002 (IDEOGRAPHIC FULL STOP), U+FF0E and friends as
	// label separators, so "cdn.example。evil.example" can be one name to Go and
	// two to whatever dials it — an allow-list bypass by homoglyph, and on an
	// empty allow-list a way to hand the resolver a name of your choosing.
	// Refusing the character class outright is the only answer that does not
	// depend on which resolver sits underneath. Checked *before* the empty-list
	// case on purpose.
	if !isASCIIHostname(host) {
		return fmt.Errorf("%w: host %q is not a plain ASCII hostname", ErrMediaURLNotAllowed, host)
	}
	hosts, open := c.MediaHostPolicy()
	if open {
		// Documented in MediaHostPolicy: an empty allow-list accepts any public
		// host, because the provider's CDN hosts are not knowable in advance.
		return nil
	}
	for _, allowed := range hosts {
		if mediaHostMatches(host, allowed) {
			return nil
		}
	}
	return fmt.Errorf("%w: host %q is not in MEDIA_HOSTS", ErrMediaURLNotAllowed, host)
}

// ManifestHostException reports whether host was named exactly in
// MANIFEST_HOST_ALLOWLIST, i.e. whether the manifest policy's narrow exception
// applies to it.
//
// Exact match only, and deliberately narrower than mediaHostMatches: no "*.", no
// CIDR, no suffix test. A manifest host is where the sidecar downloads and
// executes code from, so the exception list is the one place an operator names a
// host the address rules refuse — and it must mean exactly the strings they
// typed. "192.168.1.10" therefore allows that address and not 192.168.1.11, and
// an entry "*.lan" allows nothing at all rather than everything under .lan.
// Widening it would turn "let my own addon through" into a standing hole for a
// whole domain.
//
// Entries go through normaliseMediaHost, so a scheme, path or port in the list is
// stripped and the comparison is on the host alone: "http://192.168.1.10:11470/"
// names the host 192.168.1.10, and every port on it. Port-scoping would be a false
// kind of precision — the exception is about trusting a machine, and an addon's
// port is the first thing its author changes.
//
// Brackets are stripped from BOTH sides before comparing. They are URL syntax, not
// part of the address: an operator writing an IPv6 LAN addon as
// `[fe80::1]` (which is how it appears in a URL) produces an entry that
// normaliseMediaHost keeps bracketed — it has to, to find the port after the `]` —
// while url.Hostname() on the request URL returns the bare `fe80::1`. Compared
// raw, every bracketed IPv6 entry would silently match nothing, and the operator
// would see "host is not in MANIFEST_HOST_ALLOWLIST" for a host they can see in it.
func (c *Config) ManifestHostException(host string) bool {
	host = stripIPv6Brackets(strings.ToLower(strings.TrimSpace(host)))
	if host == "" {
		return false
	}
	for _, raw := range strings.Split(c.ManifestHosts, ",") {
		if stripIPv6Brackets(normaliseMediaHost(raw)) == host {
			return true
		}
	}
	return false
}

// stripIPv6Brackets removes the "[" and "]" that delimit an IPv6 literal in a URL.
func stripIPv6Brackets(host string) string {
	return strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
}

// ManifestHostAllowlist returns MANIFEST_HOST_ALLOWLIST as the sidecar wants it: a
// list of bare, lower-cased hosts with no scheme, port or brackets.
//
// It goes through the same normalisation ManifestHostException uses, and that is the
// point of the function existing at all. The API decides whether a manifest may be
// fetched; the sidecar decides whether a BUNDLE may be downloaded, and it does that
// against the list it was handed on /registry/sync. If the two disagreed about what an
// entry means, an operator's `http://192.168.1.10:11470/` would pass the API's check and
// be refused by the sidecar's — a failure with two different log lines in two
// containers and no obvious cause.
//
// Brackets are stripped rather than kept. normaliseMediaHost has to keep them to find
// the port after the `]`, but the sidecar compares the list against a URL's host, which
// url.Hostname() — and everything else outside this package — renders bare.
func (c *Config) ManifestHostAllowlist() []string {
	if c == nil {
		return nil
	}
	out := make([]string, 0, 4)
	for _, raw := range strings.Split(c.ManifestHosts, ",") {
		h := stripIPv6Brackets(normaliseMediaHost(raw))
		if h == "" {
			continue
		}
		out = append(out, h)
	}
	if len(out) == 0 {
		// nil, not an empty slice: the wire omits an empty allow-list, and `allow_hosts:
		// []` and "no allow-list" are the same statement to the sidecar.
		return nil
	}
	return out
}

// allowedManifestSchemes are the schemes a manifest URL may use when its host is
// on MANIFEST_HOST_ALLOWLIST. https is the only one otherwise; plain http exists
// here because the exception list's canonical member —
// http://192.168.1.10:11470/manifest.json, a Stremio addon on the operator's own
// LAN — cannot be served over TLS at all in the usual setup.
var allowedManifestSchemes = map[string]bool{"https": true, "http": true}

// ValidateManifestURL reports whether rawURL may be fetched as a manifest (or as
// a provider bundle derived from its base).
//
//  1. the URL parses and has a host;
//  2. if the host is named in MANIFEST_HOST_ALLOWLIST, http and https are both
//     accepted regardless of the address — that is the whole point of the list;
//  3. otherwise the scheme must be https and the host must be public, ASCII and
//     routable.
//
// Step 3 asks cfg.MediaHostAllowed against an EMPTY Config on purpose, and this is
// the one design decision in the function worth explaining. MediaHostAllowed
// answers two questions at once — "is this address safe to reach from inside the
// container" and "is this host on MEDIA_HOSTS" — and only the first is a manifest
// question:
//
//   - The media allow-list exists because a media fetch replays the provider's own
//     Referer/User-Agent/Cookie to whatever host the bundle named. A manifest fetch
//     carries no provider headers, so there is no credential to contain.
//   - Coupling the two would break sync for anyone who has tightened MEDIA_HOSTS:
//     with MEDIA_HOSTS=cdn.example.com, all four seeded manifests would start
//     failing with "host is not in MEDIA_HOSTS", and the remedy (adding every
//     manifest host there) would re-open the media list to those hosts — the
//     opposite of what that operator asked for.
//
// An empty Config's MediaHostPolicy is documented as "any public host", so the call
// below is precisely the address rule with the list left out, and it is still the
// single copy of that rule (non-routable addresses, IPv4-mapped literals, CGNAT,
// non-ASCII hostnames).
//
// The exception is intentionally one-way: being on the manifest list grants no
// media URL, so a manifest that points a stream at the same LAN host still goes
// through ValidateMediaURL and is still refused.
func (c *Config) ValidateManifestURL(rawURL string) error {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return fmt.Errorf("%w: no manifest URL", ErrMediaURLNotAllowed)
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return fmt.Errorf("%w: manifest URL does not parse", ErrMediaURLNotAllowed)
	}
	host := strings.ToLower(u.Hostname())
	if host == "" {
		return fmt.Errorf("%w: no host in the manifest URL", ErrMediaURLNotAllowed)
	}
	scheme := strings.ToLower(u.Scheme)
	if c.ManifestHostException(host) {
		if !allowedManifestSchemes[scheme] {
			return fmt.Errorf("%w: manifest scheme %q is not http or https", ErrMediaURLNotAllowed, scheme)
		}
		return nil
	}
	if scheme != "https" {
		return fmt.Errorf("%w: manifest scheme %q is not https (a plain-http host must be named in MANIFEST_HOST_ALLOWLIST)", ErrMediaURLNotAllowed, scheme)
	}
	return publicHostPolicy.MediaHostAllowed(host)
}

// publicHostPolicy is an empty Config, used only for its address rule. See the
// comment in ValidateManifestURL: an empty MediaHosts means "any public host", so
// this value answers "is this host public, ASCII and routable" and nothing else.
var publicHostPolicy = &Config{}

// isASCIIHostname reports whether host consists only of the characters a DNS
// label is built from, plus the underscore some real CDNs still use. "_" is
// included on purpose: excluding it would refuse a legitimate host, and it
// cannot be used to smuggle a separator.
func isASCIIHostname(host string) bool {
	for i := 0; i < len(host); i++ {
		c := host[i]
		switch {
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9', c == '-', c == '.', c == '_':
		default:
			return false
		}
	}
	return host != ""
}

// mediaHostMatches reports whether host satisfies one allow-list entry.
//
// A leading "*." is a wildcard for that domain and any subdomain, because a
// provider typically serves media from cdn.example.com and cdn2.example.com and
// an operator should not have to chase the list. Everything else is an exact
// match: a suffix match without the dot boundary ("evilcdn.example.com" vs
// "cdn.example.com") would be an open door, and the whole point of the
// allow-list is that it is closed by default.
func mediaHostMatches(host, allowed string) bool {
	if allowed == host {
		return true
	}
	if rest, ok := strings.CutPrefix(allowed, "*."); ok {
		return host == rest || strings.HasSuffix(host, "."+rest)
	}
	return false
}

// isRoutableMediaIP reports whether ip is a public unicast address, i.e. one
// that a media CDN could plausibly live on.
func isRoutableMediaIP(ip net.IP) bool {
	// Compare the 4-byte form when there is one: an IPv4-mapped literal such as
	// ::ffff:127.0.0.1 is a loopback address wearing a disguise, and the
	// IsLoopback/IsLinkLocalUnicast predicates only see it correctly after To4.
	if v4 := ip.To4(); v4 != nil {
		ip = v4
	}
	if ip.IsUnspecified() || ip.IsLoopback() || ip.IsPrivate() ||
		ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsInterfaceLocalMulticast() {
		return false
	}
	// IsGlobalUnicast excludes loopback, link-local, multicast and the
	// unspecified address, but it *includes* the ranges below, which are just as
	// much "inside the network" as RFC1918.
	if !ip.IsGlobalUnicast() {
		return false
	}
	if v4 := ip.To4(); v4 != nil {
		// 100.64.0.0/10 — RFC 6598 shared address space (CGNAT). Routable inside
		// an operator's network, so it reaches whatever else lives there.
		if v4[0] == 100 && v4[1] >= 64 && v4[1] <= 127 {
			return false
		}
		// 192.0.0.0/24 — IETF protocol assignments, and 198.18.0.0/15 — the
		// benchmarking range some container runtimes hand out.
		if v4[0] == 192 && v4[1] == 0 && v4[2] == 0 {
			return false
		}
		if v4[0] == 198 && (v4[1] == 18 || v4[1] == 19) {
			return false
		}
	}
	return true
}

// GuardedDial checks the actual resolved socket address before connect, so a
// DNS change cannot redirect a public URL to a private service. Only manifest
// clients may grant an exception for an explicitly trusted hostname.
func GuardedDial(exception func(string) bool) func(context.Context, string, string) (net.Conn, error) {
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			return nil, err
		}
		d := net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
		if exception == nil || !exception(host) {
			d.Control = func(_, addr string, _ syscall.RawConn) error {
				ip, _, err := net.SplitHostPort(addr)
				if err != nil || !isRoutableMediaIP(net.ParseIP(ip)) {
					return ErrMediaURLNotAllowed
				}
				return nil
			}
		}
		return d.DialContext(ctx, network, address)
	}
}
