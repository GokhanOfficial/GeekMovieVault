package config

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
	"time"
)

// strongTestSecret passes ValidateJWTSecret at any prefix of 32 or more.
const strongTestSecret = "q7Zt2mXw9RbKc4VfYh8LsNd3JgPa6TeUoC1iSxBy"

// TestValidateJWTSecretRejectsPublicPlaceholders is the loud-startup-failure
// guard.
//
// The example values ship in docker-compose.yml, .env and the README, so they
// are public knowledge. An instance that boots with one of them lets anybody
// mint a valid session token for any account — including an admin — which is a
// complete authentication bypass, not a weakness. The failure has to happen at
// boot, before the first request is served.
func TestValidateJWTSecretRejectsPublicPlaceholders(t *testing.T) {
	// These are published values, so naming the offender in the message is
	// correct and useful — the operator has to know which value to replace.
	for _, secret := range []string{
		"change-me-in-production", // the shipped default
		"changeme",
		"change-me",
		"changeme-in-production",
		"secret",
		"jwt-secret",
		"your-secret-key",
		"your-secret",
		"please-change-me",
		// Shipped in the v1.0 .env.example; long enough to pass the length floor.
		"your-super-secret-jwt-key-change-this",
	} {
		cfg := &Config{JWTSecret: secret}
		err := cfg.ValidateJWTSecret()
		if err == nil {
			t.Errorf("ValidateJWTSecret(%q) = nil, want a rejection", secret)
			continue
		}
		if !errors.Is(err, ErrInsecureJWTSecret) {
			t.Errorf("ValidateJWTSecret(%q) = %v, want ErrInsecureJWTSecret", secret, err)
		}
		if !strings.Contains(err.Error(), "placeholder") {
			t.Errorf("ValidateJWTSecret(%q) = %q, want a message that says it is still the example value", secret, err)
		}
	}
}

// TestValidateJWTSecretRejectsEmptyAndShortWithoutEchoingThem is the one case
// where the message must not repeat the value: a real (if weak) secret would end
// up in the startup log in cleartext, turning a warning into a second leak.
func TestValidateJWTSecretRejectsEmptyAndShortWithoutEchoingThem(t *testing.T) {
	for _, secret := range []string{"", "   ", "k", strings.Repeat("k", 31)} {
		err := (&Config{JWTSecret: secret}).ValidateJWTSecret()
		if err == nil {
			t.Errorf("ValidateJWTSecret(%q) = nil, want a rejection", secret)
			continue
		}
		if !errors.Is(err, ErrInsecureJWTSecret) {
			t.Errorf("ValidateJWTSecret(%q) = %v, want ErrInsecureJWTSecret", secret, err)
		}
		if trimmed := strings.TrimSpace(secret); trimmed != "" && strings.Contains(err.Error(), trimmed) {
			t.Errorf("ValidateJWTSecret echoed the secret in %q", err)
		}
	}
	if err := (&Config{JWTSecret: strongTestSecret[:minJWTSecretLength]}).ValidateJWTSecret(); err != nil {
		t.Errorf("a %d byte secret was rejected: %v", minJWTSecretLength, err)
	}
}

// TestValidateJWTSecretIgnoresCaseAndPaddingForPlaceholders stops a trivial
// case change from bypassing the placeholder list.
func TestValidateJWTSecretIgnoresCaseAndPaddingForPlaceholders(t *testing.T) {
	for _, secret := range []string{
		"CHANGE-ME-IN-PRODUCTION", "Change-Me-In-Production", "  changeme  ",
		"Your_Super_Secret_JWT_Key_Change_This", `"your-super-secret-jwt-key-change-this"`,
	} {
		if err := (&Config{JWTSecret: secret}).ValidateJWTSecret(); err == nil {
			t.Errorf("ValidateJWTSecret(%q) = nil; the placeholder list is matched case/whitespace insensitively", secret)
		}
	}
}

// TestValidateJWTSecretRejectsGuessableSecretsOverTheLengthFloor covers what
// length alone lets through: values an attacker tries first.
func TestValidateJWTSecretRejectsGuessableSecretsOverTheLengthFloor(t *testing.T) {
	for _, secret := range []string{
		strings.Repeat("k", 40),
		strings.Repeat("ab", 20),
		strings.Repeat(" ", 10) + "short" + strings.Repeat(" ", 30), // padding is not entropy
		"passwordpasswordpasswordpassword",
		"0123456789abcdef0123456789abcdef",
		"12345678901234567890123456789012",
		"abcdefghijklmnopqrstuvwxyz0123456789",
		"zyxwvutsrqponmlkjihgfedcba9876543210",
		"my-super-secret-jwt-key-change-in-production",
		"your-256-bit-secret-key-please-change-me",
		"replace-this-with-a-long-random-string-value",
	} {
		err := (&Config{JWTSecret: secret}).ValidateJWTSecret()
		if !errors.Is(err, ErrInsecureJWTSecret) {
			t.Errorf("ValidateJWTSecret(%q) = %v, want ErrInsecureJWTSecret", secret, err)
			continue
		}
		// A guessable secret is still the operator's own, unlike a published one.
		if strings.Contains(err.Error(), strings.TrimSpace(secret)) {
			t.Errorf("ValidateJWTSecret echoed the secret in %q", err)
		}
	}
}

// TestValidateJWTSecretErrorsSayHowToFixIt: the process exits on this error, so
// the message is all the operator has to work with.
func TestValidateJWTSecretErrorsSayHowToFixIt(t *testing.T) {
	for _, secret := range []string{
		"", "short", "your-super-secret-jwt-key-change-this", strings.Repeat("k", 40),
	} {
		err := (&Config{JWTSecret: secret}).ValidateJWTSecret()
		if err == nil || !strings.Contains(err.Error(), "JWT_SECRET") ||
			!strings.Contains(err.Error(), "openssl rand -base64 48") {
			t.Errorf("ValidateJWTSecret(%q) = %v, want the variable and a command that fixes it", secret, err)
		}
	}
}

// TestValidateJWTSecretNeverRejectsAGeneratedSecret: the guessability rules are
// heuristics, and one that refuses a real key takes a healthy vault down.
func TestValidateJWTSecretNeverRejectsAGeneratedSecret(t *testing.T) {
	raw := make([]byte, 48)
	for i := 0; i < 200; i++ {
		if _, err := rand.Read(raw); err != nil {
			t.Fatal(err)
		}
		for _, secret := range []string{
			base64.StdEncoding.EncodeToString(raw),      // openssl rand -base64 48
			base64.StdEncoding.EncodeToString(raw[:24]), // openssl rand -base64 24
			hex.EncodeToString(raw[:16]),                // openssl rand -hex 16, the shortest accepted
		} {
			if err := (&Config{JWTSecret: secret}).ValidateJWTSecret(); err != nil {
				t.Fatalf("a generated secret was rejected: %q: %v", secret, err)
			}
		}
	}
	// Words around real randomness do not make it weak.
	if err := (&Config{JWTSecret: "my-jwt-secret-key-" + hex.EncodeToString(raw[:16])}).ValidateJWTSecret(); err != nil {
		t.Errorf("a random secret with a readable prefix was rejected: %v", err)
	}
}

// TestCORSAllowsCredentialsRefusesWildcard is the CSRF-via-CORS guard.
//
// The session is a cookie. If any website on the internet may send
// credentialed cross-origin calls, it can drive an authenticated visitor's
// session (add favourites, read the account, stream) from their browser. A
// wildcard origin must therefore never be combined with credentials, and
// clients must use this helper instead of hardcoding true.
func TestCORSAllowsCredentialsRefusesWildcard(t *testing.T) {
	// An explicit "*" disables credentials: browsers reject
	// "Access-Control-Allow-Origin: *" together with
	// "Access-Control-Allow-Credentials: true", and honouring it would let any
	// site drive a logged-in visitor's session.
	wildcards := []*Config{
		{CORSOrigins: "*"},
		{CORSOrigins: "*,https://x.test"}, // a wildcard anywhere disables it
	}
	for _, cfg := range wildcards {
		if cfg.CORSAllowsCredentials() {
			t.Errorf("CORSAllowsCredentials() = true for CORSOrigins=%q", cfg.CORSOrigins)
		}
	}

	// An unset CORS_ORIGINS must NOT resolve to a wildcard. nginx serves the SPA
	// and proxies /api/ on the same host, so the deployment needs no
	// cross-origin allow-list at all, and a wildcard there silently killed the
	// session cookie on a default install.
	explicit := []*Config{
		{CORSOrigins: ""}, // same-origin reflection keeps credentials on
		{CORSOrigins: "https://vault.example.com"},
		{CORSOrigins: "https://a.test, https://b.test"},
		{CORSOrigins: "http://localhost:5173"}, // a single named http origin is fine
	}
	for _, cfg := range explicit {
		if !cfg.CORSAllowsCredentials() {
			t.Errorf("CORSAllowsCredentials() = false for CORSOrigins=%q; a named allow-list must keep the session working", cfg.CORSOrigins)
		}
	}
}

// TestParseCORSOriginsDefaultsToSameOriginOnly pins the fallback shape. An unset
// or blank value means "reflect the request's own host", which the router turns
// into an AllowOriginFunc; returning "*" here is what broke login.
func TestParseCORSOriginsDefaultsToSameOriginOnly(t *testing.T) {
	for _, cfg := range []*Config{
		{},
		{CORSOrigins: "  "},
		{CORSOrigins: ","},
	} {
		origins := cfg.ParseCORSOrigins()
		if len(origins) != 0 {
			t.Errorf("ParseCORSOrigins = %v, want [] (same-origin only)", origins)
		}
		if !cfg.SameOriginOnly() {
			t.Error("SameOriginOnly() = false for an unset CORS_ORIGINS")
		}
	}

	// A scheme-less entry can never match, because go-chi/cors compares the
	// configured value byte for byte with the request's Origin header. Dropping
	// it is better than emitting a header the browser will reject.
	if got := (&Config{CORSOrigins: "movie.example.com"}).ParseCORSOrigins(); len(got) != 0 {
		t.Errorf("ParseCORSOrigins = %v for a scheme-less entry, want []", got)
	}

	got := (&Config{CORSOrigins: " https://a.test , https://b.test "}).ParseCORSOrigins()
	if len(got) != 2 || got[0] != "https://a.test" || got[1] != "https://b.test" {
		t.Errorf("ParseCORSOrigins = %v, want the trimmed, split list", got)
	}
}

// TestCookieSecureDerivesFromHTTPSOrigins protects the session cookie on the
// wire. With Secure=false the session token is sent in cleartext, so anyone on
// the same LAN can replay it and become that user. An operator who restricted
// CORS to https origins is unambiguously behind TLS, so the cookie has to
// follow; a plain-HTTP LAN deployment must keep working.
func TestCookieSecureDerivesFromHTTPSOrigins(t *testing.T) {
	tests := []struct {
		name    string
		env     map[string]string
		want    bool
		comment string
	}{
		{
			name:    "https origins force Secure",
			env:     map[string]string{"CORS_ORIGINS": "https://vault.example.com"},
			want:    true,
			comment: "restricted to https means the deployment sits behind TLS",
		},
		{
			name:    "mixed origins do not force Secure",
			env:     map[string]string{"CORS_ORIGINS": "https://a.test,http://b.test"},
			want:    false,
			comment: "one plain-http origin means TLS is not guaranteed end to end",
		},
		{
			name:    "http only does not force Secure",
			env:     map[string]string{"CORS_ORIGINS": "http://localhost:5173"},
			want:    false,
			comment: "local development over http must keep working",
		},
		{
			name:    "unset does not force Secure",
			env:     map[string]string{},
			want:    false,
			comment: "plain-HTTP LAN / localhost default",
		},
		{
			name:    "explicit COOKIE_SECURE=true wins",
			env:     map[string]string{"COOKIE_SECURE": "true"},
			want:    true,
			comment: "operator override",
		},
		{
			name:    "explicit COOKIE_SECURE=false is overridden by https origins",
			env:     map[string]string{"COOKIE_SECURE": "false", "CORS_ORIGINS": "https://vault.example.com"},
			want:    true,
			comment: "the https signal is authoritative; an explicit false cannot undo it",
		},
		{
			name:    "COOKIE_SECURE=0 keeps it off",
			env:     map[string]string{"COOKIE_SECURE": "0"},
			want:    false,
			comment: "opt out for http-only deployments",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			cfg := Load()
			if cfg.CookieSecure != tc.want {
				t.Fatalf("CookieSecure = %v, want %v (%s)", cfg.CookieSecure, tc.want, tc.comment)
			}
		})
	}
}

// TestCorsOriginsAreHTTPSIgnoresEmptyEntries keeps a trailing comma
// ("https://a.test,") from flipping the derivation off.
func TestCorsOriginsAreHTTPSIgnoresEmptyEntries(t *testing.T) {
	if !corsOriginsAreHTTPS("https://a.test,") {
		t.Error("a trailing comma turned off the https derivation")
	}
	if !corsOriginsAreHTTPS("https://a.test,https://b.test") {
		t.Error("two https origins should enable the derivation")
	}
	for _, raw := range []string{"", "   ", "http://a.test", "https://a.test,http://b.test", "ftp://a.test"} {
		if corsOriginsAreHTTPS(raw) {
			t.Errorf("corsOriginsAreHTTPS(%q) = true", raw)
		}
	}
}

// TestValidateCatchesMisconfigurationThatSilentlyDisablesProtection keeps the
// other boot-time guards: each of these values silently disables a protection
// (a non-positive rate limit rejects every request, a tiny chunk size destroys
// streaming throughput), so they must fail loudly at startup.
func TestValidateCatchesMisconfigurationThatSilentlyDisablesProtection(t *testing.T) {
	base := func() *Config {
		return &Config{
			JWTSecret:                 strongTestSecret,
			TMDBAPIKey:                "test-tmdb-key",
			ProxyChunkSize:            1024,
			ProxyMaxConns:             10,
			ProxyIdleTimeout:          90 * time.Second,
			ProxyRetryCount:           3,
			ProxyMaxConcurrentStreams: 1,
			RateLimitLoginPerMinute:   1,
			RateLimitSearchPerMinute:  1,
			RateLimitStreamPerMinute:  1,
		}
	}

	if err := base().Validate(); err != nil {
		t.Fatalf("a sane configuration was rejected: %v", err)
	}

	mutations := map[string]func(*Config){
		"weak JWT secret":            func(c *Config) { c.JWTSecret = "changeme" },
		"v1.0 example JWT secret":    func(c *Config) { c.JWTSecret = "your-super-secret-jwt-key-change-this" },
		"tiny proxy chunk":           func(c *Config) { c.ProxyChunkSize = 512 },
		"zero stream limit":          func(c *Config) { c.ProxyMaxConcurrentStreams = 0 },
		"zero login rate limit":      func(c *Config) { c.RateLimitLoginPerMinute = 0 },
		"zero search rate limit":     func(c *Config) { c.RateLimitSearchPerMinute = 0 },
		"negative stream rate limit": func(c *Config) { c.RateLimitStreamPerMinute = -1 },
	}
	for name, mutate := range mutations {
		cfg := base()
		mutate(cfg)
		if err := cfg.Validate(); err == nil {
			t.Errorf("%s: Validate() = nil, want a startup error", name)
		}
	}
}

// TestLoadProxyMaxConcurrentStreamsIsNeverZero is a footgun guard: zero would
// make make(chan struct{}, 0) an unbuffered channel, so every single stream
// request would be rejected (or block forever).
func TestLoadProxyMaxConcurrentStreamsIsNeverZero(t *testing.T) {
	for _, raw := range []string{"0", "-5"} {
		t.Setenv("PROXY_MAX_CONCURRENT_STREAMS", raw)
		if cfg := Load(); cfg.ProxyMaxConcurrentStreams < 1 {
			t.Errorf("PROXY_MAX_CONCURRENT_STREAMS=%s produced %d; must be clamped to >= 1", raw, cfg.ProxyMaxConcurrentStreams)
		}
	}
}

// TestValidateCORSOriginsRejectsSchemeLessEntries guards the failure that made
// login impossible on a live deployment: "movie.example.com" instead of
// "https://movie.example.com" produced a CORS header no browser would accept,
// and the only symptom was a 401 loop with nothing in the server log.
func TestValidateCORSOriginsRejectsSchemeLessEntries(t *testing.T) {
	ok := []string{
		"",
		"   ",
		"*",
		"https://movie.example.com",
		"https://a.test, https://b.test",
		"http://localhost:5173",
	}
	for _, raw := range ok {
		if err := (&Config{CORSOrigins: raw}).ValidateCORSOrigins(); err != nil {
			t.Errorf("ValidateCORSOrigins(%q) = %v, want nil", raw, err)
		}
	}

	bad := []string{
		"movie.example.com",
		"https://a.test, b.test",
		"example.com:8080",
	}
	for _, raw := range bad {
		if err := (&Config{CORSOrigins: raw}).ValidateCORSOrigins(); err == nil {
			t.Errorf("ValidateCORSOrigins(%q) = nil, want an error: a scheme-less origin can never match", raw)
		}
	}

	// Validate() has to surface it, otherwise the misconfiguration is only
	// visible as a login loop. A valid ADMIN_PASSWORD is supplied so the failure
	// can only come from the CORS entry — otherwise this would go on passing for
	// the wrong reason, since Validate() now also rejects a weak admin password.
	if err := (&Config{
		JWTSecret:   "a-secret-that-is-definitely-long-enough-32",
		CORSOrigins: "movie.example.com",
	}).Validate(); err == nil {
		t.Error("Validate() accepted a scheme-less CORS_ORIGINS")
	}
}

// TestTMDBConfiguredAcceptsEitherCredentialForm pins the "two alternatives, not
// a pair" rule. An operator with only the v3 key must be accepted, and an
// operator migrating from v3 to v4 with both set must also be accepted.
func TestTMDBConfiguredAcceptsEitherCredentialForm(t *testing.T) {
	cases := []struct {
		name  string
		token string
		key   string
		want  bool
	}{
		{"bearer only", "a-v4-read-token", "", true},
		{"v3 key only", "", "a-v3-api-key", true},
		{"both", "a-v4-read-token", "a-v3-api-key", true},
		{"neither", "", "", false},
		{"whitespace is not a credential", "   ", "\t", false},
	}
	for _, tc := range cases {
		cfg := &Config{TMDBReadToken: tc.token, TMDBAPIKey: tc.key}
		if got := cfg.TMDBConfigured(); got != tc.want {
			t.Errorf("%s: TMDBConfigured() = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// TestValidateTMDBRefusesAnEmptyConfiguration is the loud-startup-failure half.
//
// A missing catalogue credential does not break any single request; it makes
// every catalogue route answer 200 with nothing, which is invisible from the
// server and indistinguishable from broken code to a user. The error has to
// name both variables so the operator knows what to set.
func TestValidateTMDBRefusesAnEmptyConfiguration(t *testing.T) {
	err := (&Config{}).ValidateTMDB()
	if err == nil {
		t.Fatal("ValidateTMDB() = nil with no credential; a catalogue-less vault must refuse to start")
	}
	if !errors.Is(err, ErrMissingTMDB) {
		t.Errorf("ValidateTMDB() = %v, want ErrMissingTMDB", err)
	}
	for _, name := range []string{"TMDB_READ_TOKEN", "TMDB_API_KEY"} {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("ValidateTMDB() message %q does not name %s", err, name)
		}
	}

	for _, cfg := range []*Config{
		{TMDBReadToken: "token"},
		{TMDBAPIKey: "key"},
	} {
		if err := cfg.ValidateTMDB(); err != nil {
			t.Errorf("ValidateTMDB() = %v for a configured client, want nil", err)
		}
	}
}

// TestLoadProvidesTheProviderDefaultsThatMustAgreeWithTheSidecar pins the
// numbers the Go side and sidecar/CONTRACT.md share.
//
// The per-provider deadline was first written as 8 s; on the measured host that
// expired while every provider in the eleven-provider movie pool was still
// working and produced zero candidates, so the sidecar's default is 20 s. Two
// defaults that disagree is not a cosmetic mismatch: the Go side would report a
// deadline the sidecar does not apply, and a future reader would "fix" the
// sidecar to match the stale number.
func TestLoadProvidesTheProviderDefaultsThatMustAgreeWithTheSidecar(t *testing.T) {
	t.Setenv("PROVIDER_TIMEOUT_SECONDS", "")
	t.Setenv("PROVIDER_TOTAL_BUDGET_SECONDS", "")
	t.Setenv("PROVIDER_BASE_URL", "")
	t.Setenv("MEDIA_HOSTS", "")

	cfg := Load()
	if cfg.ProviderTimeout != 20*time.Second {
		t.Errorf("ProviderTimeout default = %s, want 20s (sidecar/CONTRACT.md)", cfg.ProviderTimeout)
	}
	if cfg.ProviderTotalBudget != 25*time.Second {
		t.Errorf("ProviderTotalBudget default = %s, want 25s", cfg.ProviderTotalBudget)
	}
	if cfg.ProviderBaseURL != "http://provider:8090" {
		t.Errorf("ProviderBaseURL default = %q, want the compose service address", cfg.ProviderBaseURL)
	}
	if cfg.MediaHosts != "" {
		t.Errorf("MediaHosts default = %q, want empty (open, public hosts only)", cfg.MediaHosts)
	}
	// The budget must leave room for one full provider deadline, or no provider
	// would ever get the time the per-provider setting promises.
	if cfg.ProviderTotalBudget < cfg.ProviderTimeout {
		t.Errorf("total budget %s is shorter than the per-provider deadline %s",
			cfg.ProviderTotalBudget, cfg.ProviderTimeout)
	}
}

// TestLoadReadsTMDBAndProviderOverrides covers the env plumbing itself: the
// defaults above are only correct if the variables actually override them.
func TestLoadReadsTMDBAndProviderOverrides(t *testing.T) {
	t.Setenv("TMDB_READ_TOKEN", "token-from-env")
	t.Setenv("TMDB_API_KEY", "key-from-env")
	t.Setenv("PROVIDER_TIMEOUT_SECONDS", "7")
	t.Setenv("PROVIDER_TOTAL_BUDGET_SECONDS", "11")
	t.Setenv("MEDIA_HOSTS", "cdn.example.com")

	cfg := Load()
	if cfg.TMDBReadToken != "token-from-env" {
		t.Errorf("TMDBReadToken = %q, want the env value", cfg.TMDBReadToken)
	}
	if cfg.TMDBAPIKey != "key-from-env" {
		t.Errorf("TMDBAPIKey = %q, want the env value", cfg.TMDBAPIKey)
	}
	if cfg.ProviderTimeout != 7*time.Second {
		t.Errorf("ProviderTimeout = %s, want 7s", cfg.ProviderTimeout)
	}
	if cfg.ProviderTotalBudget != 11*time.Second {
		t.Errorf("ProviderTotalBudget = %s, want 11s", cfg.ProviderTotalBudget)
	}
	if cfg.MediaHosts != "cdn.example.com" {
		t.Errorf("MediaHosts = %q, want the env value", cfg.MediaHosts)
	}
}

// TestManifestHostAllowlistIsASeparateEnvVariable pins the wiring of the one
// exception the manifest policy has.
//
// Separate from MEDIA_HOSTS on purpose: that list governs where a resolved stream
// may be fetched from WITH the provider's replayed headers attached, and a manifest
// fetch carries no such headers. An operator tightening MEDIA_HOSTS to their CDN
// hosts must not thereby break the 24-hour manifest sync, and naming a LAN addon
// here must not open the same host to media.
func TestManifestHostAllowlistIsASeparateEnvVariable(t *testing.T) {
	t.Setenv("MEDIA_HOSTS", "cdn.example.com")
	t.Setenv("MANIFEST_HOST_ALLOWLIST", "192.168.1.10,http://addon.example:11470/x")

	cfg := Load()
	if cfg.ManifestHosts == "" {
		t.Fatal("ManifestHosts is empty; MANIFEST_HOST_ALLOWLIST was not read")
	}
	if cfg.MediaHosts != "cdn.example.com" {
		t.Errorf("MediaHosts = %q, want it untouched: the two lists are separate", cfg.MediaHosts)
	}

	// Entries are compared as hosts, so a scheme, a path and a port in the list do
	// not stop it from matching the host a URL names.
	for _, host := range []string{"192.168.1.10", "addon.example"} {
		if !cfg.ManifestHostException(host) {
			t.Errorf("ManifestHostException(%q) = false, want the allow-list to name it", host)
		}
	}
	if cfg.ManifestHostException("192.168.1.11") {
		t.Error("ManifestHostException(192.168.1.11) = true: the list is exact hosts only")
	}
	// And the media policy is unaffected: a manifest host is not a media host.
	if err := cfg.ValidateMediaURL("https://192.168.1.10/film.mkv"); err == nil {
		t.Error("ValidateMediaURL accepted an address that is only in MANIFEST_HOST_ALLOWLIST")
	}
}
