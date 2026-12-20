package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
)

// Addon card tokens.
//
// A home shelf renders cards from a third-party addon catalogue. The card's id is
// the ADDON's (`tt14173636`, `tmdb:1058424`, `provider-a:movie:sample-title`), not
// this project's, and a click has to carry it somewhere so the server can resolve
// it to a TMDB id. Carrying it in plain text would let anyone hand `GET
// /api/addons/{token}` an arbitrary catalogue id, an arbitrary media id or an
// arbitrary type — the route would then be a public TMDB proxy with a
// caller-chosen identity, and the "the card said so" claim in its resolution order
// would be worth nothing.
//
// So the token is the payload plus a MAC over it:
//
//	base64url(json payload) + "." + base64url(HMAC-SHA256(key, payload))
//
// This follows SignHLSURL's conventions rather than inventing a second signing
// style in this process: the key is a DOMAIN-SEPARATED hash of JWT_SECRET (never
// the secret itself), the comparison is hmac.Equal, and the truncation is 16 bytes
// because a MAC this short-lived does not need 32.
//
// Unlike an HLS signature there is no expiry. A card on a home shelf can be clicked
// an hour later, and the token names a catalogue and an addon id — not a credential.
// What it must guarantee is that the ADDON said so, and that is what the MAC does.
// Resolution is cached in media_aliases, so a stale token costs one alias row, not
// a leak.

// addonTokenBytes is how many bytes of the MAC are kept, matching hlsSignatureBytes.
const addonTokenBytes = 16

// maxAddonTokenLength bounds a token before it is decoded, so a megabyte of
// base64 is rejected without allocating in proportion to it.
const maxAddonTokenLength = 2048

// AddonCardPayload is what a card token carries.
//
// It is small on purpose: everything here must come back from a click, because the
// shelf's card object is long gone by then. MoviedbID exists because the resolution
// order needs it and has nowhere else to get it — some Stremio addons ship
// `moviedb_id` on every card beside an `tt` id, and reading it avoids an
// upstream call. Title and Year exist for bundle catalogues whose native ids
// carry neither a TMDB id nor an IMDb id, allowing a TMDB search fallback on click.
type AddonCardPayload struct {
	// CatalogID is the catalogue that produced the card, so a token cannot claim
	// a different one.
	CatalogID string `json:"catalog"`
	// Type is the project's media type ("movie"|"serie"|"anime"), decided when the
	// shelf was built, and is the arbiter when TMDB answers both a movie and a TV
	// result.
	Type string `json:"type"`
	// ID is the addon's own card id, verbatim.
	ID string `json:"id"`
	// MoviedbID is the TMDB id the card carried, as a string. Empty when the addon
	// gave none — and empty is NOT "0" or "null": those would resolve to a real or
	// nonsensical title. It is covered by the MAC like every other field.
	MoviedbID string `json:"moviedb,omitempty"`
	// Title and Year carry the card's display title and release year for bundle
	// catalogues that expose provider-specific ids (e.g. "provider-a:movie:...").
	Title string `json:"title,omitempty"`
	Year  string `json:"year,omitempty"`
	// Provider is the namespaced sidecar key of the bundle that listed the card
	// ("<manifest_id>-<provider_id>"). It is set only for a LIVE card, whose
	// streams only that bundle can resolve; see Live.
	Provider string `json:"provider,omitempty"`
	// Live marks a live-TV channel card. Such a card has no TMDB identity at all,
	// so it must never reach the TMDB resolution order (a title search for
	// "TRT 1 HD" would happily find an unrelated show); it is played from the
	// bundle that listed it instead. It is covered by the MAC like every field, so
	// a client cannot turn an ordinary card into a live one or the reverse.
	Live bool `json:"live,omitempty"`
}

// ErrBadAddonToken covers both "malformed" and "forged". They are one answer on
// purpose: telling a caller which of the two they sent is a signing oracle.
var ErrBadAddonToken = errors.New("invalid addon card token")

// addonTokenKey derives the MAC key from the JWT secret.
//
// Domain-separated for the same reason hlsSigningKey is: a MAC computed directly
// over JWT_SECRET would let anyone holding one token run an offline guess against
// the secret that protects every session.
func addonTokenKey(secret string) []byte {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte("geekmovievault/addon-card/v1"))
	return mac.Sum(nil)
}

// SignAddonToken returns the opaque token for one card.
//
// The MAC is over the ENCODED payload, so the token is canonical: two encodings of
// the same JSON are two different tokens, and a verifier that re-encoded before
// comparing would accept a token nobody minted.
//
// It refuses an empty secret as well, even though a verifier that refuses one would
// make the resulting token useless. A token signed under the empty key is one every
// client of this software can mint, and the failure mode of producing one is a
// shelf whose cards all resolve to whatever the attacker chose — so the mistake is
// caught where it is made, not silently tolerated and relied on never to matter.
func SignAddonToken(secret string, payload AddonCardPayload) (string, error) {
	if secret == "" {
		return "", ErrBadAddonToken
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		// Only reachable with a payload type that cannot be encoded; every field is
		// a string, so this is a programming error rather than bad input.
		return "", err
	}
	encoded := base64.RawURLEncoding.EncodeToString(raw)
	return encoded + "." + addonTokenSignature(secret, encoded), nil
}

// VerifyAddonToken returns the payload a token carries, or ErrBadAddonToken.
//
// The signature is checked BEFORE the payload is decoded: a forged token must not
// get as far as a JSON parser, and decoding first would make a malformed-but-signed
// token and a forged one produce different errors from here.
func VerifyAddonToken(secret, token string) (AddonCardPayload, error) {
	if secret == "" || token == "" || len(token) > maxAddonTokenLength {
		return AddonCardPayload{}, ErrBadAddonToken
	}
	encoded, sig, ok := strings.Cut(token, ".")
	if !ok || encoded == "" || sig == "" {
		return AddonCardPayload{}, ErrBadAddonToken
	}
	// hmac.Equal, not ==: a byte-wise early-exit comparison leaks the position of
	// the first differing byte through timing, which for a MAC is enough to forge
	// one byte at a time.
	if !hmac.Equal([]byte(addonTokenSignature(secret, encoded)), []byte(sig)) {
		return AddonCardPayload{}, ErrBadAddonToken
	}

	raw, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return AddonCardPayload{}, ErrBadAddonToken
	}
	var payload AddonCardPayload
	if err := json.Unmarshal(raw, &payload); err != nil {
		return AddonCardPayload{}, ErrBadAddonToken
	}
	// A signed payload with no card id cannot resolve anything, and answering
	// "unresolved" 404 for it would cache a miss that means nothing. It is a
	// malformed token, not a card TMDB lacks.
	if strings.TrimSpace(payload.ID) == "" {
		return AddonCardPayload{}, ErrBadAddonToken
	}
	return payload, nil
}

// addonTokenSignature is the MAC over the encoded payload, in the same base64url
// alphabet the payload uses so the token needs no escaping in a path segment.
func addonTokenSignature(secret, encoded string) string {
	mac := hmac.New(sha256.New, addonTokenKey(secret))
	mac.Write([]byte(encoded))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil)[:addonTokenBytes])
}
