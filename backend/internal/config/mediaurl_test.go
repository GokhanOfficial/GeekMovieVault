package config

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// ---------------------------------------------------------------------------
// Media URL policy (SSRF + credential containment)
// ---------------------------------------------------------------------------

// TestValidateMediaURLRejectsEverythingThatIsNotAPublicHTTPSHost is the SSRF
// guard.
//
// The video URL arrives from the upstream panel's JSON and is fetched by this
// process *with* the provider's credentials attached. If the panel is
// compromised, its API token leaks or its domain changes, a "link" value of
// http://169.254.169.254/... turns this server into a proxy for the cloud
// metadata service (and for anything else on the container network), relayed to
// the caller under this application's own origin. Every one of these has to be
// refused, and it must not depend on the allow-list being configured.
func TestValidateMediaURLRejectsEverythingThatIsNotAPublicHTTPSHost(t *testing.T) {
	// The configuration an existing deployment runs: no allow-list at all.
	cfg := &Config{}

	rejected := map[string]string{
		"cloud metadata":       "https://169.254.169.254/latest/meta-data/iam/security-credentials/",
		"link-local as IPv4":   "https://169.254.0.1/x.mkv",
		"loopback":             "https://127.0.0.1:8080/api/admin/users",
		"loopback as IPv6":     "https://[::1]:8080/x.mkv",
		"IPv4-mapped loopback": "https://[::ffff:127.0.0.1]/x.mkv",
		"unspecified v4":       "https://0.0.0.0/x.mkv",
		"unspecified v6":       "https://[::]/x.mkv",
		"RFC1918 10/8":         "https://10.0.0.5/x.mkv",
		"RFC1918 172.16/12":    "https://172.20.0.9/x.mkv",
		"RFC1918 192.168/16":   "https://192.168.1.1/x.mkv",
		"unique local IPv6":    "https://[fd00::1]/x.mkv",
		"CGNAT 100.64/10":      "https://100.100.100.200/latest/meta-data/",
		"protocol assignments": "https://192.0.0.8/x.mkv",
		"benchmarking 198.18":  "https://198.18.0.1/x.mkv",
		"plain http":           "http://cdn.example/play.mkv",
		"scheme relative":      "//cdn.example/play.mkv",
		"no scheme":            "cdn.example/play.mkv",
		"file scheme":          "file:///etc/passwd",
		"gopher scheme":        "gopher://127.0.0.1:11211/_stats",
		"empty":                "",
		"whitespace":           "   ",
		"no host":              "https:///play.mkv",
		// U+3002 IDEOGRAPHIC FULL STOP: one name to Go, two to anything that
		// treats it as a label separator. Refusing the character class outright
		// is the only answer that does not depend on the resolver underneath.
		"unicode host confusion": "https://cdn.example。evil.example/x.mkv",
	}
	for name, raw := range rejected {
		t.Run(name, func(t *testing.T) {
			err := cfg.ValidateMediaURL(raw)
			if err == nil {
				t.Fatalf("ValidateMediaURL(%q) = nil, want a rejection", raw)
			}
			if !errors.Is(err, ErrMediaURLNotAllowed) {
				t.Errorf("ValidateMediaURL(%q) = %v, want ErrMediaURLNotAllowed", raw, err)
			}
		})
	}
}

// TestValidateMediaURLAcceptsOrdinaryMediaHosts is the half that must not
// regress: the provider's CDN serves video over https from public addresses, and
// that has to keep working on a default configuration.
func TestValidateMediaURLAcceptsOrdinaryMediaHosts(t *testing.T) {
	cfg := &Config{}
	for _, raw := range []string{
		"https://cdn.example/play.mkv",
		"https://media.example.com:8443/hls/index.m3u8?token=abc&sig=xyz",
		"https://203.0.113.10/play.mp4",   // a public IP literal
		"https://[2606:4700::1111]/x.mkv", // a public IPv6 literal
		"HTTPS://CDN.EXAMPLE/Play.MKV",    // scheme and host case
	} {
		if err := cfg.ValidateMediaURL(raw); err != nil {
			t.Errorf("ValidateMediaURL(%q) = %v, want it accepted on a default configuration", raw, err)
		}
	}
}

// TestValidateMediaURLEnforcesTheConfiguredAllowList is what an operator gets
// when they name the provider's CDN hosts: every other public host is refused,
// which is what stops the credentials from following a hostile "link".
func TestValidateMediaURLEnforcesTheConfiguredAllowList(t *testing.T) {
	cfg := &Config{MediaHosts: " cdn.example.com , *.media.example , "}

	allowed := []string{
		"https://cdn.example.com/play.mkv",
		"https://CDN.EXAMPLE.COM/play.mkv",   // case-insensitive
		"https://a.media.example/x.mkv",      // wildcard subdomain
		"https://media.example/x.mkv",        // the wildcard's apex too
		"https://cdn.example.com:8443/x.mkv", // port is not part of the identity
	}
	for _, raw := range allowed {
		if err := cfg.ValidateMediaURL(raw); err != nil {
			t.Errorf("ValidateMediaURL(%q) = %v, want allowed", raw, err)
		}
	}

	refused := map[string]string{
		"other public host": "https://evil.example/play.mkv",
		// A suffix match without the dot boundary would let any host that ends
		// with the allowed name in — which is most of the DNS.
		"suffix without a dot":        "https://evilcdn.example.com/x.mkv",
		"the apex of a wildcard":      "https://a.b.media.example.attacker.tld/x.mkv",
		"a private address":           "https://127.0.0.1/x.mkv",
		"plain http on a listed host": "http://cdn.example.com/x.mkv",
	}
	for name, raw := range refused {
		t.Run(name, func(t *testing.T) {
			if err := cfg.ValidateMediaURL(raw); err == nil {
				t.Errorf("ValidateMediaURL(%q) = nil, want a rejection", raw)
			}
		})
	}
}

// TestMediaHostPolicyReportsAnOpenList pins the documented default: an empty
// MEDIA_HOSTS is *permissive*, not "deny everything" and not "the panel
// host". cmd/server's startup warning keys off exactly this, so the two cannot
// disagree about when the operator should be told.
func TestMediaHostPolicyReportsAnOpenList(t *testing.T) {
	hosts, open := (&Config{}).MediaHostPolicy()
	if !open {
		t.Errorf("an empty allow-list reported open=false with hosts %v; it must be open, see MediaHostPolicy", hosts)
	}
	if len(hosts) != 0 {
		t.Errorf("an empty allow-list produced hosts %v", hosts)
	}

	hosts, open = (&Config{MediaHosts: "cdn.example.com"}).MediaHostPolicy()
	if open {
		t.Error("a configured allow-list reported open=true")
	}
	if len(hosts) != 1 || hosts[0] != "cdn.example.com" {
		t.Errorf("hosts = %v, want [cdn.example.com]", hosts)
	}

	// Entries are normalised so an operator can paste a URL instead of a host.
	hosts, _ = (&Config{MediaHosts: "https://CDN.Example.com:8443/path"}).MediaHostPolicy()
	if len(hosts) != 1 || hosts[0] != "cdn.example.com" {
		t.Errorf("normalised hosts = %v, want [cdn.example.com]", hosts)
	}
}

// TestMediaHostAllowedIgnoresThePort pins that the policy is about hosts, not
// about URLs: the proxy asks it a host-only question and must not have to
// reconstruct a URL to get an answer.
func TestMediaHostAllowedIgnoresThePort(t *testing.T) {
	cfg := &Config{MediaHosts: "cdn.example.com"}
	if err := cfg.MediaHostAllowed("cdn.example.com"); err != nil {
		t.Errorf("MediaHostAllowed(cdn.example.com) = %v", err)
	}
	if err := cfg.MediaHostAllowed(""); err == nil {
		t.Error("MediaHostAllowed(\"\") = nil, want a rejection")
	}
	// A private address is refused regardless of the allow-list, so an operator
	// cannot accidentally (or maliciously) open the SSRF hole by naming it.
	wide := &Config{MediaHosts: "*"}
	if err := wide.MediaHostAllowed("127.0.0.1"); err == nil {
		t.Error("a wildcard allow-list let a loopback address through; the address check is not part of the allow-list")
	}
}

// ---------------------------------------------------------------------------
// Manifest host allow-list
// ---------------------------------------------------------------------------

// TestManifestHostExceptionMatchesBracketedIPv6 is the form-of-address half of the
// exception list.
//
// An IPv6 literal appears BRACKETED in a URL and BARE in url.Hostname(), and the two
// spellings reach ManifestHostException from opposite ends: the operator types the
// bracketed form (that is what a URL they copied looks like), and the fetch path
// passes the bare form. normaliseMediaHost deliberately keeps the brackets — it has to,
// to find a port after the "]". Compared raw, `[fe80::1]` in the list matches nothing
// ever, and the operator stares at a host they can see in the list while sync reports
// it is not there.
//
// Both directions are asserted because the fix could be written on one side only: the
// list entry stripped but the argument not, or vice versa, each leaves one spelling
// broken.
func TestManifestHostExceptionMatchesBracketedIPv6(t *testing.T) {
	for _, entry := range []string{"[::1]", "[::1]:11470", "::1"} {
		cfg := &Config{ManifestHosts: entry}
		// The bare form is what url.Hostname() returns for http://[::1]:11470/…
		if !cfg.ManifestHostException("::1") {
			t.Errorf("ManifestHostException(::1) = false with the entry %q; url.Hostname() returns the bare form", entry)
		}
		// The bracketed form is what an operator writes.
		if !cfg.ManifestHostException("[::1]") {
			t.Errorf("ManifestHostException([::1]) = false with the entry %q", entry)
		}
	}

	// And end to end: a bracketed IPv6 addon on a LAN address is fetchable when the
	// list names it, which is the operator's actual ask.
	cfg := &Config{ManifestHosts: "::1"}
	if err := cfg.ValidateManifestURL("http://[::1]:11470/manifest.json"); err != nil {
		t.Errorf("ValidateManifestURL of an allow-listed bracketed IPv6 host: %v", err)
	}
	// Exactness survives the bracket handling: a neighbouring address is still out.
	if cfg.ManifestHostException("[::2]") {
		t.Error("ManifestHostException([::2]) = true with the entry ::1; the list is exact hosts")
	}
}

// ---------------------------------------------------------------------------
// Content-Type allow-list
// ---------------------------------------------------------------------------

// TestIsMediaContentTypeAllowsOnlyMedia is the session-riding guard.
//
// The proxy answers on this application's own origin, so a reflected text/html
// is rendered by the browser as a first-party page. The HttpOnly session cookie
// cannot be read by script, but it is sent automatically on every same-origin
// request — which is precisely what a same-origin page needs. Everything outside
// the media set must therefore be replaced with octet-stream.
func TestIsMediaContentTypeAllowsOnlyMedia(t *testing.T) {
	allowed := []string{
		"video/mp4",
		"video/x-matroska",
		"VIDEO/WEBM",
		"video/mp4; codecs=\"avc1.4d401f\"", // parameters are not the identity
		"application/vnd.apple.mpegurl",
		"application/x-mpegurl", // the non-standard spelling CDNs actually send
		"application/dash+xml",
		"application/octet-stream",
	}
	for _, ct := range allowed {
		if !IsMediaContentType(ct) {
			t.Errorf("IsMediaContentType(%q) = false, want true", ct)
		}
	}

	refused := []string{
		"text/html",
		"text/html; charset=utf-8",
		"application/xhtml+xml",
		"image/svg+xml", // scriptable when navigated to directly
		"application/xml",
		"application/json",
		"text/plain",
		"application/javascript",
		"",
		"   ",
	}
	for _, ct := range refused {
		if IsMediaContentType(ct) {
			t.Errorf("IsMediaContentType(%q) = true, want false: the browser may render this", ct)
		}
	}
}

// TestValidateCatchesTheProxySettingsWhereZeroMeansUnlimited is a regression
// test for a footgun with the opposite sign to every other one in this file.
//
// The other settings here treat a non-positive value as "off". net/http does
// not: Transport.MaxIdleConns documented as "no limit is set" and
// IdleConnTimeout as no timeout at all. So an operator writing 0 to switch a
// bound off gets the exact opposite -- idle sockets to the upstream, unbounded
// and never expiring.
//
// The fixtures that build a "sane" Config also had this shape until Validate
// started checking, which is how the gap survived: every test was passing a
// configuration that would have been rejected by the very rules it was testing.
func TestValidateCatchesTheProxySettingsWhereZeroMeansUnlimited(t *testing.T) {
	base := func() *Config {
		return &Config{
			JWTSecret:                 strongTestSecret,
			TMDBAPIKey:                "test-tmdb-key",
			Kratos:                    loadKratosConfig(),
			ProxyChunkSize:            1024,
			ProxyMaxConns:             10,
			ProxyIdleTimeout:          90 * time.Second,
			ProxyRetryCount:           3,
			ProxyMaxConcurrentStreams: 1,
			RateLimitSearchPerMinute:  1,
			RateLimitStreamPerMinute:  1,
		}
	}
	if err := base().Validate(); err != nil {
		t.Fatalf("the baseline configuration is rejected: %v", err)
	}

	cases := map[string]func(*Config){
		// Zero here is "unlimited", not "off".
		"PROXY_MAX_CONNS=0":            func(c *Config) { c.ProxyMaxConns = 0 },
		"PROXY_MAX_CONNS=-1":           func(c *Config) { c.ProxyMaxConns = -1 },
		"PROXY_IDLE_TIMEOUT_SECONDS=0": func(c *Config) { c.ProxyIdleTimeout = 0 },
		// Zero here genuinely means "do not retry", and is allowed.
		"PROXY_RETRY_COUNT=0":    func(c *Config) { c.ProxyRetryCount = 0 },
		"PROXY_RETRY_DELAY_MS=0": func(c *Config) { c.ProxyRetryDelay = 0 },
	}
	for name, mutate := range cases {
		cfg := base()
		mutate(cfg)
		wantErr := strings.Contains(name, "MAX_CONNS") || strings.Contains(name, "IDLE_TIMEOUT")
		err := cfg.Validate()
		if wantErr && err == nil {
			t.Errorf("%s: Validate() = nil, want a startup error: net/http reads this zero as unlimited", name)
		}
		if !wantErr && err != nil {
			t.Errorf("%s: Validate() = %v, want nil: zero here is a valid meaning", name, err)
		}
	}

	// Negative is meaningless for both of the "zero is a value" settings.
	for name, mutate := range map[string]func(*Config){
		"PROXY_RETRY_COUNT=-1":    func(c *Config) { c.ProxyRetryCount = -1 },
		"PROXY_RETRY_DELAY_MS=-1": func(c *Config) { c.ProxyRetryDelay = -time.Second },
	} {
		cfg := base()
		mutate(cfg)
		if err := cfg.Validate(); err == nil {
			t.Errorf("%s: Validate() = nil, want a startup error", name)
		}
	}
}
