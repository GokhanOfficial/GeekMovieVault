package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"strconv"
	"strings"
	"time"
)

// Subtitle proxy URL signing.
//
// Like /api/stream/hls, a browser <track> element fetching WebVTT subtitles
// cannot attach an Authorization header, so authentication is a domain-separated
// HMAC signature bound to an opaque server-side subtitle id and an expiry.
//
// Unlike /api/stream/hls, the upstream subtitle URL is NEVER carried in the
// query string (not even base64-encoded): Stremio subtitle addons such as
// SubPool embed per-user auth tokens in their subtitle URLs, and keeping the
// URL strictly inside a server-side map keyed by an opaque HMAC-derived id
// ensures those tokens never leave the backend.

const (
	subtitleSignatureBytes = 16
	// DefaultSubtitleURLTTL is four hours: matches DefaultHLSURLTTL and
	// remuxURLTTL so switching subtitles late in a long feature film (plus
	// pauses) never fails with an expired token.
	DefaultSubtitleURLTTL = 4 * time.Hour
)

// SubtitleURLExpiry returns the unix expiry timestamp for a subtitle URL.
func SubtitleURLExpiry(ttl time.Duration) int64 {
	if ttl <= 0 {
		ttl = DefaultSubtitleURLTTL
	}
	return time.Now().UTC().Add(ttl).Unix()
}

func subtitleSigningKey(secret string) []byte {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte("geekmovievault/subtitle-url/v1"))
	return mac.Sum(nil)
}

// SubtitleTrackID derives an opaque, deterministic, unguessable id for an
// upstream subtitle URL. Because it is an HMAC under JWT_SECRET, the upstream
// URL (and any auth token inside it) cannot be recovered from the id.
func SubtitleTrackID(secret, upstreamURL string) string {
	mac := hmac.New(sha256.New, subtitleSigningKey(secret))
	mac.Write([]byte("track-id\n"))
	mac.Write([]byte(upstreamURL))
	return hex.EncodeToString(mac.Sum(nil)[:12])
}

func subtitleSignedMessage(trackID string, expiry int64) string {
	return trackID + "\n" + strconv.FormatInt(expiry, 10)
}

// SignSubtitleURL returns the HMAC signature for a (trackID, expiry) pair.
func SignSubtitleURL(secret, trackID string, expiry int64) string {
	mac := hmac.New(sha256.New, subtitleSigningKey(secret))
	mac.Write([]byte(subtitleSignedMessage(trackID, expiry)))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil)[:subtitleSignatureBytes])
}

// VerifySubtitleSignature verifies a /api/stream/subtitle signature in constant time.
func VerifySubtitleSignature(secret, trackID, sig string, expiry int64) bool {
	if secret == "" || trackID == "" || sig == "" {
		return false
	}
	want := SignSubtitleURL(secret, trackID, expiry)
	return hmac.Equal([]byte(want), []byte(sig))
}

// SubtitleExpired reports whether a subtitle URL expiry has passed.
func SubtitleExpired(expiry int64, now time.Time) bool {
	if expiry <= 0 {
		return true
	}
	return now.Unix() >= expiry
}

// IsValidSubtitleTokenFormat reports whether sig has the exact shape SignSubtitleURL produces.
func IsValidSubtitleTokenFormat(sig string) bool {
	if len(sig) != base64.RawURLEncoding.EncodedLen(subtitleSignatureBytes) {
		return false
	}
	_, err := base64.RawURLEncoding.DecodeString(sig)
	return err == nil && !strings.ContainsAny(sig, " \t\r\n")
}
