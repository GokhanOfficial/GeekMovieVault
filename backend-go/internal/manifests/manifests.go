// Package manifests downloads Stremio-style manifests, parses the providers and
// catalogues they declare, and keeps the result in the manifests tables.
//
// It holds no scheduler and no goroutine: this task delivers one manifest at a
// time (Syncer.SyncOne), so everything here is testable without a clock, and the
// 24-hour loop is a later task's job. That split is deliberate — the retry
// policy is the part with the interesting arithmetic (see MarkResult), and it is
// readable and testable only while nothing else is running beside it.
//
// Two manifest shapes are parsed:
//
//   - Standard Stremio: a root `resources[]` array plus `catalogs[]`.
//   - Scraper bundle manifest: a `scrapers[]` array of bundle descriptors, each
//     optionally declaring its own `catalogs[]`.
//
// A manifest may declare either shape or both; Parse reads whatever is present.
//
// One rule lives in this package rather than in a caller: a manifest URL is a
// third-party URL, and one may carry a token in its query string. No error or log
// line from here includes a query — errors name the URL through redactURL, and
// fetch errors are passed through redactErr, because net/http's own *url.Error
// prints the full request URL and that text is stored in manifests.last_error.
//
// There is exactly one intended exception, and it is not an error path: Parse
// records the URL it was given VERBATIM in Manifest.URL (and Entry.URL is read
// verbatim from the row). That is what the Fetcher needs to fetch and what the
// admin API echoes back to the operator who typed it. Anything that renders an
// Entry outside the admin UI — a log line, a sidecar payload, a metric label —
// must redact it first. See the Parse doc comment, which states the same thing at
// the one place it applies.
package manifests

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// ErrNotAManifest is returned when the body decodes as nothing useful: not JSON
// at all, or JSON that declares neither scrapers nor catalogs.
//
// It is a sentinel because the caller has to answer differently for it. A
// manifest endpoint behind Cloudflare answers 200 with an HTML challenge page,
// and "this URL is not a manifest" is a configuration mistake an operator must
// be told about, while "0 providers" would read as a manifest that is simply
// empty — and the panel would keep it, disabled, forever.
var ErrNotAManifest = errors.New("not a Stremio manifest")

// ErrBodyTooLarge marks a manifest body over the size cap. It is a sentinel so
// the caller can tell a deterministic size failure from a transport failure:
// retrying a 3 MiB document reads 3 MiB again to learn the same thing.
var ErrBodyTooLarge = errors.New("manifest exceeds the size limit")

// supportedTypeToCategory maps a manifest's supportedTypes[] value to this
// vault's provider pool.
//
// Both "tv" and "series" mean the series pool: some manifests use "series" and
// others use "tv", so treating them differently would split one pool in two.
// Everything absent from the table is dropped rather than defaulted: "channel"
// is IPTV (channel-only bundles are not VOD providers), and an unknown type is
// not evidence that the bundle serves films.
var supportedTypeToCategory = map[string]string{
	"movie":  "movie",
	"tv":     "series",
	"series": "series",
	"anime":  "anime",
}

// catalogTypeToMediaType maps a catalogs[].type to this project's media type
// spelling, which is movie | serie | anime.
//
// The output says "serie", never "series", because a catalogue row's media id is
// built as "tmdb:serie:<id>" and catalog.ParseID rejects the middle segment
// "series" outright — so a catalogue kept under the manifest's own spelling would
// parse into nothing on the very click it exists for.
//
// Anything else drops the catalogue: a type this vault cannot address is a shelf
// whose cards could not open.
var catalogTypeToMediaType = map[string]string{
	"movie":  "movie",
	"tv":     "serie",
	"series": "serie",
	"anime":  "anime",
}

// Provider is one bundle a manifest points at.
type Provider struct {
	ID         string   // the manifest's own id, e.g. "provider-a"
	Name       string   // display name, e.g. "Provider A"
	Filename   string   // the manifest's path, VERBATIM, e.g. "providers/live/channels.js"
	Categories []string // our pools: "movie" | "series" | "anime"
	Formats    []string // as declared, e.g. ["hls","m3u8"]
}

// Catalog is one catalogue a manifest declares.
type Catalog struct {
	ID    string
	Type  string // NORMALISED: "movie" | "serie" | "anime"
	Name  string
	Via   string // "http" (standard Stremio route) | "bundle" (scraper's catalogs[])
	Extra []byte // the extra[] array VERBATIM as JSON, e.g. `[{"name":"search"}]`
	// Owner is the id of the scraper that declared this catalogue, for a
	// `via:"bundle"` one. Empty for a root catalogue, and for a bundle one whose
	// scraper was dropped (see Parse): a catalogue whose owner is not in the pool
	// cannot be fetched at all, and the shelf builder excludes it rather than
	// asking a provider that is not there.
	Owner string
}

// Manifest is one parsed manifest: what it declares, and the digest the fetcher
// saw.
type Manifest struct {
	URL            string
	Label          string
	ETag           string
	SHA256         string
	HasScrapers    bool
	HasCatalogs    bool
	HasHTTPStreams bool
	HasSubtitles   bool
	Providers      []Provider
	Catalogs       []Catalog
}

// Entry is one row of the manifests table, as the admin API and the scheduler
// see it.
type Entry struct {
	ID        string
	URL       string
	Label     string
	Enabled   bool
	SortOrder int

	HasCatalogs    bool
	HasScrapers    bool
	HasHTTPStreams bool
	HasSubtitles   bool

	ETag       string
	LastSHA256 string

	LastCheckedAt *time.Time
	LastOKAt      *time.Time
	NextCheckAt   *time.Time

	LastError           string
	ConsecutiveFailures int

	AutoApproveHashes bool
}

// RedactURL returns a URL safe to put in an error, a log line or a returned
// value: scheme, host and safe path, with query, fragment, userinfo and any
// credential/config path segments removed.
//
// Stremio addons commonly carry configuration and auth tokens either in the
// query string (?token=...) OR in a path segment before /manifest.json
// (e.g. /languages=tr,en&auth=SECRET/manifest.json). Both must be stripped before
// any URL enters logs or manifests.last_error.
func RedactURL(raw string) string {
	return redactURL(raw)
}

func redactURL(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return fmt.Sprintf("(unparseable URL, %d bytes)", len(raw))
	}
	u.RawQuery = ""
	u.Fragment = ""
	u.User = nil
	if u.Path != "" {
		u.Path = redactPath(u.Path)
		u.RawPath = ""
	}
	return u.String()
}

// redactPath replaces Stremio config/auth path segments (which embed key=value
// pairs or secret tokens) with a fixed marker while keeping normal path segments
// like /manifest.json or /owner/repo/main intact.
func redactPath(p string) string {
	parts := strings.Split(p, "/")
	changed := false
	for i, seg := range parts {
		if isSensitivePathSegment(seg) {
			parts[i] = "redacted"
			changed = true
		}
	}
	if !changed {
		return p
	}
	return strings.Join(parts, "/")
}

// isSensitivePathSegment reports whether a single URL path segment carries
// inline Stremio configuration parameters or credential tokens (such as
// "languages=tr,en&auth=..." or "token=...").
func isSensitivePathSegment(seg string) bool {
	if seg == "" {
		return false
	}
	decoded, err := url.PathUnescape(seg)
	if err != nil {
		decoded = seg
	}
	lower := strings.ToLower(decoded)
	if strings.Contains(lower, "=") {
		for _, kw := range []string{"auth=", "token=", "key=", "secret=", "apikey=", "api_key=", "password=", "pass=", "debrid=", "rd="} {
			if strings.Contains(lower, kw) {
				return true
			}
		}
		// Multi-parameter Stremio config segment (e.g. "k1=v1&k2=v2" or "k1=v1|k2=v2").
		if strings.ContainsAny(lower, "&|") {
			return true
		}
	}
	return false
}

// Parse reads one manifest body.
//
// manifestURL is only ever recorded (in Manifest.URL) and echoed in errors
// through redactURL; nothing here fetches it.
//
// The rules:
//
//  1. Two shapes, one parser — see the package comment. Nothing is required:
//     a manifest may have only scrapers[], only catalogs[], or both.
//  2. A manifest that declares neither is ErrNotAManifest, not an empty manifest.
//     Note that a body of "null" or "42" decodes cleanly into an empty struct and
//     lands in the same branch: the decoder cannot tell an empty object from a
//     scalar, and this check is what does.
//  3. scrapers[] entries are providers. A provider whose supportedTypes all drop
//     out of the category table is dropped entirely, because it is not a VOD
//     provider (e.g. channel-only IPTV bundles). A scraper with enabled:false is
//     kept: the flag is upstream's UI state, and operators control per-provider
//     enablement in the admin panel.
//  4. catalogs[] entries are catalogs, at the root (via "http") and inside a
//     scraper (via "bundle"). A root catalogue is only reachable over HTTP when
//     the root also lists `catalog` in resources[]; bundle-only manifests list
//     catalogs inside scrapers and have no resources[].
//  5. Filenames are copied verbatim so custom subdirectories such as
//     "providers/live/channels.js" are preserved rather than rebuilt from IDs.
//  6. has_http_streams is true when the root resources[] contains a standard
//     "stream" resource. The flag states what the manifest DECLARES, not what
//     its server honours, so a standard stream addon can be added from the panel
//     without probing at sync time.
//  7. A provider id, and a (catalog id, media type) pair, is kept once. Both are
//     primary keys in the schema; a manifest repeating one catalogue under both
//     "series" and "tv" collapses to a single (id, "serie") row.
func Parse(raw []byte, manifestURL string) (Manifest, error) {
	var doc rawManifest
	dec := json.NewDecoder(bytes.NewReader(raw))
	if err := dec.Decode(&doc); err != nil {
		return Manifest{}, fmt.Errorf("manifests: parse %s: %w: %v", redactURL(manifestURL), ErrNotAManifest, err)
	}

	resources := resourceNames(doc.Resources)
	hasHTTPStreams := hasStandardStreamResource(doc.Resources)
	hasSubtitles := containsString(resources, "subtitles")

	// json.Decoder accepts a JSON scalar such as "null" or "42" where an object
	// was meant, and the zero rawManifest that results is indistinguishable from
	// an empty object. The check above cannot see that case because decoding
	// succeeded; the "declares nothing" test below catches it.
	if len(doc.Scrapers) == 0 && len(doc.Catalogs) == 0 && !hasHTTPStreams && !hasSubtitles {
		return Manifest{}, fmt.Errorf("manifests: parse %s: %w: no scrapers[], catalogs[], stream or subtitles resource", redactURL(manifestURL), ErrNotAManifest)
	}

	out := Manifest{
		URL:            manifestURL,
		Label:          strings.TrimSpace(doc.Name),
		HasHTTPStreams: hasHTTPStreams,
		HasSubtitles:   hasSubtitles,
	}

	// providerSeen and catalogSeen collapse entries that would collide in
	// manifest_providers / manifest_catalogs, whose primary keys are
	// (manifest_id, provider_id) and (manifest_id, catalog_id, type).
	//
	// If a scraper lists the same catalogue twice — once typed "series" and once
	// "tv" — both normalise to (id, "serie"), so collapsing duplicates prevents a
	// primary key violation from failing the whole manifest sync. The first
	// declaration wins.
	providerSeen := make(map[string]bool)
	catalogSeen := make(map[[2]string]bool)

	for _, scraper := range doc.Scrapers {
		provider, ok := providerFromScraper(scraper)
		if !ok || providerSeen[provider.ID] {
			continue
		}
		providerSeen[provider.ID] = true
		out.Providers = append(out.Providers, provider)

		for _, c := range scraper.Catalogs {
			catalog, ok := catalogFrom(c, "bundle")
			if !ok {
				continue
			}
			// The owner is the scraper that DECLARED it, and only that scraper can
			// answer it; catalogue IDs do not necessarily name their owner. Set after
			// the dedup check so a repeated catalogue keeps the first declaration's
			// owner, like its other fields.
			catalog.Owner = provider.ID
			key := [2]string{catalog.ID, catalog.Type}
			if catalogSeen[key] {
				continue
			}
			catalogSeen[key] = true
			out.Catalogs = append(out.Catalogs, catalog)
		}
	}

	// A root catalogue is only addressable over HTTP when the manifest offers the
	// standard catalog route. A manifest that lists catalogs[] without "catalog"
	// in resources[] would leave them pointing at a route that does not exist.
	rootRoute := containsString(resources, "catalog")
	if rootRoute {
		for _, c := range doc.Catalogs {
			catalog, ok := catalogFrom(c, "http")
			if !ok {
				continue
			}
			key := [2]string{catalog.ID, catalog.Type}
			if catalogSeen[key] {
				continue
			}
			catalogSeen[key] = true
			out.Catalogs = append(out.Catalogs, catalog)
		}
	}

	// The three flags describe what THIS vault can use, not what the document
	// mentions, so they are derived from the parsed result and the panel's row
	// counts cannot disagree with them. A manifest whose only scrapers were IPTV
	// channels, or whose root catalogs[] have no route to answer them, reports
	// false — and the panel should show that, because from here there is nothing
	// in it to run or to shelve.
	out.HasScrapers = len(out.Providers) > 0
	out.HasCatalogs = len(out.Catalogs) > 0

	return out, nil
}

// providerFromScraper converts one scrapers[] entry, reporting false when the
// entry is not a VOD provider at all.
func providerFromScraper(s rawScraper) (Provider, bool) {
	id := strings.TrimSpace(s.ID)
	// The filename is stored VERBATIM; the trimmed copy exists only to answer "is
	// there one at all". Rule 5 forbids normalising it, and trimming is a normalisation:
	// a manifest path with an escaped or padded character is one the sidecar will be
	// asked to fetch by exactly this string, and a value this package quietly tidied is
	// a 404 that cannot be explained from the panel.
	if id == "" || strings.TrimSpace(s.Filename) == "" {
		return Provider{}, false
	}

	seen := make(map[string]bool, len(s.SupportedTypes))
	var categories []string
	for _, t := range s.SupportedTypes {
		category, ok := supportedTypeToCategory[strings.ToLower(strings.TrimSpace(t))]
		if !ok || seen[category] {
			continue
		}
		seen[category] = true
		categories = append(categories, category)
	}
	// Every declared type dropped: a channel-only bundle is an IPTV playlist, not
	// something this vault can fan out for a film.
	if len(categories) == 0 {
		return Provider{}, false
	}

	return Provider{
		ID:         id,
		Name:       strings.TrimSpace(s.Name),
		Filename:   s.Filename,
		Categories: categories,
		Formats:    trimmedList(s.Formats),
	}, true
}

// catalogFrom converts one catalogs[] entry, reporting false when its type is
// one this vault cannot address.
func catalogFrom(c rawCatalog, via string) (Catalog, bool) {
	id := strings.TrimSpace(c.ID)
	if id == "" {
		return Catalog{}, false
	}
	mediaType, ok := catalogTypeToMediaType[strings.ToLower(strings.TrimSpace(c.Type))]
	if !ok {
		return Catalog{}, false
	}

	// The extra[] array is carried through as raw JSON rather than modelled:
	// its shape is per-catalogue (search vs skip vs genre, with per-entry options
	// and optionsLimit), and the catalogue client only has to marshal it back into
	// a URL. Marshalling a struct this package invented would drop the fields it
	// did not know about — and "options" is exactly the field that makes a genre
	// filter possible.
	extra := []byte("[]")
	if len(c.Extra) > 0 {
		// The slice came out of a successful decode, so re-marshalling cannot fail
		// in a way that loses information the decoder accepted.
		if encoded, err := json.Marshal(c.Extra); err == nil {
			extra = encoded
		}
	}

	return Catalog{
		ID:    id,
		Type:  mediaType,
		Name:  strings.TrimSpace(c.Name),
		Via:   via,
		Extra: extra,
	}, true
}

// BaseURL returns the root a manifest's other routes live under: the manifest URL
// with its last path segment removed and no trailing slash.
//
// For example, https://addon.example/manifest.json becomes https://addon.example,
// and https://cdn.example/owner/repo/main/manifest.json becomes
// https://cdn.example/owner/repo/main.
//
// The query and fragment are dropped, because the base is used to build sibling
// URLs ({base}/providers/provider-a.js) and a manifest URL that carries a token in its
// query (Stremio's own configure-server convention) would otherwise have that
// token spliced into the middle of every derived path, where no server expects
// it. A manifest served from a directory with a trailing slash keeps that
// directory; only the "manifest.json" segment is removed.
func BaseURL(manifestURL string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(manifestURL))
	if err != nil {
		// redactErr, not the bare error: url.Parse reports a rejection as a *url.Error,
		// whose Error() prints the URL it was given — query included — which would make
		// the redacted prefix decoration. Same leak, same remedy as the fetch sites.
		return "", fmt.Errorf("manifests: base URL of %s: %w", redactURL(manifestURL), redactErr(err))
	}
	if u.Scheme == "" || u.Host == "" {
		return "", fmt.Errorf("manifests: base URL of %s: not an absolute URL", redactURL(manifestURL))
	}
	u.RawQuery = ""
	u.Fragment = ""
	u.User = nil

	path := u.Path
	// A trailing slash first, so "…/manifest.json/" loses the manifest segment rather
	// than producing a base of "…/manifest.json": an operator who typed the extra
	// slash would otherwise get sibling URLs under the manifest file itself
	// ("…/manifest.json/providers/imu.js"), which no addon serves.
	path = strings.TrimRight(path, "/")
	// Cut at the last '/'. A manifest at the host root (/manifest.json) leaves "/",
	// which is then trimmed to "" so the base is the bare origin.
	if i := strings.LastIndexByte(path, '/'); i >= 0 {
		path = path[:i]
	} else {
		path = ""
	}
	u.Path = strings.TrimRight(path, "/")
	u.RawPath = ""
	return u.String(), nil
}

// rawManifest mirrors the fields this package reads. Both shapes in one struct:
// a manifest that is one shape simply leaves the other's fields at zero, which is
// how the two are told apart without a "shape" guess.
type rawManifest struct {
	Name      string        `json:"name"`
	Resources []rawResource `json:"resources"`
	Scrapers  []rawScraper  `json:"scrapers"`
	Catalogs  []rawCatalog  `json:"catalogs"`
}

// rawResource decodes one entry of Stremio's `resources[]`, which the Stremio
// addon spec allows to be either a bare string ("stream", "subtitles", "catalog")
// or a descriptor object ({"name":"stream","types":["movie","series"],...}).
type rawResource struct {
	Name       string
	IDPrefixes []string
}

func (r *rawResource) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		r.Name = ""
		r.IDPrefixes = nil
		return nil
	}
	if trimmed[0] == '"' {
		r.IDPrefixes = nil
		return json.Unmarshal(trimmed, &r.Name)
	}
	var obj struct {
		Name       string   `json:"name"`
		IDPrefixes []string `json:"idPrefixes"`
	}
	if err := json.Unmarshal(trimmed, &obj); err != nil {
		return err
	}
	r.Name = obj.Name
	r.IDPrefixes = obj.IDPrefixes
	return nil
}

// hasStandardStreamResource reports whether resources[] declares a "stream"
// resource that can answer standard media IDs (IMDb tt..., TMDB tmdb:..., or
// Kitsu kitsu:...). Addons that scope a stream resource strictly to custom
// non-media prefixes (e.g. promotional card slugs) are excluded so
// they are not polled with IMDb IDs on every title.
func hasStandardStreamResource(list []rawResource) bool {
	for _, r := range list {
		if !strings.EqualFold(strings.TrimSpace(r.Name), "stream") {
			continue
		}
		if len(r.IDPrefixes) == 0 {
			return true
		}
		for _, p := range r.IDPrefixes {
			switch strings.ToLower(strings.TrimSpace(p)) {
			case "tt", "tmdb", "tmdb:", "kitsu", "kitsu:":
				return true
			}
		}
	}
	return false
}

func resourceNames(list []rawResource) []string {
	if len(list) == 0 {
		return nil
	}
	out := make([]string, 0, len(list))
	for _, r := range list {
		if name := strings.TrimSpace(r.Name); name != "" {
			out = append(out, name)
		}
	}
	return out
}

type rawScraper struct {
	ID             string       `json:"id"`
	Name           string       `json:"name"`
	SupportedTypes []string     `json:"supportedTypes"`
	Filename       string       `json:"filename"`
	Formats        []string     `json:"formats"`
	Catalogs       []rawCatalog `json:"catalogs"`
	// `enabled` is deliberately not decoded (see rule 3 in Parse): upstream's flag
	// is its own UI state, and operators manage per-provider enablement in the panel.
}

type rawCatalog struct {
	Type  string            `json:"type"`
	ID    string            `json:"id"`
	Name  string            `json:"name"`
	Extra []json.RawMessage `json:"extra"`
}

// containsString reports whether list holds want, compared case-insensitively
// and after trimming: resources[] values are protocol words a manifest may spell
// with any case, and "Catalog" must not read as "no catalog route".
func containsString(list []string, want string) bool {
	for _, v := range list {
		if strings.EqualFold(strings.TrimSpace(v), want) {
			return true
		}
	}
	return false
}

// trimmedList copies a string slice with surrounding whitespace removed and empty
// entries dropped, so a manifest writing " , hls," does not produce an empty
// format the panel renders as a blank badge.
func trimmedList(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, 0, len(in))
	for _, v := range in {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	return out
}
