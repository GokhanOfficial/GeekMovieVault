// Package config provides centralized configuration management.
// All settings are read from environment variables with sensible defaults.
package config

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// Config holds all application configuration.
type Config struct {
	TraktClientID, TraktClientSecret string
	SimklClientID, SimklClientSecret string
	OIDC                             OIDCConfig

	// Server
	Port    int
	DataDir string
	DBPath  string

	// JWT
	JWTSecret string
	// The signing algorithm is deliberately NOT configurable. It used to be a
	// JWTAlgorithm field, hardcoded to "HS256" and read by nothing:
	// auth.CreateToken/CreateStreamToken/CreatePreAuthToken name
	// jwt.SigningMethodHS256 directly and auth.ParseToken accepts any HMAC
	// method. An operator who read that field in a config dump and set
	// JWT_ALGORITHM=HS512 therefore got neither HS512 nor an error — the exact
	// same silent no-op as leaving it alone, which is the worse of the two because
	// it reads as if it had been applied. The algorithm now lives in one place
	// (internal/auth) and cannot be configured away from itself.
	JWTExpiryDays int

	// CORS
	CORSOrigins string

	// Cookie hardening
	CookieSecure bool // send the session cookie only over TLS

	// Performance tuning
	AuthUserCacheTTL          time.Duration
	RequestTimingLogThreshold time.Duration

	// Rate limiting (requests per minute, per bucket)
	RateLimitLoginPerMinute   int
	RateLimitSearchPerMinute  int
	RateLimitStreamPerMinute  int
	RateLimitBurst            int
	RateLimitBucketTTLMinutes int
	// TrustProxy allows X-Forwarded-For to be used as the rate-limit key.
	// Only enable when the app really is behind a reverse proxy that sets it.
	TrustProxy bool

	// MediaHosts is the allow-list of hosts a resolved provider URL may point at,
	// comma separated. See MediaHostPolicy for what an empty value means.
	//
	// It protects the PROVIDER CDN hosts now, not a signed panel link: the stream
	// URLs come from third-party scrapers, so an allow-list is what stops a hostile
	// "link" value from sending the proxy (and any replayed Referer/User-Agent) at a
	// host the operator did not choose. Empty is deliberately permissive so an
	// existing deployment keeps playing.
	MediaHosts string

	// ManifestHosts is the allow-list of hosts a MANIFEST or provider-bundle URL
	// may point at, comma separated, exact hosts only (no "*.", no CIDR).
	//
	// It is a second list rather than a reuse of MediaHosts because the two
	// answer different questions and must not be able to open each other's doors.
	// The media list is about where a resolved stream may be fetched from; this
	// one is about where a manifest may be read from, and it is the only way to
	// read one over plain http.
	//
	// The case it exists for is the single most common way this feature is run:
	// an operator's own Stremio addon on the LAN
	// (http://192.168.1.10:11470/manifest.json) or a copy of a provider bundle
	// manifest served from a local static directory. MediaHostAllowed refuses
	// both outright — the address is RFC1918, and the scheme is not https — and
	// it must keep refusing them for MEDIA: a manifest host is code the sidecar
	// will execute and a catalogue endpoint, never a video CDN, so allowing it
	// here grants nothing over the media path.
	//
	// Empty means "no exception": every manifest host must then satisfy the media
	// host policy unchanged. See ValidateManifestURL for the check itself.
	ManifestHosts string

	// --- TMDB (catalogue) ---

	// TMDBReadToken is TMDB's v4 read JWT. It is sent as
	// `Authorization: Bearer ...` and is the preferred credential: it never
	// enters a URL, so it cannot leak through an access log in front of TMDB or
	// through an error message that quotes the request.
	TMDBReadToken string
	// TMDBAPIKey is TMDB's v3 key, sent as `?api_key=...`. It exists because
	// many deployments only ever received the v3 string. Because it rides the
	// query string it is inherently more exposed than the bearer token, which
	// is why the bearer wins whenever both are set (see catalog.NewClient).
	TMDBAPIKey string

	// TheIntroDBAPIKey optionally authenticates playback segment lookups.
	TheIntroDBAPIKey string

	// --- Provider sidecar (stream resolution) ---
	//
	// These describe the Node service that runs the provider bundles.
	// Nothing in this task reads them; the provider client task and the /sources
	// route do. They are declared here, and defaulted here, so that both sides of
	// that contract agree on one number instead of each hard-coding its own.

	// ProviderBaseURL is where the sidecar listens. Compose starts it as the
	// `provider` service and never publishes its port, so this is a service name,
	// not a public address.
	ProviderBaseURL string
	// ProviderTimeout is the per-provider deadline the sidecar applies.
	//
	// The brief's first number was 8s, and it is measurably wrong: on the machine
	// this stack was built against, every provider in the eleven-provider movie
	// pool was still working when an 8s deadline fired, so a full fan-out
	// returned zero candidates. At 20s the pool produced 6 candidates from 5
	// providers in 17 s. The sidecar's own default is 20s (sidecar/CONTRACT.md);
	// this field exists so the Go side reports the same number rather than a
	// second, stale one.
	ProviderTimeout time.Duration
	// ProviderTotalBudget caps one whole /sources fan-out. Measured series-episode
	// resolution ranges 8-43 s, so this is a cut-off, not an expectation: the
	// answer carries whatever has arrived. It must stay above ProviderTimeout or
	// no provider would ever be given its full deadline.
	ProviderTotalBudget time.Duration
	// ProviderStreamBudget caps one /sources/stream run, which is the route the
	// detail page holds open while it fills rows in.
	//
	// It is longer than ProviderTotalBudget on purpose and it has to be its own
	// number, not a multiple: the streaming route does NOT stop early (see
	// sidecar/src/fanout-stream.js), so a 120 s budget is what lets the last
	// provider in a 40-provider pool be given its full ProviderTimeout. Reusing the
	// 25 s fan-out budget here would cut the stream at the point the JSON route
	// stops, and every row that had not answered would vanish instead of arriving.
	ProviderStreamBudget time.Duration

	// Proxy / streaming
	ProxyChunkSize            int           // buffer size for streaming (bytes)
	ProxyMaxConns             int           // max pooled idle upstream connections
	ProxyMaxConcurrentStreams int           // hard cap on in-flight proxy streams (semaphore)
	ProxyIdleTimeout          time.Duration // idle connection timeout
	ProxyRetryCount           int           // number of retry attempts
	ProxyRetryDelay           time.Duration // base delay between retries
}

// Load reads configuration from environment variables.
func Load() *Config {
	cfg := &Config{
		OIDC: OIDCConfig{
			Issuer:       envStr("OIDC_ISSUER", ""),
			ClientID:     envStr("OIDC_CLIENT_ID", ""),
			ClientSecret: envStr("OIDC_CLIENT_SECRET", ""),
			RedirectURI:  envStr("OIDC_REDIRECT_URI", ""),
			AdminEmails:  envStr("ADMIN_EMAILS", ""),
			AdminSubs:    envStr("ADMIN_SUBS", ""),
		},
		Port:    envInt("PORT", 8080),
		DataDir: envStr("DATA_DIR", "./data"),

		JWTSecret:     envStr("JWT_SECRET", "change-me-in-production"),
		JWTExpiryDays: envInt("JWT_EXPIRY_DAYS", 14),

		CORSOrigins: envStr("CORS_ORIGINS", ""),

		AuthUserCacheTTL:          time.Duration(envInt("AUTH_USER_CACHE_TTL_SECONDS", 60)) * time.Second,
		RequestTimingLogThreshold: time.Duration(envInt("REQUEST_TIMING_LOG_THRESHOLD_MS", 500)) * time.Millisecond,

		RateLimitLoginPerMinute:   envInt("RATE_LIMIT_LOGIN_PER_MINUTE", 5),
		RateLimitSearchPerMinute:  envInt("RATE_LIMIT_SEARCH_PER_MINUTE", 60),
		RateLimitStreamPerMinute:  envInt("RATE_LIMIT_STREAM_PER_MINUTE", 240),
		RateLimitBurst:            envInt("RATE_LIMIT_BURST", 10),
		RateLimitBucketTTLMinutes: envInt("RATE_LIMIT_BUCKET_TTL_MINUTES", 10),
		TrustProxy:                envBool("TRUST_PROXY", false),

		// At least one of these must be set; see TMDBConfigured and Validate.
		TraktClientID:     strings.TrimSpace(envStr("TRAKT_CLIENT_ID", "")),
		TraktClientSecret: strings.TrimSpace(envStr("TRAKT_CLIENT_SECRET", "")),
		SimklClientID:     strings.TrimSpace(envStr("SIMKL_CLIENT_ID", "")),
		SimklClientSecret: strings.TrimSpace(envStr("SIMKL_CLIENT_SECRET", "")),
		TMDBReadToken:     envStr("TMDB_READ_TOKEN", ""),
		TMDBAPIKey:        envStr("TMDB_API_KEY", ""),

		TheIntroDBAPIKey: envStr("THEINTRODB_API_KEY", ""),

		ProviderBaseURL: envStr("PROVIDER_BASE_URL", "http://provider:8090"),
		// 20s, not the 8s first written down: eight seconds expired while every
		// provider in the measured movie pool was still working, and returned no
		// candidates at all. See the ProviderTimeout field comment and
		// sidecar/CONTRACT.md, which carries the same measurement.
		ProviderTimeout:     time.Duration(envInt("PROVIDER_TIMEOUT_SECONDS", 20)) * time.Second,
		ProviderTotalBudget: time.Duration(envInt("PROVIDER_TOTAL_BUDGET_SECONDS", 25)) * time.Second,
		// 120 s, matching the sidecar's PROVIDER_STREAM_BUDGET_SECONDS. Both read
		// the same default so the two ends of the stream report the same number in
		// `ready.budget_ms` and in nginx's 180 s read timeout.
		ProviderStreamBudget: time.Duration(envInt("PROVIDER_STREAM_BUDGET_SECONDS", 120)) * time.Second,
		MediaHosts:           envStr("MEDIA_HOSTS", ""),
		ManifestHosts:        envStr("MANIFEST_HOST_ALLOWLIST", ""),

		ProxyChunkSize:   envInt("PROXY_CHUNK_SIZE", 256*1024),
		ProxyMaxConns:    envInt("PROXY_MAX_CONNS", 500),
		ProxyIdleTimeout: time.Duration(envInt("PROXY_IDLE_TIMEOUT_SECONDS", 90)) * time.Second,
		ProxyRetryCount:  envInt("PROXY_RETRY_COUNT", 3),
		ProxyRetryDelay:  time.Duration(envInt("PROXY_RETRY_DELAY_MS", 1000)) * time.Millisecond,
	}

	// Resolve DB path from DATA_DIR or DATABASE_URL
	cfg.DBPath = cfg.DataDir + "/geekmovie.db"
	if dbURL := envStr("DATABASE_URL", ""); dbURL != "" {
		if path := strings.TrimPrefix(dbURL, "sqlite:///"); path != dbURL {
			cfg.DBPath = path
		}
	}

	// Hard cap on in-flight proxy streams. Without a real bound, every client can
	// open an unbounded number of upstream connections: PROXY_MAX_CONNS only sizes
	// the *idle* connection pool, it never rejects anything. Each in-flight stream
	// also holds a PROXY_CHUNK_SIZE buffer, so a few hundred anonymous 4K streams
	// is enough to drive the container into swap/OOM and take the service down.
	cfg.ProxyMaxConcurrentStreams = envInt("PROXY_MAX_CONCURRENT_STREAMS", 64)
	if cfg.ProxyMaxConcurrentStreams < 1 {
		cfg.ProxyMaxConcurrentStreams = 1
	}

	// Session cookie hardening: default to non-secure so plain-HTTP LAN/localhost
	// deployments keep working, but auto-upgrade to Secure whenever the operator
	// explicitly restricted CORS to https origins (that combination only makes
	// sense behind TLS). COOKIE_SECURE=true forces it on unconditionally.
	cfg.CookieSecure = envBool("COOKIE_SECURE", false) || corsOriginsAreHTTPS(cfg.CORSOrigins)

	return cfg
}

// corsOriginsAreHTTPS reports whether CORS_ORIGINS was explicitly configured with
// only https:// origins, which is a reliable signal that the deployment sits
// behind a TLS-terminating proxy.
func corsOriginsAreHTTPS(raw string) bool {
	if strings.TrimSpace(raw) == "" {
		return false
	}
	found := false
	for _, o := range strings.Split(raw, ",") {
		o = strings.ToLower(strings.TrimSpace(o))
		if o == "" {
			continue
		}
		found = true
		if !strings.HasPrefix(o, "https://") {
			return false
		}
	}
	return found
}

// ParseCORSOrigins returns the list of allowed origins, normalised.
//
// An empty CORS_ORIGINS does NOT mean "allow everything". This app is normally
// served by nginx, which serves the SPA and proxies /api/ on the same origin, so
// cross-origin access is never needed. Returning "*" for an empty setting forced
// credentials off — browsers reject "Access-Control-Allow-Origin: *" alongside
// "Access-Control-Allow-Credentials: true" — which broke cookie login on a
// perfectly ordinary deployment. An empty result now means "same-origin only";
// the router reflects the request's own host.
func (c *Config) ParseCORSOrigins() []string {
	var origins []string
	for _, o := range strings.Split(c.CORSOrigins, ",") {
		o = strings.TrimSpace(o)
		if o == "" {
			continue
		}
		if o == "*" {
			return []string{"*"}
		}
		// go-chi/cors lower-cases the configured value and compares it byte for
		// byte with the request's Origin header, so an entry without a scheme can
		// never match. Skip it rather than emit a header no browser will accept.
		if !strings.Contains(o, "://") {
			continue
		}
		origins = append(origins, o)
	}
	return origins
}

// SameOriginOnly reports whether no usable cross-origin allow-list is set.
func (c *Config) SameOriginOnly() bool {
	return len(c.ParseCORSOrigins()) == 0
}

// ValidateCORSOrigins reports malformed CORS_ORIGINS entries. A value that can
// never match a real Origin header produces a login failure with no server-side
// signal at all, so it is worth failing at boot instead.
func (c *Config) ValidateCORSOrigins() error {
	raw := strings.TrimSpace(c.CORSOrigins)
	if raw == "" {
		return nil
	}
	for _, o := range strings.Split(raw, ",") {
		o = strings.TrimSpace(o)
		if o == "" || o == "*" {
			continue
		}
		if !strings.Contains(o, "://") {
			return fmt.Errorf(
				"CORS_ORIGINS entry %q has no scheme; write the full origin including https:// (e.g. https://example.com)",
				o,
			)
		}
		if _, err := url.Parse(o); err != nil {
			return fmt.Errorf("CORS_ORIGINS entry %q is not a valid URL: %w", o, err)
		}
	}
	return nil
}

// CORSAllowsCredentials reports whether credentialed cross-origin requests may be
// allowed. A wildcard origin combined with AllowCredentials is rejected by
// browsers, and if a permissive CORS middleware ever did honour it, any website
// could drive the session cookie of a logged-in visitor. Callers must use this
// instead of hardcoding true.
func (c *Config) CORSAllowsCredentials() bool {
	for _, o := range c.ParseCORSOrigins() {
		if o == "*" {
			return false
		}
	}
	return true
}

// --- validation ---

// minJWTSecretLength is the shortest HS256 secret we accept. HMAC-SHA256 keys
// shorter than the 32-byte hash output add no entropy while looking secure, and
// a short secret is brute-forceable offline once a single token leaks.
const minJWTSecretLength = 32

// placeholderJWTSecrets are the example values that ship, or once shipped, in
// docker-compose.yml, .env.example and the README, plus the usual tutorial ones.
// They are public knowledge, so an instance that boots with one of them lets
// anybody mint a valid session token for any account — including an admin — and
// take over the whole vault.
//
// The last entry came from the v1.0 .env.example. It is 37 characters, so the
// length floor never caught it, and every .env copied from that release still
// carries it.
var placeholderJWTSecrets = []string{
	"change-me-in-production",
	"change-me",
	"changeme-in-production",
	"jwt-secret",
	"secret",
	"your-secret-key",
	"your-secret",
	"please-change-me",
	"your-super-secret-jwt-key-change-this",
}

// templateWords is the vocabulary example secrets are built from, longest first
// so that removing a short word never splits a longer one. Nothing shorter than
// three letters: those turn up inside ordinary words and random secrets alike.
var templateWords = []string{
	"production", "characters", "changeme", "password", "replace", "example",
	"default", "minimum", "random", "change", "please", "secret", "string",
	"super", "token", "least", "value", "your", "this", "here", "with", "long",
	"key", "jwt", "256", "bit",
}

const (
	// minUniqueJWTSecretRunes is what must remain of a secret once the template
	// vocabulary is taken out.
	minUniqueJWTSecretRunes = 16
	// minDistinctJWTSecretRunes is far below anything a generator produces: 32
	// random hex digits use six or more of the sixteen in all but a negligible
	// share of cases.
	minDistinctJWTSecretRunes = 6
)

// normalizeSecret folds case and drops separators and quotes, so that
// "Change_Me" and a value quoted in .env are the same placeholder.
func normalizeSecret(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, s)
}

// weakJWTSecretReason says why a long-enough secret is still guessable, or "".
// It never includes the value: unlike a known placeholder it may be private.
func weakJWTSecretReason(secret string) string {
	runes := []rune(strings.ToLower(secret))
	distinct := make(map[rune]struct{})
	for _, r := range runes {
		distinct[r] = struct{}{}
	}
	if len(distinct) < minDistinctJWTSecretRunes {
		return "is made of only a few different characters"
	}
	// One block repeated to reach the length floor is only as strong as the block.
	for period := 1; period <= len(runes)/2; period++ {
		if slices.Equal(runes[period:], runes[:len(runes)-period]) {
			return "repeats one short pattern"
		}
	}
	// "abcdef…", "0123456789…" and their reverses.
	steps := 0
	for i := 1; i < len(runes); i++ {
		if d := runes[i] - runes[i-1]; d >= -1 && d <= 1 {
			steps++
		}
	}
	if steps*4 > (len(runes)-1)*3 {
		return "is a character sequence"
	}
	rest := normalizeSecret(secret)
	for _, word := range templateWords {
		rest = strings.ReplaceAll(rest, word, "")
	}
	// Judged only when words were removed, so that a secret built mostly from
	// punctuation is not mistaken for a template.
	if rest != normalizeSecret(secret) && len([]rune(rest)) < minUniqueJWTSecretRunes {
		return "looks like an example placeholder"
	}
	return ""
}

// ErrInsecureJWTSecret is returned by Validate when JWT_SECRET is a known
// placeholder, too short to be cryptographically meaningful, or guessable.
var ErrInsecureJWTSecret = errors.New("insecure JWT_SECRET")

// Validate returns an error when the configuration is unsafe to run with. The
// server calls it before opening the database so that a weak signing key is a
// loud startup failure rather than a silent, total authentication bypass.
func (c *Config) Validate() error {
	if strings.TrimSpace(c.TraktClientSecret) != "" && strings.TrimSpace(c.TraktClientID) == "" {
		return errors.New("TRAKT_CLIENT_SECRET requires TRAKT_CLIENT_ID")
	}
	if (strings.TrimSpace(c.SimklClientID) == "") != (strings.TrimSpace(c.SimklClientSecret) == "") {
		return errors.New("SIMKL_CLIENT_ID and SIMKL_CLIENT_SECRET must be set together")
	}
	if err := c.ValidateJWTSecret(); err != nil {
		return err
	}
	// A scheme-less CORS_ORIGINS entry matches no real Origin header, so the
	// browser refuses the session cookie and login fails with nothing in the
	// server log to explain it. Fail at boot instead.
	if err := c.ValidateCORSOrigins(); err != nil {
		return err
	}
	// A vault with no catalogue credential is not a degraded vault, it is a broken
	// one: every list renders empty and every detail 404s, which reads as a broken
	// app rather than a missing setting. Fail at boot and name both variables, so
	// the operator does not have to read the TMDB docs to find out what to set.
	if err := c.ValidateTMDB(); err != nil {
		return err
	}
	if c.ProxyChunkSize < 1024 {
		return fmt.Errorf("PROXY_CHUNK_SIZE must be at least 1024 bytes, got %d", c.ProxyChunkSize)
	}
	if c.ProxyMaxConcurrentStreams < 1 {
		return fmt.Errorf("PROXY_MAX_CONCURRENT_STREAMS must be at least 1, got %d", c.ProxyMaxConcurrentStreams)
	}
	// These three read differently from the one above, because net/http reads a
	// zero as *unlimited* rather than as off:
	//
	//   Transport.MaxIdleConns 0  -> "no limit is set"  -> idle sockets accumulate
	//   Transport.IdleConnTimeout 0 -> no timeout at all -> they never expire
	//
	// So an operator writing 0 to "switch this off" gets the opposite of what
	// they asked for: sockets to the upstream held open indefinitely, bounded by
	// nothing. The name says "max", so the floor is 1, not 0.
	if c.ProxyMaxConns < 1 {
		return fmt.Errorf("PROXY_MAX_CONNS must be at least 1 (0 means unlimited in net/http, not off), got %d", c.ProxyMaxConns)
	}
	if c.ProxyIdleTimeout <= 0 {
		return fmt.Errorf("PROXY_IDLE_TIMEOUT_SECONDS must be at least 1 (0 means no idle timeout in net/http, not off), got %d", int(c.ProxyIdleTimeout.Seconds()))
	}
	// Zero here is meaningful and harmless -- it is "do not retry" -- so it is
	// allowed. Negative is not: the retry loop is `attempt <= count`, so a
	// negative count never runs and the error it reports names zero attempts
	// with a nil cause.
	if c.ProxyRetryCount < 0 {
		return fmt.Errorf("PROXY_RETRY_COUNT must be zero or more, got %d", c.ProxyRetryCount)
	}
	if c.ProxyRetryDelay < 0 {
		return fmt.Errorf("PROXY_RETRY_DELAY_MS must be zero or more, got %d", int(c.ProxyRetryDelay.Milliseconds()))
	}
	// A non-positive rate limit is not "off", and it is not "everything is
	// rejected" either. NewRateLimit floors it at 1, so the limit keeps working
	// at a rate the operator did not ask for and believes they disabled. Catch it
	// at boot so the number in .env is the number in force.
	//
	// (An earlier version of this comment claimed a non-positive Limit rejects
	// every request at once, which is what rate.Limiter would do — but that is
	// not the path taken here, and the reasoning was describing a failure mode
	// the code does not have.)
	for _, kv := range []struct {
		name  string
		value int
	}{
		{"RATE_LIMIT_LOGIN_PER_MINUTE", c.RateLimitLoginPerMinute},
		{"RATE_LIMIT_SEARCH_PER_MINUTE", c.RateLimitSearchPerMinute},
		{"RATE_LIMIT_STREAM_PER_MINUTE", c.RateLimitStreamPerMinute},
	} {
		if kv.value < 1 {
			return fmt.Errorf("%s must be at least 1, got %d", kv.name, kv.value)
		}
	}
	return nil
}

// TMDBConfigured reports whether at least one TMDB credential is present.
//
// The two forms are alternatives, not a pair: the v4 bearer token in a header,
// or the v3 key in the query string. Nothing in this codebase needs both, and
// setting both is normal (an operator who has the v4 token usually leaves the
// v3 key in place while migrating).
func (c *Config) TMDBConfigured() bool {
	return strings.TrimSpace(c.TMDBReadToken) != "" || strings.TrimSpace(c.TMDBAPIKey) != ""
}

// ErrMissingTMDB is returned by ValidateTMDB when neither credential is set.
var ErrMissingTMDB = errors.New("missing TMDB credential")

// ValidateTMDB refuses a configuration with no catalogue credential.
//
// Why this is fatal and not a warning: every catalogue route would still answer
// 200 with an empty body. Home renders no shelves, browse renders no results,
// search finds nothing, and every detail page 404s — with no server-side error
// anywhere, because "TMDB rejected us" and "TMDB gave us nothing" look
// identical from inside. An operator debugging that has no signal to follow,
// and a user sees an app that loads and does nothing, which reads as broken
// much more convincingly than an app that refuses to start and says why.
//
// This is the same shape as ValidateJWTSecret: a missing secret that makes the
// service useless has to be a loud startup failure.
//
// The error names the two variables and never echoes their values: one is a
// credential, and the other is a credential that happens to be empty, so there
// is nothing useful to print either way.
//
// NOTE (task 3): this is deliberately NOT called from Validate() yet, and
// therefore not enforced by cmd/server's existing boot check. Validate() is
// what cmd/server runs, so calling it here would be the boot check — which this
// task's brief explicitly leaves to the task that swaps the handler, and which
// would also fail the existing cmd/server fixture that builds a valid
// configuration without TMDB lines. That task adds the call.
func (c *Config) ValidateTMDB() error {
	if c.TMDBConfigured() {
		return nil
	}
	return fmt.Errorf("%w: set TMDB_READ_TOKEN (v4 bearer, preferred) or TMDB_API_KEY (v3); "+
		"a vault with no catalogue answers 200 to everything and shows nothing, which reads as a broken app", ErrMissingTMDB)
}

// jwtSecretRemedy closes every ValidateJWTSecret error. The sign-out note is
// there because it is the first thing an operator has to weigh: sessions and
// shared player links are signed with the key and nothing stored is.
const jwtSecretRemedy = "generate one with `openssl rand -base64 48`, set it as JWT_SECRET in .env and restart " +
	"(everyone signs in again; no data is lost)"

// ValidateJWTSecret checks the signing key used for session and pre-auth tokens.
func (c *Config) ValidateJWTSecret() error {
	secret := strings.TrimSpace(c.JWTSecret)
	if secret == "" {
		return fmt.Errorf("%w: JWT_SECRET is empty; %s", ErrInsecureJWTSecret, jwtSecretRemedy)
	}
	normalized := normalizeSecret(secret)
	for _, placeholder := range placeholderJWTSecrets {
		if normalized == normalizeSecret(placeholder) {
			// The published spelling, not the operator's own: it is the one value
			// that is certainly safe to write to a log.
			return fmt.Errorf("%w: JWT_SECRET is still the example placeholder %q; %s",
				ErrInsecureJWTSecret, placeholder, jwtSecretRemedy)
		}
	}
	if len(secret) < minJWTSecretLength {
		return fmt.Errorf("%w: JWT_SECRET is %d characters, need at least %d; %s",
			ErrInsecureJWTSecret, len(secret), minJWTSecretLength, jwtSecretRemedy)
	}
	if reason := weakJWTSecretReason(secret); reason != "" {
		return fmt.Errorf("%w: JWT_SECRET %s; %s", ErrInsecureJWTSecret, reason, jwtSecretRemedy)
	}
	return nil
}

// --- helpers ---

func envStr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func envInt(key string, def int) int {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return def
}

func envBool(key string, def bool) bool {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return def
	}
	switch strings.ToLower(v) {
	case "1", "true", "yes", "y", "on":
		return true
	case "0", "false", "no", "n", "off":
		return false
	}
	return def
}
