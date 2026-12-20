package auth

import (
	"strings"
	"testing"
	"time"
)

const testSecret = "a-jwt-secret-long-enough-for-the-tests-0123456789"

func TestHLSSignatureRoundTrip(t *testing.T) {
	const u = "aHR0cHM6Ly9jZG4uZXhhbXBsZS9zZWcudHM"
	exp := HLSURLExpiry(time.Minute)

	sig := SignHLSURL(testSecret, u, exp, "provider-a")
	if !IsValidHLSTokenFormat(sig) {
		t.Fatalf("SignHLSURL produced a value its own format check rejects: %q", sig)
	}
	if !VerifyHLSSignature(testSecret, u, sig, exp, "provider-a") {
		t.Error("a fresh signature did not verify")
	}
}

// TestHLSSignatureBindsEveryComponent is the replay guard, one axis at a time.
//
// The signature is the only authentication on /api/stream/hls, so anything left
// out of the signed message is an attacker-controlled field. Each of these three
// would otherwise be a working forgery: reuse the signature on a different
// segment (bandwidth theft through our own origin), move the expiry forward (a
// permanent link to a provider CDN), or attach another provider's Referer/Cookie
// to a URL signed under a different one.
func TestHLSSignatureBindsEveryComponent(t *testing.T) {
	const u = "aHR0cHM6Ly9jZG4uZXhhbXBsZS9zZWcudHM"
	exp := HLSURLExpiry(time.Minute)
	sig := SignHLSURL(testSecret, u, exp, "provider-a")

	tests := []struct {
		name     string
		url      string
		expiry   int64
		provider string
	}{
		{"another URL", "aHR0cHM6Ly9ldmlsLmV4YW1wbGUvc2VnLnRz", exp, "provider-a"},
		{"a moved expiry", u, exp + 86400, "provider-a"},
		{"another provider", u, exp, "provider-b"},
		{"no provider", u, exp, ""},
		{"a different secret", u, exp, "provider-a"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			secret := testSecret
			if tc.name == "a different secret" {
				secret = "another-secret-entirely-0123456789abcdef"
			}
			if VerifyHLSSignature(secret, tc.url, sig, tc.expiry, tc.provider) {
				t.Errorf("the signature was accepted for %s", tc.name)
			}
		})
	}
}

// TestHLSSignatureIsDeterministic pins the MAC as a function and not a random
// token: two calls for the same inputs must agree, or a rewritten playlist could
// not be re-verified after a restart.
func TestHLSSignatureIsDeterministic(t *testing.T) {
	const u = "aHR0cHM6Ly9jZG4uZXhhbXBsZS9zZWcudHM"
	exp := int64(1_700_000_000)
	a := SignHLSURL(testSecret, u, exp, "p")
	b := SignHLSURL(testSecret, u, exp, "p")
	if a != b {
		t.Errorf("two signatures for the same inputs differ: %q vs %q", a, b)
	}
	// And two different URLs never collide.
	if a == SignHLSURL(testSecret, u+"x", exp, "p") {
		t.Error("two different URLs produced the same signature")
	}
}

func TestHLSSignatureRejectsTampering(t *testing.T) {
	const u = "aHR0cHM6Ly9jZG4uZXhhbXBsZS9zZWcudHM"
	exp := HLSURLExpiry(time.Minute)
	sig := SignHLSURL(testSecret, u, exp, "p")

	flipped := []byte(sig)
	if flipped[0] == 'A' {
		flipped[0] = 'B'
	} else {
		flipped[0] = 'A'
	}
	if VerifyHLSSignature(testSecret, u, string(flipped), exp, "p") {
		t.Error("a signature with one flipped byte verified")
	}
	for _, bad := range []string{"", "short", strings.Repeat("A", 100)} {
		if VerifyHLSSignature(testSecret, u, bad, exp, "p") {
			t.Errorf("a malformed signature %q verified", bad)
		}
	}
	// An empty secret must never verify anything: NewClient-style fail-closed
	// behaviour, so a deployment that lost its JWT_SECRET does not become an open
	// proxy.
	if VerifyHLSSignature("", u, sig, exp, "p") {
		t.Error("an empty secret verified a signature")
	}
}

func TestHLSExpiry(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	tests := []struct {
		name   string
		expiry int64
		want   bool
	}{
		{"in the future", now.Unix() + 60, false},
		{"exactly now", now.Unix(), true},
		{"in the past", now.Unix() - 1, true},
		{"absent", 0, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := HLSExpired(tc.expiry, now); got != tc.want {
				t.Errorf("HLSExpired(%d) = %v, want %v", tc.expiry, got, tc.want)
			}
		})
	}

	// HLSURLExpiry's default: a non-positive TTL must still produce a real window
	// rather than an already-expired one.
	if HLSExpired(HLSURLExpiry(0), time.Now()) {
		t.Error("HLSURLExpiry(0) returned an expiry in the past")
	}
}

// TestDefaultURLTTLsCoverFeatureFilm guards against regressing the signed URL
// lifetime below a feature-length film: VOD HLS playlists are fetched once at
// start, so a short TTL causes periodic mid-film 403 interruptions.
func TestDefaultURLTTLsCoverFeatureFilm(t *testing.T) {
	if DefaultHLSURLTTL < 4*time.Hour {
		t.Errorf("DefaultHLSURLTTL = %v, want at least 4h so VOD playback does not expire mid-film", DefaultHLSURLTTL)
	}
	if DefaultSubtitleURLTTL < 4*time.Hour {
		t.Errorf("DefaultSubtitleURLTTL = %v, want at least 4h so subtitles do not expire mid-film", DefaultSubtitleURLTTL)
	}
}

func BenchmarkSignHLSURL(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		SignHLSURL(testSecret, "aHR0cHM6Ly9jZG4uZXhhbXBsZS9zZWcudHM", 1800000000, "provider-a")
	}
}
