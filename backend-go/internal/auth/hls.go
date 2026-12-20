package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"hash"
	"strconv"
	"strings"
	"sync"
	"time"
)

// HLS inner-URL signing.
//
// The stream proxy rewrites every resource reference in an HLS playlist (variant
// playlists, segments, AES-128 keys, fMP4 init segments) so the browser fetches
// them from this server. Those rewritten URLs are /api/stream/hls?u=…&k=…&e=…&p=…
// and that route cannot use the session: a <video> element fetching a segment
// carries no Authorization header, and hls.js cannot add one per request without
// a custom loader. The route's authentication is therefore the signature itself.
//
// That makes the signature the whole security boundary, so it has to be
// unforgeable, non-replayable across URLs, and short-lived:
//
//   - SHA-256 HMAC with a key derived from JWT_SECRET, so only this process can
//     mint one, and a leaked signature says nothing about the JWT secret.
//   - The signed message includes the URL itself, so a signature for one segment
//     cannot be replayed against another.
//   - It includes the expiry, so the expiry cannot be moved forward.
//   - It includes the provider tag, so the provider's Referer/Cookie cannot be
//     attached to a URL that was signed for a different one.
//   - 16 bytes of the digest, base64url: 128 bits. Truncation is fine for a
//     time-limited MAC (birthday bounds are irrelevant at this lifetime) and it
//     keeps segment URLs short, which matters because a playlist with 2000
//     segments carries one on every line.
//
// The signed message is exactly:
//
//	u + "\n" + e + "\n" + p
//
// where u is the base64url-encoded upstream URL as it appears in the query, e is
// the expiry as unix seconds, and p is the provider tag. The values are joined
// with a separator that cannot appear in any of them: base64url uses neither
// newline nor "|" — and a raw newline is impossible in a query value anyway. A
// future change to this string MUST change both signer and verifier together;
// that is what the two shared helpers below are for.

// hlsSignatureBytes is how many bytes of the HMAC are kept.
const hlsSignatureBytes = 16

// DefaultHLSURLTTL is how long a rewritten playlist's URLs stay usable.
//
// VOD HLS playlists are fetched once when playback starts and hold static
// signed segment URLs for the entire title. Four hours matches remuxURLTTL and
// covers feature-length films (3+ hours) plus pauses without mid-film 403
// expiries, while still keeping copied URLs short-lived. If a viewer resumes
// past this window (e.g. a tab left paused overnight), VideoPlayer's
// refreshSource re-requests /api/stream/play to re-sign the chain in place.
const DefaultHLSURLTTL = 4 * time.Hour

// HLSURLExpiry returns the expiry to carry in the `e` parameter.
func HLSURLExpiry(ttl time.Duration) int64 {
	if ttl <= 0 {
		ttl = DefaultHLSURLTTL
	}
	return time.Now().UTC().Add(ttl).Unix()
}

// hlsSigningKey derives the MAC key from the JWT secret.
//
// A domain-separated hash rather than the secret itself: the JWT secret signs
// session cookies, and a MAC computed directly over it would let anyone who can
// obtain one signature run an offline guess against the secret that protects
// every session. Separating the input makes that attack target a hash whose
// output is useless for forging a JWT.
func hlsSigningKey(secret string) []byte {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte("geekmovievault/hls-url/v1"))
	return mac.Sum(nil)
}

// Each signer has one owner at a time. Reset retains the keyed SHA-256
// state. Never reuse that state across secrets or retain large upstream URLs.
type hlsSigner struct {
	secret  string
	mac     hash.Hash
	message []byte
	digest  [sha256.Size]byte
}

var hlsSigners sync.Pool

func (signer *hlsSigner) sign(msg []byte, expiry int64, provider string) [22]byte {
	msg = strconv.AppendInt(append(msg, '\n'), expiry, 10)
	msg = append(append(msg, '\n'), provider...)
	signer.message = msg
	signer.mac.Reset()
	signer.mac.Write(msg)
	sum := signer.mac.Sum(signer.digest[:0])
	var token [22]byte
	base64.RawURLEncoding.Encode(token[:], sum[:hlsSignatureBytes])
	return token
}

// NewHLSURLSigner binds one sequential playlist rewrite to its credentials.
// The encoded URL shares scratch space with the MAC input and is valid until
// the next call. The signature is returned by value.
func NewHLSURLSigner(secret string, expiry int64, provider string) func(string) (encoded []byte, signature [22]byte) {
	signer := hlsSigner{mac: hmac.New(sha256.New, hlsSigningKey(secret))}
	return func(absolute string) ([]byte, [22]byte) {
		encoded := base64.RawURLEncoding.AppendEncode(signer.message[:0], []byte(absolute))
		return encoded, signer.sign(encoded, expiry, provider)
	}
}

// SignHLSURL returns the k value for an inner HLS URL.
func SignHLSURL(secret, encodedURL string, expiry int64, provider string) string {
	signer, _ := hlsSigners.Get().(*hlsSigner)
	if signer == nil || signer.secret != secret {
		signer = &hlsSigner{secret: secret, mac: hmac.New(sha256.New, hlsSigningKey(secret))}
	}
	token := signer.sign(append(signer.message[:0], encodedURL...), expiry, provider)
	if cap(signer.message) <= 8192 {
		hlsSigners.Put(signer)
	}
	return string(token[:])
}

// VerifyHLSSignature reports whether sig is the signature this process would
// have produced for the triple.
//
// hmac.Equal, not ==: a byte-wise early-exit comparison leaks the position of
// the first differing byte through timing, which for a MAC is enough to forge
// one byte at a time.
func VerifyHLSSignature(secret, encodedURL, sig string, expiry int64, provider string) bool {
	if secret == "" || encodedURL == "" || sig == "" {
		return false
	}
	want := SignHLSURL(secret, encodedURL, expiry, provider)
	return hmac.Equal([]byte(want), []byte(sig))
}

// HLSExpired reports whether an `e` value is past its expiry.
//
// Expiry is checked here rather than inside VerifyHLSSignature so a caller can
// answer 403 "expired" separately from 403 "forged": the first is normal (the
// player reloaded a stale playlist) and the second is not, and an operator
// reading logs needs to tell them apart.
func HLSExpired(expiry int64, now time.Time) bool {
	if expiry <= 0 {
		return true
	}
	return now.Unix() >= expiry
}

// IsValidHLSTokenFormat reports whether a signature has the shape SignHLSURL
// produces. A malformed value is rejected before any work is done with it.
func IsValidHLSTokenFormat(sig string) bool {
	if len(sig) != base64.RawURLEncoding.EncodedLen(hlsSignatureBytes) {
		return false
	}
	_, err := base64.RawURLEncoding.DecodeString(sig)
	return err == nil && !strings.ContainsAny(sig, " \t\r\n")
}
