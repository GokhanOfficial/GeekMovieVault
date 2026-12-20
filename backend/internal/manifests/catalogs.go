package manifests

// catalogs.go is the client for standard Stremio catalogues: one plain JSON GET per
// catalogue, no sidecar involved.
//
// The distinction matters and is why this file is separate from the provider fan-out.
// An addon's catalog/meta routes are ordinary JSON on an ordinary HTTP server; the
// sidecar exists to run third-party BUNDLE code, not to relay a document. Routing a
// standard catalogue through it would add a process hop, a second body cap and a
// second failure vocabulary for nothing.
//
// The exception is a bundle catalogue: some manifests declare catalogues under
// `scrapers[].catalogs[]`, which only the bundle itself knows how to answer, so
// those go through the sidecar's existing POST /catalog. See CatalogClient.Fetch.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"geekmovievault/internal/config"
)

const (
	// catalogBudget bounds one catalogue fetch. A shelf may be assembled from several
	// catalogues and the shelf is what has a deadline; this is the per-request cap
	// inside it.
	catalogBudget = 6 * time.Second

	// maxCatalogBytes caps a catalogue body. A 20-card page is a few tens of KiB, and
	// this is the same ceiling the manifest fetcher uses so an oversized response is
	// refused by one rule rather than by a second, differently-tuned one.
	maxCatalogBytes = 2 << 20
)

// stremioType maps the project's media type onto the type segment a standard Stremio
// catalogue expects.
//
// A table rather than a switch because the mapping is the thing a reviewer will ask
// about, and because `anime` has NO Stremio spelling: it is absent on purpose, so
// every caller has to decide what to do about it rather than letting a default turn
// it into `series`. Shelving anime under the series catalogues is worse than a
// visible gap.
var stremioType = map[string]string{
	"movie": "movie",
	"serie": "series",
}

// CatalogTypeError is a catalogue whose type this client cannot ask for.
type CatalogTypeError struct{ Type string }

func (e CatalogTypeError) Error() string {
	return fmt.Sprintf("catalogs: type %q has no Stremio catalogue type", e.Type)
}

// IsAnimeCatalog reports whether an error is the anime refusal.
//
// The home builder reports these in failed_sections as a visible gap; it does not
// treat them as a fetch failure, because nothing went wrong upstream — this project
// simply has no way to ask.
func IsAnimeCatalog(err error) bool {
	var e CatalogTypeError
	return errors.As(err, &e) && e.Type == "anime"
}

// CatalogQuery is what the shelf builder asks for.
type CatalogQuery struct {
	Catalog CatalogRow
	// BaseURL is the manifest's root, from manifests.BaseURL.
	BaseURL string
	Search  string
	Genre   string
	Skip    int
	// Limit is how many cards the shelf wants. A bundle catalogue needs it to turn a
	// skip count into a page number; an http catalogue does not use it.
	Limit int
	// ProviderKey is the namespaced sidecar key for a `via:bundle` catalogue: the
	// namespaced one Task 3 defined, because that is what the registry holds.
	ProviderKey string
}

// CatalogCard is one card from an addon catalogue, before any TMDB resolution.
//
// It deliberately is NOT catalog.MediaItem: the id it carries is the addon's, not
// TMDB's, and the UI has to render the card before a TMDB lookup exists. Making it a
// MediaItem would mean inventing a media id for a card that has none.
type CatalogCard struct {
	// ID is the addon's own id, verbatim ("tt14173636", "tmdb:1058424",
	// "provider-a:movie:sample-title").
	ID     string
	Title  string
	Poster string
	Year   string
	Rating float64
	// Type is THIS project's media type, taken from the CATALOGUE and never read
	// off the card. A catalogue's type is in its URL path; a card's own `type`
	// field is optional, sometimes absent, and has no defined relationship to it.
	// This is also what makes an anime catalogue's cards anime: the catalogue was
	// normalised to "anime" by the parser before it was ever fetched.
	Type string
	// MoviedbID is the TMDB id the card carried, as a string. Empty when the addon gave
	// none — see auth.AddonCardPayload.MoviedbID for why empty is not "0".
	MoviedbID string
}

// BundleCatalogs is POST /catalog on the sidecar.
//
// It answers the catalogue document's `metas` array VERBATIM rather than
// mapped cards, so the two catalogue sources (plain HTTP and bundle) go through
// ONE mapper below. The sidecar already normalises the two shapes bundles answer
// with (`{metas:[…]}` and a bare array) into the standard Stremio document, so
// its output and a live addon's output are the same thing and there is no
// second normalisation to write.
type BundleCatalogs interface {
	Catalog(ctx context.Context, providerKey, mediaType, search string, page int) (json.RawMessage, error)
}

// CatalogClient fetches one addon catalogue.
//
// It holds the direct HTTP client and the bundle route separately on purpose: the two
// have different shapes of request and different failure vocabularies, and merging
// them would put a branch inside every method.
type CatalogClient struct {
	http  *http.Client
	urlOK func(string) error
	// Sidecar answers bundle catalogues. Nil disables them rather than failing every
	// shelf that happens to be bundle-backed, exactly like the provider client's own
	// optional wiring.
	Sidecar BundleCatalogs
}

// NewCatalogClient builds the default client.
func NewCatalogClient(sidecar BundleCatalogs, cfg *config.Config) *CatalogClient {
	if cfg == nil {
		cfg = &config.Config{}
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.DialContext = config.GuardedDial(cfg.ManifestHostException)
	fetcher := NewFetcher(cfg, WithHTTPClient(&http.Client{Timeout: catalogBudget, Transport: transport}))
	return &CatalogClient{http: fetcher.http, urlOK: fetcher.urlOK, Sidecar: sidecar}
}

// Fetch returns the cards of one catalogue.
//
// An error is that shelf's failure and belongs in meta.failed_sections; it never fails
// the home request. A 200 with no `metas` is NOT an error — standard Stremio addons
// answer `{metas:[]}` for genre combinations they have nothing for, and that is the
// honest "nothing here" rather than a fault.
func (c *CatalogClient) Fetch(ctx context.Context, q CatalogQuery) ([]CatalogCard, error) {
	switch q.Catalog.Via {
	case "bundle":
		return c.fetchBundle(ctx, q)
	case "http", "":
		return c.fetchHTTP(ctx, q)
	default:
		return nil, fmt.Errorf("catalogs: catalogue %q has unknown source %q", q.Catalog.CatalogID, q.Catalog.Via)
	}
}

func (c *CatalogClient) fetchHTTP(ctx context.Context, q CatalogQuery) ([]CatalogCard, error) {
	target, err := CatalogURL(q)
	if err != nil {
		return nil, err
	}
	return c.fetchURL(ctx, target, q.Catalog.Type)
}

// fetchBundle asks the sidecar, which is the only thing that can run the bundle.
func (c *CatalogClient) fetchBundle(ctx context.Context, q CatalogQuery) ([]CatalogCard, error) {
	if c.Sidecar == nil {
		return nil, errors.New("catalogs: no sidecar configured for bundle catalogues")
	}
	mediaType, ok := stremioType[q.Catalog.Type]
	if !ok {
		return nil, CatalogTypeError{Type: q.Catalog.Type}
	}
	// The sidecar takes a page number, not a skip count: its bundles paginate by page
	// and it already normalises the shapes they answer with.
	page := 1
	if q.Skip > 0 && q.Limit > 0 {
		page = q.Skip/q.Limit + 1
	}
	metas, err := c.Sidecar.Catalog(ctx, q.ProviderKey, mediaType, q.Search, page)
	if err != nil {
		return nil, err
	}
	return decodeCards(metas, q.Catalog.Type)
}

func (c *CatalogClient) fetchURL(ctx context.Context, target, catalogType string) ([]CatalogCard, error) {
	ctx, cancel := context.WithTimeout(ctx, catalogBudget)
	defer cancel()

	if err := c.urlOK(target); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, fmt.Errorf("catalogs: build request: %w", err)
	}
	req.Header.Set("Accept", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		// catalogPathForLog, not the URL: the extras can carry a term a viewer typed,
		// and a log line is not where that belongs.
		return nil, fmt.Errorf("catalogs: %s: %w", catalogPathForLog(target), redactErr(err))
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxCatalogBytes+1))
	if err != nil {
		return nil, fmt.Errorf("catalogs: %s: read: %w", catalogPathForLog(target), redactErr(err))
	}
	if len(body) > maxCatalogBytes {
		return nil, fmt.Errorf("catalogs: %s: body over %d bytes", catalogPathForLog(target), maxCatalogBytes)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("catalogs: %s: status %d", catalogPathForLog(target), resp.StatusCode)
	}

	var answer struct {
		Metas []wireCard `json:"metas"`
	}
	if err := json.Unmarshal(body, &answer); err != nil {
		return nil, fmt.Errorf("catalogs: %s: decode: %w", catalogPathForLog(target), redactErr(err))
	}
	return cardsFrom(answer.Metas, catalogType), nil
}

// decodeCards maps a `metas` array that arrived from somewhere OTHER than an
// addon's own HTTP route — the sidecar's /catalog answer.
//
// The decode error is deliberately not wrapped with the provider key: the raw
// payload came from a bundle, and the bundle's own answer is the only thing in a
// position to explain itself. The caller names the catalogue in failed_sections.
func decodeCards(raw json.RawMessage, catalogType string) ([]CatalogCard, error) {
	if len(raw) == 0 {
		return []CatalogCard{}, nil
	}
	var cards []wireCard
	if err := json.Unmarshal(raw, &cards); err != nil {
		return nil, fmt.Errorf("catalogs: decode bundle metas: %w", err)
	}
	return cardsFrom(cards, catalogType), nil
}

// cardsFrom is the single mapper both catalogue sources go through, so the two
// cannot disagree about a year, a rating or an absent TMDB id.
func cardsFrom(cards []wireCard, catalogType string) []CatalogCard {
	out := make([]CatalogCard, 0, len(cards))
	for _, card := range cards {
		if mapped, ok := card.toCard(catalogType); ok {
			out = append(out, mapped)
		}
	}
	return out
}

// wireCard is one card as an addon sends it. Both common shapes are covered:
//
//	IMDb-keyed: {id:"tt14173636", moviedb_id:950028, year:"2026", releaseInfo:"2026",
//	             imdbRating:"7.5", genres:["Comedy"]}
//	TMDB-keyed: {id:"tmdb:1058424", moviedb_id:null, year:null, releaseInfo:"2026",
//	             imdbRating:"6.8"}
//
// moviedb_id and year are RawMessage because different addons answer them with
// different JSON types (a number and null; a string and null).
type wireCard struct {
	ID          string          `json:"id"`
	Type        string          `json:"type"`
	Name        string          `json:"name"`
	Poster      string          `json:"poster"`
	Year        json.RawMessage `json:"year"`
	ReleaseInfo string          `json:"releaseInfo"`
	IMDBRating  string          `json:"imdbRating"`
	MoviedbID   json.RawMessage `json:"moviedb_id"`
}

// isAddressableCardID reports whether a catalogue card ID can be addressed as a
// real media item rather than a promotional or non-media placeholder slug.
//
// Accepted forms:
//   - IMDb IDs: "tt" followed by digits (e.g. "tt0133093")
//   - Namespaced IDs containing ":" with non-empty prefix and suffix
//     (e.g. "tmdb:1726", "kitsu:1234", "tv:channel-1", "provider-a:movie:slug")
//   - Pure numeric IDs (e.g. TMDB numeric ID "603")
//
// Rejected: empty strings and single-segment non-numeric promotional slugs
// (e.g. "promo-banner-1").
func isAddressableCardID(id string) bool {
	if id == "" {
		return false
	}
	if idx := strings.IndexByte(id, ':'); idx > 0 && idx < len(id)-1 {
		return true
	}
	if len(id) > 2 && strings.EqualFold(id[:2], "tt") && isASCIIAllDigits(id[2:]) {
		return true
	}
	return isASCIIAllDigits(id)
}

func isASCIIAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// toCard normalises one wire card, dropping the ones that cannot be used.
//
// Mixed catalogues may declare type:"movie" at the catalogue level while
// shipping both movie and series items with explicit per-card `type`. Honouring
// a valid per-card type (except inside anime catalogues, where upstream spells
// anime as "series") ensures series cards inside mixed catalogues resolve to
// tmdb:serie:<id>.
func (w wireCard) toCard(catalogType string) (CatalogCard, bool) {
	id := strings.TrimSpace(w.ID)
	if !isAddressableCardID(id) {
		// Drop unaddressable or promotional non-media cards.
		return CatalogCard{}, false
	}
	cardType := catalogType
	if catalogType != "anime" {
		if mapped, ok := catalogTypeToMediaType[strings.ToLower(strings.TrimSpace(w.Type))]; ok {
			cardType = mapped
		}
	}
	return CatalogCard{
		ID:        id,
		Title:     strings.TrimSpace(w.Name),
		Poster:    w.Poster,
		Year:      yearOf(w.ReleaseInfo, w.Year),
		Rating:    ratingOf(w.IMDBRating),
		Type:      cardType,
		MoviedbID: moviedbOf(w.MoviedbID),
	}, true
}

// yearOf reads the leading four digits of releaseInfo, falling back to `year`.
//
// Some addons answer `year:null` with a usable `releaseInfo:"2026"`, while
// others answer `year:"2026–"` for a series (a range with an en dash) beside
// `releaseInfo:"2026"`. Reading releaseInfo first handles both cleanly.
//
// No extractable year yields "", never a fabricated one.
func yearOf(releaseInfo string, raw json.RawMessage) string {
	if y := leadingYear(releaseInfo); y != "" {
		return y
	}
	return leadingYear(scalarString(raw))
}

var leadingFourDigits = regexp.MustCompile(`^\s*(\d{4})`)

func leadingYear(s string) string {
	m := leadingFourDigits.FindStringSubmatch(s)
	if m == nil {
		return ""
	}
	return m[1]
}

// scalarString renders a JSON scalar as a string, treating null and absent as "".
func scalarString(raw json.RawMessage) string {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s
	}
	// A bare number or bool: JSON allows it and some addons send it.
	return strings.Trim(trimmed, `"`)
}

func moviedbOf(raw json.RawMessage) string {
	s := strings.TrimSpace(scalarString(raw))
	// "0" and "null" are the two ways an addon says "I have no TMDB id". Neither is a
	// real id, and treating one as such would resolve every card of that catalogue to
	// the same title.
	if s == "0" || s == "null" {
		return ""
	}
	return s
}

// ratingOf parses `imdbRating`.
//
// Unparseable or absent yields 0, and 0 sorts LAST rather than counting as a real
// zero-star rating: an unmeasured score must not push a card down the shelf as though
// it had been measured and found bad.
func ratingOf(raw string) float64 {
	value, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
	if err != nil || value < 0 || value > 10 {
		return 0
	}
	return value
}

// SortCards orders a shelf the way a viewer reads it.
//
// Measured ratings first, highest first; an unmeasured card sorts last. Ties keep
// their catalogue order, because that is the addon's ranking and it is better
// information than anything this function could invent — which is why the sort is
// stable rather than merely deterministic.
func SortCards(cards []CatalogCard) {
	sort.SliceStable(cards, func(i, j int) bool {
		a, b := cards[i], cards[j]
		if (a.Rating == 0) != (b.Rating == 0) {
			return b.Rating == 0
		}
		return a.Rating > b.Rating
	})
}

// CatalogURL builds the URL of one standard Stremio catalogue.
//
// The extras go in the PATH, joined by `&` and suffixed with `.json`:
//
//	/{base}/{type}/{catalogID}[/{a}={v}&{b}={w}].json
//
// and never as query parameters. Measured 2026-10-28: `/catalog/movie/top.json?skip=20`
// answers the SAME BYTES as page 1, while `/catalog/movie/top/skip=20.json` answers
// page 2. A client that appends `?skip=` serves page 1 forever, and nothing anywhere
// reports it.
//
// Only extras the catalogue DECLARED are emitted. A `search=` on a catalogue with no
// search extra is a 400 from some servers and silently ignored by others; both are
// wrong to send, and `extra_json` is stored raw precisely so this can be a join of
// declared names rather than a guess.
func CatalogURL(q CatalogQuery) (string, error) {
	mediaType, ok := stremioType[q.Catalog.Type]
	if !ok {
		return "", CatalogTypeError{Type: q.Catalog.Type}
	}
	id := strings.TrimSpace(q.Catalog.CatalogID)
	if id == "" {
		return "", errors.New("catalogs: catalogue has no id")
	}
	base := strings.TrimSuffix(strings.TrimSpace(q.BaseURL), "/")
	if base == "" {
		return "", errors.New("catalogs: catalogue has no manifest base URL")
	}

	values := map[string]string{
		"search": q.Search,
		"genre":  q.Genre,
	}
	if q.Skip > 0 {
		values["skip"] = strconv.Itoa(q.Skip)
	}

	declared, err := declaredExtras(q.Catalog.Extra)
	if err != nil {
		return "", err
	}
	extras := make([]string, 0, len(declared))
	for _, name := range declared {
		value := strings.TrimSpace(values[name])
		if value == "" {
			continue
		}
		extras = append(extras, url.PathEscape(name)+"="+url.PathEscape(value))
	}

	target := base + "/catalog/" + mediaType + "/" + url.PathEscape(id)
	if len(extras) > 0 {
		target += "/" + strings.Join(extras, "&")
	}
	return target + ".json", nil
}

// declaredExtras returns the extra NAMES a catalogue declared, in declaration order.
func declaredExtras(raw []byte) ([]string, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var extras []struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(raw, &extras); err != nil {
		return nil, fmt.Errorf("catalogs: decode declared extras: %w", err)
	}
	names := make([]string, 0, len(extras))
	for _, extra := range extras {
		if name := strings.TrimSpace(extra.Name); name != "" {
			names = append(names, name)
		}
	}
	return names, nil
}

// catalogPathForLog returns a URL's host and the catalogue it names, for a log line.
//
// The extras segment is dropped, and that is not tidiness. Stremio's extras travel in
// the PATH — that is the measured protocol — so `search=gizli arama terimi` is part of
// the path, not the query. A "strip the query string" reflex would leave the term in
// the log line and look like it had handled the problem.
//
// The first two path segments below the /catalog prefix (`{type}/{catalogID}`) are
// enough to identify the request; everything from the extras segment on is dropped
// along with the query.
func catalogPathForLog(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "(unparsable)"
	}
	segments := strings.Split(strings.TrimPrefix(u.Path, "/"), "/")
	// ["catalog", type, catalogID, extras…, "….json"] when we built it. Anything
	// shorter is a URL this package did not build, and its path is not something to
	// echo either.
	if len(segments) < 3 || segments[0] != "catalog" {
		return u.Host + "/catalog"
	}
	name := strings.TrimSuffix(segments[2], ".json")
	return u.Host + "/catalog/" + segments[1] + "/" + name
}
