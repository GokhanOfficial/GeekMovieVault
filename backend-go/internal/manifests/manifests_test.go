package manifests

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

// The fixtures below cover every parser rule: a provider whose only types are
// channels, an id with a nested filename, a filename padded with spaces (which
// makes "verbatim" a testable rule rather than a coincidence of the fixtures),
// and a scraper with its own catalogs[].
const bundleFixture = `{
  "name": "Bundle Addon",
  "description": "sample bundle manifest.json",
  "version": "1.0.0",
  "scrapers": [
    {
      "id": "provider-a",
      "name": "Provider A",
      "supportedTypes": ["movie", "tv"],
      "filename": "providers/provider-a.js",
      "enabled": true,
      "formats": ["hls", "m3u8"],
      "catalogs": [
        {"type": "movie", "id": "bundle_provider_a_movies", "name": "Provider A — Movies",
         "extra": [{"name": "search", "isRequired": false}]},
        {"type": "tv", "id": "bundle_provider_a_series", "name": "Provider A — Series"}
      ]
    },
    {
      "id": "m3u.bundle.addon",
      "name": "Bundle M3U",
      "supportedTypes": ["tv", "channel"],
      "filename": "providers/live/channels.js"
    },
    {
      "id": "bundle_channel_only",
      "name": "Channel Only",
      "supportedTypes": ["channel"],
      "filename": "providers/channel.js"
    },
    {
      "id": "padded.bundle.addon",
      "name": "Padded",
      "supportedTypes": ["movie"],
      "filename": " providers/x.js "
    }
  ]
}`

const stremioFixture = `{
  "id": "com.example.catalog",
  "name": "Catalog Addon",
  "resources": ["catalog", "meta", "addon_catalog"],
  "types": ["movie", "series"],
  "idPrefixes": ["tt"],
  "catalogs": [
    {"type": "movie", "id": "top", "name": "Popular",
     "extra": [{"name": "genre", "options": ["Action", "Comedy"]}]},
    {"type": "series", "id": "top", "name": "Popular"}
  ]
}`

// TestParseManifestReadsBundleScrapers tests the bundle manifest shape:
// scrapers[] with a channel-only bundle dropped and filenames kept verbatim.
func TestParseManifestReadsBundleScrapers(t *testing.T) {
	got, err := Parse([]byte(bundleFixture), "https://cdn.example/owner/repo/main/manifest.json")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}

	if !got.HasScrapers {
		t.Error("HasScrapers = false, want true: the fixture declares four scrapers, three of them VOD providers")
	}
	if got.HasCatalogs != true {
		t.Error("HasCatalogs = false, want true: provider-a declares two catalogs of its own")
	}
	if got.HasHTTPStreams {
		t.Error("HasHTTPStreams = true, want false: the bundle manifest has no resources[] at all")
	}

	byID := make(map[string]Provider, len(got.Providers))
	for _, p := range got.Providers {
		byID[p.ID] = p
	}

	if _, ok := byID["bundle_channel_only"]; ok {
		t.Error("bundle_channel_only survived: its only supportedType is channel (IPTV), so it is not a VOD provider")
	}

	providerA, ok := byID["provider-a"]
	if !ok {
		t.Fatal("provider-a is missing: it is a plain movie+tv provider")
	}
	if want := []string{"movie", "series"}; !equalStrings(providerA.Categories, want) {
		t.Errorf("provider-a categories = %v, want %v (tv means the series pool)", providerA.Categories, want)
	}
	if want := []string{"hls", "m3u8"}; !equalStrings(providerA.Formats, want) {
		t.Errorf("provider-a formats = %v, want %v", providerA.Formats, want)
	}

	m3u, ok := byID["m3u.bundle.addon"]
	if !ok {
		t.Fatal("m3u.bundle.addon is missing: tv survives, so the provider is a series provider")
	}
	if m3u.Filename != "providers/live/channels.js" {
		t.Errorf("filename = %q, want it verbatim as %q — an id-derived path 404s for this one provider",
			m3u.Filename, "providers/live/channels.js")
	}
	if want := []string{"series"}; !equalStrings(m3u.Categories, want) {
		t.Errorf("m3u categories = %v, want %v (channel must drop, tv must not)", m3u.Categories, want)
	}

	// The padded filename is the fixture that makes the verbatim rule testable: every
	// other path here is already unpadded, so `strings.TrimSpace(s.Filename)` would pass
	// everything else. A trimmed value is a different path from the one the sidecar is
	// asked to fetch, and a 404 nothing in the panel can explain.
	if padded, ok := byID["padded.bundle.addon"]; !ok {
		t.Fatal("padded.bundle.addon is missing: movie survives, so it is a provider")
	} else if padded.Filename != " providers/x.js " {
		t.Errorf("padded filename = %q, want it byte-identical to the manifest's %q",
			padded.Filename, " providers/x.js ")
	}
}

// TestParseManifestReadsStremioCatalogs is the standard shape: root catalogs[]
// answered over the HTTP catalog route, and no stream resource.
func TestParseManifestReadsStremioCatalogs(t *testing.T) {
	got, err := Parse([]byte(stremioFixture), "https://catalog.example/manifest.json")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}

	if got.HasScrapers {
		t.Error("HasScrapers = true, want false: catalog addon declares no scrapers[]")
	}
	if !got.HasCatalogs {
		t.Fatal("HasCatalogs = false, want true")
	}
	if got.HasHTTPStreams {
		t.Error("HasHTTPStreams = true, want false: resources[] is catalog+meta+addon_catalog, measured live")
	}
	if len(got.Providers) != 0 {
		t.Errorf("got %d providers, want 0: a Stremio catalog addon has no bundles", len(got.Providers))
	}

	if len(got.Catalogs) != 2 {
		t.Fatalf("got %d catalogs, want 2", len(got.Catalogs))
	}
	for _, c := range got.Catalogs {
		if c.Via != "http" {
			t.Errorf("catalog %q via = %q, want %q: it is a root catalogs[] entry and resources[] offers the catalog route",
				c.ID, c.Via, "http")
		}
	}
	if got.Catalogs[1].Type != "serie" {
		t.Errorf("series catalog type = %q, want %q: catalog.ParseID rejects tmdb:series:…", got.Catalogs[1].Type, "serie")
	}

	// The extra[] array is carried through as JSON, not modelled: the catalogue
	// client has to put it back on the wire, options included, or a genre filter
	// becomes a shelf of everything.
	var extra []map[string]any
	if err := json.Unmarshal(got.Catalogs[0].Extra, &extra); err != nil {
		t.Fatalf("catalog extra = %q, want a JSON array: %v", got.Catalogs[0].Extra, err)
	}
	if len(extra) != 1 || extra[0]["name"] != "genre" {
		t.Errorf("catalog extra = %v, want the manifest's own genre entry", extra)
	}

	// Adding the stream resource is what makes it a stream addon; the field exists
	// so one can be added from the panel without a schema change.
	withStream := strings.Replace(stremioFixture, `["catalog", "meta", "addon_catalog"]`, `["catalog", "meta", "stream"]`, 1)
	got, err = Parse([]byte(withStream), "https://example.com/manifest.json")
	if err != nil {
		t.Fatalf("Parse with stream resource: %v", err)
	}
	if !got.HasHTTPStreams {
		t.Error("HasHTTPStreams = false with \"stream\" in resources[], want true")
	}
}

// TestParseManifestRejectsNonManifest is the Cloudflare case: a 200 that is not a
// manifest must be distinguishable from a manifest with nothing in it.
func TestParseManifestRejectsNonManifest(t *testing.T) {
	cases := map[string]string{
		"cloudflare challenge": `<!DOCTYPE html><html><head><title>Just a moment...</title></head><body>…</body></html>`,
		"empty object":         `{}`,
		"empty arrays":         `{"scrapers":[],"catalogs":[]}`,
		"json null":            `null`,
		"json number":          `42`,
		"truncated object":     `{"scrapers":[{"id":"imu"`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := Parse([]byte(body), "https://example.com/manifest.json")
			if !errors.Is(err, ErrNotAManifest) {
				t.Fatalf("Parse(%s) error = %v, want ErrNotAManifest", name, err)
			}
		})
	}
}

// TestParseManifestMapsCatalogTypes pins the normalisation and the drop rule.
//
// The output spelling matters beyond taste: a catalogue's media id is
// "tmdb:serie:<n>", and catalog.ParseID rejects the middle segment "series", so a
// catalogue kept under the manifest's spelling would parse into nothing on the very
// click it exists for.
func TestParseManifestMapsCatalogTypes(t *testing.T) {
	cases := []struct {
		manifestType string
		wantType     string // "" means the catalog is dropped entirely
	}{
		{"movie", "movie"},
		{"tv", "serie"},
		{"series", "serie"},
		{"anime", "anime"},
		{"channel", ""},
		{"live", ""},
		{"m3u", ""},
		{"", ""},
	}
	for _, tc := range cases {
		t.Run(tc.manifestType, func(t *testing.T) {
			body := `{"resources":["catalog"],"catalogs":[{"type":"` + tc.manifestType + `","id":"top","name":"Popular"}]}`
			got, err := Parse([]byte(body), "https://example.com/manifest.json")
			if tc.wantType == "" {
				// The whole manifest still parses — one unaddressable catalog is not a
				// broken document — but nothing we can serve may come out of it.
				if err != nil {
					t.Fatalf("Parse: %v", err)
				}
				if len(got.Catalogs) != 0 {
					t.Fatalf("catalogs = %+v, want none: type %q is not addressable here", got.Catalogs, tc.manifestType)
				}
				if got.HasCatalogs {
					t.Error("HasCatalogs = true with every catalog dropped, want false")
				}
				return
			}
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			if len(got.Catalogs) != 1 {
				t.Fatalf("got %d catalogs, want 1", len(got.Catalogs))
			}
			if got.Catalogs[0].Type != tc.wantType {
				t.Errorf("type = %q, want %q", got.Catalogs[0].Type, tc.wantType)
			}
		})
	}
}

// TestParseManifestCollapsesDuplicateCatalogs covers a scraper listing the same
// catalogue twice — once typed "series" and once "tv". Both normalise to
// (id, "serie"), which is the table's primary key, so collapsing duplicates
// prevents a sync failure over one repeated shelf.
func TestParseManifestCollapsesDuplicateCatalogs(t *testing.T) {
	const body = `{
	  "scrapers": [{
	    "id": "provider-series", "name": "ProviderSeries", "supportedTypes": ["tv"],
	    "filename": "providers/provider-series.js",
	    "catalogs": [
	      {"type": "series", "id": "bundle_series_list", "name": "Series"},
	      {"type": "tv", "id": "bundle_series_list", "name": "Series"}
	    ]
	  }]
	}`
	got, err := Parse([]byte(body), "https://example.com/manifest.json")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if len(got.Catalogs) != 1 {
		t.Fatalf("got %d catalogs, want 1: two spellings of one media type are one shelf", len(got.Catalogs))
	}
	if got.Catalogs[0].Type != "serie" {
		t.Errorf("type = %q, want serie", got.Catalogs[0].Type)
	}

	// The same id under two genuinely different media types stays two rows: they are
	// two shelves and two independent panel toggles.
	const twoTypes = `{"resources":["catalog"],"catalogs":[
	  {"type":"movie","id":"top","name":"Popular"},
	  {"type":"series","id":"top","name":"Popular"}]}`
	got, err = Parse([]byte(twoTypes), "https://example.com/manifest.json")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if len(got.Catalogs) != 2 {
		t.Fatalf("got %d catalogs for one id under two media types, want 2", len(got.Catalogs))
	}
}

// TestParseManifestLabelsScraperCatalogsAsBundle is rule 5: who can answer a
// catalogue depends on where it was declared.
func TestParseManifestLabelsScraperCatalogsAsBundle(t *testing.T) {
	got, err := Parse([]byte(bundleFixture), "https://example.com/manifest.json")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if len(got.Catalogs) == 0 {
		t.Fatal("no catalogs parsed from the bundle fixture")
	}
	for _, c := range got.Catalogs {
		if c.Via != "bundle" {
			t.Errorf("catalog %q via = %q, want %q: it is declared inside a scraper, so only that bundle can answer it",
				c.ID, c.Via, "bundle")
		}
	}

	// A root catalogs[] array with no catalog route in resources[] is unaddressable,
	// so it is not recorded as an http catalog and does not make HasCatalogs true.
	got, err = Parse([]byte(`{"resources":["meta"],"catalogs":[{"type":"movie","id":"top"}]}`), "https://example.com/manifest.json")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if len(got.Catalogs) != 0 || got.HasCatalogs {
		t.Errorf("got %d catalogs (HasCatalogs=%v) with no catalog route, want none",
			len(got.Catalogs), got.HasCatalogs)
	}
}

// TestParseManifestDoesNotEchoTheManifestQuery keeps a manifest's token out of the
// error the panel stores and shows. Stremio's own configure-server convention puts
// one in the query string, so this is a real URL shape and not a hypothetical one.
func TestParseManifestDoesNotEchoTheManifestQuery(t *testing.T) {
	const token = "s3cr3t-token-value"
	_, err := Parse([]byte("<html>"), "https://addon.example/manifest.json?token="+token)
	if err == nil {
		t.Fatal("Parse of an HTML body returned no error")
	}
	if strings.Contains(err.Error(), token) {
		t.Fatalf("error %q contains the manifest query token; last_error is shown in the panel", err)
	}
}

// TestBaseURLStripsTheManifestSegment covers the two URLs the plan names, plus the
// two shapes that are easy to get wrong: a manifest at the host root, and one with a
// token in its query.
func TestBaseURLStripsTheManifestSegment(t *testing.T) {
	cases := map[string]string{
		"https://addon.example/manifest.json":               "https://addon.example",
		"https://cdn.example/owner/repo/main/manifest.json": "https://cdn.example/owner/repo/main",
		"https://catalog.example/manifest.json":             "https://catalog.example",
		"http://192.168.1.10:11470/manifest.json":           "http://192.168.1.10:11470",
		// The query is dropped: the base is used to build sibling URLs, and a token
		// spliced into "{base}/providers/provider-a.js" lands where no server expects it.
		"https://addon.example/stremio/manifest.json?token=abc": "https://addon.example/stremio",
		"https://addon.example/manifest.json/":                  "https://addon.example",
	}
	for in, want := range cases {
		got, err := BaseURL(in)
		if err != nil {
			t.Errorf("BaseURL(%q): %v", in, err)
			continue
		}
		if got != want {
			t.Errorf("BaseURL(%q) = %q, want %q", in, got, want)
		}
	}

	for _, bad := range []string{"", "manifest.json", "/manifest.json", "not a url at all"} {
		if _, err := BaseURL(bad); err == nil {
			t.Errorf("BaseURL(%q) = nil error, want a rejection: it has no scheme or no host", bad)
		}
	}
}

// TestBaseURLDoesNotEchoAnUnparseableManifestQuery is the same token rule on the
// failure path, where it is easy to lose: url.Parse reports its rejection as a
// *url.Error, whose Error() prints the URL it was given verbatim. A prefix built
// with redactURL is decoration in front of that text unless the error itself is
// passed through redactErr.
//
// The URL has to be one url.Parse actually refuses, or the call succeeds and there
// is no error to inspect. A DEL (0x7f) in the query is a control character, which
// net/url rejects, and it sits after the token so the token is what would be
// printed.
func TestBaseURLDoesNotEchoAnUnparseableManifestQuery(t *testing.T) {
	const token = "s3cr3t-token-value"
	_, err := BaseURL("https://addon.example/manifest.json?token=" + token + "\x7f")
	if err == nil {
		t.Fatal("BaseURL of a URL with a control character returned no error")
	}
	if strings.Contains(err.Error(), token) {
		t.Fatalf("error %q contains the manifest query token; the *url.Error prints the raw URL", err)
	}
	// The cause is what makes the rejection diagnosable; only the URL is replaced.
	if !strings.Contains(err.Error(), "invalid control character") {
		t.Errorf("error %q lost the parse cause", err)
	}
}

// TestRedactURLDropsQueryAndUserinfo is the second half of the token rule: a URL
// recorded or logged anywhere in this package may not carry a credential.
func TestRedactURLDropsQueryAndUserinfo(t *testing.T) {
	cases := map[string]string{
		"https://addon.example/manifest.json?token=abc": "https://addon.example/manifest.json",
		"https://user:pass@addon.example/manifest.json": "https://addon.example/manifest.json",
		"https://addon.example/manifest.json#frag":      "https://addon.example/manifest.json",
		"https://addon.example/manifest.json":           "https://addon.example/manifest.json",
	}
	for in, want := range cases {
		if got := redactURL(in); got != want {
			t.Errorf("redactURL(%q) = %q, want %q", in, got, want)
		}
	}
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
