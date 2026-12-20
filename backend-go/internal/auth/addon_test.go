package auth

// addon_test.go covers the card token, which is the only thing that survives a
// click on a home shelf. Everything the resolution path later trusts about a card —
// which catalogue it came from, which addon id it named, what type the shelf
// decided — arrives through this token, so a forgery here is a forgery of all of it.

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
)

const testAddonSecret = "test-secret-not-a-real-jwt-key"

func samplePayload() AddonCardPayload {
	return AddonCardPayload{
		CatalogID: "top",
		Type:      "movie",
		ID:        "tt14173636",
		MoviedbID: "950028",
	}
}

func TestAddonTokenRoundTrips(t *testing.T) {
	// The ordinary path: what the shelf signed is what the click verifies.
	token, err := SignAddonToken(testAddonSecret, samplePayload())
	if err != nil {
		t.Fatalf("SignAddonToken: %v", err)
	}
	got, err := VerifyAddonToken(testAddonSecret, token)
	if err != nil {
		t.Fatalf("VerifyAddonToken: %v", err)
	}
	if got != samplePayload() {
		t.Errorf("payload = %+v, want %+v", got, samplePayload())
	}
}

func TestAddonTokenSurvivesAPathSegment(t *testing.T) {
	// The token travels in /api/addons/{token}. base64url is used rather than
	// standard base64 precisely so it needs no escaping, and this asserts the
	// alphabet rather than trusting the encoder's name.
	token, err := SignAddonToken(testAddonSecret, samplePayload())
	if err != nil {
		t.Fatalf("SignAddonToken: %v", err)
	}
	if strings.ContainsAny(token, "+/=") {
		t.Errorf("token %q contains base64 characters that need escaping in a path", token)
	}
}

func TestAddonTokenRejectsAnEditedPayload(t *testing.T) {
	// The forgery that matters: change the card id, keep the signature. This is what
	// stops the route being a public TMDB proxy with a caller-chosen identity.
	token, err := SignAddonToken(testAddonSecret, samplePayload())
	if err != nil {
		t.Fatalf("SignAddonToken: %v", err)
	}
	encoded, sig, _ := strings.Cut(token, ".")

	raw, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	var payload AddonCardPayload
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	payload.ID = "tt0133093" // The Matrix, not the card the shelf signed.
	edited, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	forged := base64.RawURLEncoding.EncodeToString(edited) + "." + sig

	if _, err := VerifyAddonToken(testAddonSecret, forged); err == nil {
		t.Fatal("a token with an edited payload verified: the MAC covers nothing")
	}
}

func TestAddonTokenRejectsAnotherKey(t *testing.T) {
	// A second deployment (or a rotated secret) must not accept the first's tokens.
	token, err := SignAddonToken(testAddonSecret, samplePayload())
	if err != nil {
		t.Fatalf("SignAddonToken: %v", err)
	}
	if _, err := VerifyAddonToken("a-different-secret", token); err == nil {
		t.Fatal("a token signed with another key verified")
	}
}

func TestAddonTokenRejectsAnEmptySecret(t *testing.T) {
	// An unset JWT_SECRET would otherwise verify against the empty-string key, which
	// every client of this software knows. Both directions refuse: a verifier that
	// only refused would leave a shelf minting tokens under the empty key and failing
	// at every click, which is a much longer way to find out.
	if _, err := SignAddonToken("", samplePayload()); err == nil {
		t.Fatal("a token was signed under an empty secret")
	}

	token, err := SignAddonToken(testAddonSecret, samplePayload())
	if err != nil {
		t.Fatalf("SignAddonToken: %v", err)
	}
	if _, err := VerifyAddonToken("", token); err == nil {
		t.Fatal("a token verified under an empty secret")
	}
}

func TestAddonTokenRejectsMalformedShapes(t *testing.T) {
	// Each of these is a different way to send something that is not a token. They
	// all get one error, because telling a caller which part was wrong is a signing
	// oracle.
	token, err := SignAddonToken(testAddonSecret, samplePayload())
	if err != nil {
		t.Fatalf("SignAddonToken: %v", err)
	}
	encoded, sig, _ := strings.Cut(token, ".")

	cases := map[string]string{
		"empty":            "",
		"no separator":     encoded,
		"empty payload":    "." + sig,
		"empty signature":  encoded + ".",
		"garbage":          "not-a-token",
		"both halves junk": "aaaa.bbbb",
	}
	for name, bad := range cases {
		if _, err := VerifyAddonToken(testAddonSecret, bad); err == nil {
			t.Errorf("%s: %q verified", name, bad)
		}
	}
}

func TestAddonTokenRejectsAPayloadWithNoCardID(t *testing.T) {
	// A correctly signed payload that names no card cannot resolve anything. It is a
	// malformed token rather than "a card TMDB lacks": answering addon_unresolved
	// would cache a miss that means nothing for 24 hours.
	token, err := SignAddonToken(testAddonSecret, AddonCardPayload{CatalogID: "top", Type: "movie"})
	if err != nil {
		t.Fatalf("SignAddonToken: %v", err)
	}
	if _, err := VerifyAddonToken(testAddonSecret, token); err == nil {
		t.Fatal("a signed payload with no card id verified")
	}
}

func TestAddonTokenKeepsAnEmptyMoviedbIDEmpty(t *testing.T) {
	// Some addons ship `moviedb_id:null` on every card while others ship a number.
	// An empty field must stay empty — not become "0" (which is a real TMDB id) or
	// "null" (which parses to nothing but looks like a value), because the resolution
	// order falls through to the `tt` regex on exactly this signal.
	payload := AddonCardPayload{CatalogID: "top", Type: "movie", ID: "tmdb:1058424"}
	token, err := SignAddonToken(testAddonSecret, payload)
	if err != nil {
		t.Fatalf("SignAddonToken: %v", err)
	}
	got, err := VerifyAddonToken(testAddonSecret, token)
	if err != nil {
		t.Fatalf("VerifyAddonToken: %v", err)
	}
	if got.MoviedbID != "" {
		t.Errorf("MoviedbID = %q, want empty", got.MoviedbID)
	}
}

func TestAddonTokenIsNotTheHLSKey(t *testing.T) {
	// One signing convention, domain-separated per purpose. If the two keys were the
	// same, an HLS signature would be a valid card token and vice versa — and the HLS
	// one travels in a URL on every segment request.
	if string(addonTokenKey("s")) == string(hlsSigningKey("s")) {
		t.Fatal("the addon-card key and the HLS key are the same: the domains are not separated")
	}
}

func TestAddonTokenSignatureIsDeterministic(t *testing.T) {
	// A verifier that re-signed and compared has to get the same bytes every time;
	// a signature that varied (a random nonce, a map iteration order inside the JSON)
	// would make every valid token fail.
	first, err := SignAddonToken(testAddonSecret, samplePayload())
	if err != nil {
		t.Fatalf("SignAddonToken: %v", err)
	}
	second, err := SignAddonToken(testAddonSecret, samplePayload())
	if err != nil {
		t.Fatalf("SignAddonToken: %v", err)
	}
	if first != second {
		t.Errorf("two signings of one payload differ:\n  %s\n  %s", first, second)
	}
}
