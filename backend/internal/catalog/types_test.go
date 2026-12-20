package catalog

import (
	"strings"
	"testing"
)

func TestParseIDAcceptsCanonicalForms(t *testing.T) {
	cases := []struct {
		raw  string
		want ID
	}{
		{"tmdb:movie:603", ID{Type: TypeMovie, TMDBID: 603}},
		{"tmdb:serie:1396", ID{Type: TypeSerie, TMDBID: 1396}},
		{"tmdb:anime:5114", ID{Type: TypeAnime, TMDBID: 5114}},
		// The leading-zero guard is written as `len(num) > 1 && num[0] == '0'`,
		// and these two cases are what that length check is for. A guard without
		// it would reject every single-digit id — rare, but TMDB ids start at 1
		// and a title with id 6 is as valid as one with id 603. Without these
		// cases nothing in the suite would notice.
		{"tmdb:movie:6", ID{Type: TypeMovie, TMDBID: 6}},
		{"tmdb:movie:60", ID{Type: TypeMovie, TMDBID: 60}},
	}
	for _, tc := range cases {
		got, ok := ParseID(tc.raw)
		if !ok {
			t.Fatalf("ParseID(%q) rejected a canonical id", tc.raw)
		}
		if got != tc.want {
			t.Fatalf("ParseID(%q) = %+v, want %+v", tc.raw, got, tc.want)
		}
		// Round-trip: what ParseID accepted must be what String produces, or the
		// same title would get a second spelling the moment it is written back.
		if out := got.String(); out != tc.raw {
			t.Fatalf("ID(%+v).String() = %q, want %q", got, out, tc.raw)
		}
	}
}

func TestParseIDRejectsMalformed(t *testing.T) {
	// NOTE on what this over-cap case does and does not prove.
	//
	// Once the leading-zero rule exists, no string over MaxIDLength can isolate
	// the length cap: a number with no leading zero tops out at 19 digits, so
	// every input long enough to trip the cap is also rejected by the zero rule.
	// Verified by deleting the cap and watching the catalog suite stay green. So
	// this case now documents that an over-long input is refused — it does not
	// discriminate which rule refused it, and the comment here used to claim
	// otherwise.
	//
	// The cap still does its job in production (it rejects before the split, so
	// an attacker cannot make the parser scan an arbitrarily long string), but
	// it is no longer separately observable through ParseID's two-value return.
	// A test that asserted otherwise would be asserting something untrue.
	tooLong := "tmdb:movie:" + strings.Repeat("0", MaxIDLength-len("tmdb:movie:603")+1) + "603"
	if len(tooLong) != MaxIDLength+1 {
		t.Fatalf("test setup: tooLong is %d bytes, want %d", len(tooLong), MaxIDLength+1)
	}

	cases := []string{
		"",                     // empty input
		"603",                  // the old integer-only id form
		"tmdb:movie:0",         // TMDB ids start at 1; 0 is not a title
		"tmdb:movie:-1",        // no sign
		"tmdb:tv:603",          // "tv" is TMDB's path, not our MediaType value
		"tmdb:movie:06x3",      // non-digit inside the number
		"tmdb:movie:",          // empty number
		"tmdb:movie:603:extra", // four segments
		"TMDB:movie:603",       // scheme is case-sensitive
		"legacy:12345",         // migrated row, no TMDB counterpart
		"tmdb:movie:0603",      // leading zero: a second spelling of 603
		"tmdb:movie:000603",    // ...and so is this
		"tmdb:movie:+603",      // leading plus: a second spelling of 603
		tooLong,                // over the length cap
	}
	for _, raw := range cases {
		if id, ok := ParseID(raw); ok {
			t.Errorf("ParseID(%q) = %+v, true; want rejection", raw, id)
		}
	}
}

func TestParseMediaType(t *testing.T) {
	for _, want := range []MediaType{TypeMovie, TypeSerie, TypeAnime} {
		got, ok := ParseMediaType(string(want))
		if !ok || got != want {
			t.Errorf("ParseMediaType(%q) = %q, %v; want %q, true", want, got, ok, want)
		}
		if !got.Valid() {
			t.Errorf("%q.Valid() = false, want true", got)
		}
	}

	for _, raw := range []string{"tv", "korean", ""} {
		if got, ok := ParseMediaType(raw); ok {
			t.Errorf("ParseMediaType(%q) = %q, true; want rejection", raw, got)
		}
	}
	if MediaType("tv").Valid() {
		t.Error(`MediaType("tv").Valid() = true, want false`)
	}
}
