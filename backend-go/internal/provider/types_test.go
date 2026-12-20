package provider

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strings"
	"testing"
)

// sourceIDPattern is the documented contract: two opaque segments, then 16 hex
// characters of the URL digest. Anything the play route or the HLS proxy keys
// off must match it, so the test asserts the shape and not just equality.
var sourceIDPattern = regexp.MustCompile(`^[a-z0-9-]+:[a-z0-9-]+:[0-9a-f]{16}$`)

func realisticCandidate() Candidate {
	return Candidate{
		Provider: "provider-hls",
		URL:      "https://cdn1.example/media/abc123/master.m3u8?token=xyz",
		Quality:  "1080p",
		Format:   FormatHLS,
		Lang:     "tr",
	}
}

func TestSourceIDShape(t *testing.T) {
	c := realisticCandidate()
	id := SourceID(c)
	if !sourceIDPattern.MatchString(id) {
		t.Fatalf("SourceID(%+v) = %q, does not match %s", c, id, sourceIDPattern)
	}
	// The provider must survive in clear so an operator can read it from a log;
	// the URL must not survive at all, because it is a signed CDN link.
	parts := strings.Split(id, ":")
	if parts[0] != c.Provider {
		t.Errorf("first segment = %q, want provider %q", parts[0], c.Provider)
	}
	if strings.Contains(id, "cdn1.example") || strings.Contains(id, "token=xyz") {
		t.Errorf("SourceID(%+v) = %q leaked the URL", c, id)
	}
}

func TestSourceIDEmptyQualityIsAuto(t *testing.T) {
	c := realisticCandidate()
	c.Quality = ""
	parts := strings.Split(SourceID(c), ":")
	if len(parts) != 3 {
		t.Fatalf("SourceID with empty quality = %q, want three segments", SourceID(c))
	}
	if parts[1] != "auto" {
		t.Fatalf("middle segment = %q, want auto", parts[1])
	}
}

func TestSourceIDSanitisesProvider(t *testing.T) {
	cases := []struct {
		provider string
		want     string
	}{
		{"super flix", "super-flix"},
		{"super/flix", "super-flix"},
		// An all-punctuation name sanitises to a lone '-', which is a valid
		// segment; an EMPTY name sanitises to "", which is not (the documented
		// pattern needs at least one character), so it must fall back.
		{"", "unknown"},
	}
	for _, tc := range cases {
		c := realisticCandidate()
		c.Provider = tc.provider
		id := SourceID(c)
		parts := strings.Split(id, ":")
		if len(parts) != 3 {
			t.Fatalf("SourceID with provider %q = %q, want three segments", tc.provider, id)
		}
		if parts[0] != tc.want {
			t.Errorf("provider segment for %q = %q, want %q", tc.provider, parts[0], tc.want)
		}
		if !sourceIDPattern.MatchString(id) {
			t.Errorf("SourceID with provider %q = %q, does not match %s", tc.provider, id, sourceIDPattern)
		}
	}
}

func TestSourceIDDigestIsTheURLAndNothingElse(t *testing.T) {
	// The digest is the candidate's identity. Sources lists an id, and Resolve
	// later re-runs the fan-out and looks for that id — so two Candidates with
	// the same URL must mint the same digest no matter what else differs, or the
	// play call would look up an id the listing never produced.
	//
	// This is asserted here because nothing else in the file pins it: a mutant
	// that mixed the provider name into the hash passed every other test, since
	// those all assert equality between *different* candidates rather than the
	// digest's exact value. Measured before writing it: that mutant survived.
	url := "https://cdn1.example/media/abc123/master.m3u8?token=xyz"

	two := func(a, b Candidate) {
		t.Helper()
		if a.URL != url || b.URL != url {
			t.Fatalf("test setup: both candidates must share the URL")
		}
		da := SourceID(a)
		db := SourceID(b)
		if da[strings.LastIndex(da, ":")+1:] != db[strings.LastIndex(db, ":")+1:] {
			t.Fatalf("digest changed with a non-URL field: %q vs %q", da, db)
		}
	}

	two(
		Candidate{Provider: "alpha", URL: url, Quality: "1080p"},
		Candidate{Provider: "beta", URL: url, Quality: "720p"},
	)

	sum := sha256.Sum256([]byte(url))
	want := hex.EncodeToString(sum[:])[:sourceIDHashLen]
	c := Candidate{Provider: "alpha", URL: url, Quality: "1080p"}
	id := SourceID(c)
	if got := id[strings.LastIndex(id, ":")+1:]; got != want {
		t.Fatalf("digest = %q, want sha256(url)[:%d] = %q", got, sourceIDHashLen, want)
	}
	// The URL itself must never appear in the id: it is a signed CDN link and
	// the id travels in a URL and a share link.
	if strings.Contains(id, "cdn1") || strings.Contains(id, "token=xyz") {
		t.Fatalf("SourceID(%+v) = %q leaked the URL", c, id)
	}
}

func TestSourceIDAcceptsNamespacedProvider(t *testing.T) {
	for _, key := range []string{"12-provider-a", "m3u.bundle.addon", "12_provider_HD", "3-ProviderSeries", "42-" + strings.Repeat("a", 40)} {
		c := Candidate{Provider: key, URL: "https://cdn.example.test/x/master.m3u8", Quality: "1080p"}
		id := SourceID(c)
		if !sourceIDPattern.MatchString(id) {
			t.Errorf("SourceID(%q) = %q, does not match %s", key, id, sourceIDPattern)
			continue
		}
		if matches := matchingByIdentity([]Candidate{c}, id); len(matches) != 1 {
			t.Errorf("matchingByIdentity(%q) found %d matches, want 1", id, len(matches))
		}
	}
}
