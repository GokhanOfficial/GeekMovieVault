// Package catalog is the metadata half of the vault: it answers what exists
// (titles, seasons, episodes, people, genres) and says nothing about how to
// play it. Today the data comes from TMDB; the types here are deliberately
// source-agnostic so the transport (tmdb.go) can be swapped or faked without a
// caller noticing.
//
// IDs are opaque strings, never integers. The moment an id becomes an int, some
// call site treats it as a TMDB id of whichever endpoint happened to produce it,
// and the old upstream's integer ids (still present in users' favourites rows)
// silently start resolving to unrelated TMDB titles. The string form carries
// both the kind and the id, so a movie id can never be handed to the TV
// endpoint, and a migrated row that has no TMDB counterpart is rejected by
// ParseID instead of being guessed at.
package catalog

import (
	"context"
	"strconv"
	"strings"
)

// MediaType is the kind of title as this project models it. It is not TMDB's
// endpoint vocabulary: TMDB has two endpoints ("movie" and "tv") while the
// vault exposes three kinds, because anime is a separate browse experience even
// though it lives in TMDB's TV data. Keeping the third value here (rather than
// collapsing anime into serie) is what lets the handler keep anime cards on the
// right detail route and the right genre list.
type MediaType string

const (
	TypeMovie MediaType = "movie"
	TypeSerie MediaType = "serie"
	TypeAnime MediaType = "anime"
)

// ParseMediaType is the single gate for type strings arriving from HTTP.
//
// The old code had two, and neither behaved the way "lenient" usually means.
// handler.parseMediaType accepted the four project values (including "korean")
// and REJECTED everything else — every call site 400s on a false return, so a
// typo like ?type=tv never reached the upstream. The permissive part lived one
// step away, in orDefaultType, which substituted "movie" for the EMPTY string —
// so ?type= quietly became a movie request. That is the behaviour this parser
// must not inherit: an absent type is a decision for the caller (some routes
// genuinely default), while a type that was supplied and is wrong is an error.
// Returning false for both keeps that distinction in the caller's hands.
func ParseMediaType(raw string) (MediaType, bool) {
	switch MediaType(raw) {
	case TypeMovie:
		return TypeMovie, true
	case TypeSerie:
		return TypeSerie, true
	case TypeAnime:
		return TypeAnime, true
	default:
		return "", false
	}
}

// Valid reports whether m is one of the three known kinds. It exists so code
// holding a MediaType (from a struct field, not from a parsed string) can make
// the same check without a round trip through ParseMediaType.
func (m MediaType) Valid() bool {
	switch m {
	case TypeMovie, TypeSerie, TypeAnime:
		return true
	default:
		return false
	}
}

// TMDBPath returns the TMDB endpoint path segment for this kind.
//
// This is the ONE place the serie→tv and anime→tv mapping is allowed to happen.
// If a second copy of this switch appears anywhere, the two will drift and some
// route will ask TMDB's movie endpoint for a series, which answers 404 for a
// perfectly valid id — indistinguishable, in the logs, from a deleted title.
// The empty string means "not a valid kind"; callers must check ParseMediaType
// or Valid before building a URL, never treat "" as a path.
func (m MediaType) TMDBPath() string {
	switch m {
	case TypeMovie:
		return "movie"
	case TypeSerie, TypeAnime:
		return "tv"
	default:
		return ""
	}
}

// ID is a catalogue identifier. TMDBID is the numeric id TMDB uses for the
// title; Type says which endpoint issued it.
type ID struct {
	Type   MediaType
	TMDBID int
}

// LegacyPrefix marks rows migrated from the old integer-id source. Such an id
// has no TMDB counterpart, so ParseID rejects it and the favourites UI shows
// the item as unresolvable.
const LegacyPrefix = "legacy:"

// idPrefix is the scheme segment of a modern id.
const idPrefix = "tmdb"

// MaxIDLength caps parsing work and keeps the id safe to put in a URL, a log
// line and a cache key. Real ids are well under 30 bytes; anything longer is
// either a malformed request or an attempt to make the parser do work, and is
// rejected before it is split.
//
// Exported because the favourites routes take an id straight from a path segment
// and must apply the same ceiling before it reaches a database column, including
// for the `legacy:` ids that ParseID deliberately rejects.
const MaxIDLength = 64

// String renders the canonical form, "tmdb:<type>:<id>", e.g. "tmdb:movie:603".
// ParseID must accept exactly what this produces: the pair is used to write ids
// into the database and to read them back, so a format drift would orphan every
// existing favourite.
func (id ID) String() string {
	return idPrefix + ":" + string(id.Type) + ":" + strconv.Itoa(id.TMDBID)
}

// ParseID parses an id in the canonical "tmdb:<type>:<numeric id>" form.
//
// Strict on purpose. The old integer ids still exist in favourites tables and
// in bookmarks, and a lenient parser is how "603" (the old form) becomes a
// plausible-looking TMDB id for something else. Rules:
//   - at most MaxIDLength bytes, checked before any splitting;
//   - exactly three colon-separated segments;
//   - the first is literally "tmdb" (case-sensitive: "TMDB:..." is a different
//     scheme, not the same one spelled differently);
//   - the second is a known MediaType value, so no endpoint table lookup is
//     needed and "tv" is rejected — the type segment is the vault's kind, not
//     TMDB's path;
//   - the third is a positive decimal integer containing only '0'-'9'. The
//     character check is not redundant with strconv.Atoi: Atoi accepts a leading
//     '+', and "+603" must not be a second spelling of 603, because then the
//     same title would have two ids and its favourite would match neither.
//   - the third has no leading zero, for the same reason as '+'. Atoi would
//     read "0603" as 603, and String() would render it as "tmdb:movie:603" —
//     so the alias would parse, canonicalise on the way out, and still be a
//     distinct string to anything that stores the id *before* canonicalising.
//     The store that matters is favorites, which is UNIQUE on
//     (user_id, media_id, media_type) — once migration 005 makes media_id TEXT,
//     "tmdb:movie:0603" and "tmdb:movie:603" are two rows for one film, and
//     is_favorite, computed from the catalogue's canonical id, would never light
//     up on the title the second row came from. Rejecting the spelling is the
//     one place that makes "a stored media_id is canonical" true for every
//     consumer, rather than only for the handler that remembers to call
//     String().
func ParseID(raw string) (ID, bool) {
	if len(raw) == 0 || len(raw) > MaxIDLength {
		return ID{}, false
	}
	parts := strings.Split(raw, ":")
	if len(parts) != 3 || parts[0] != idPrefix {
		return ID{}, false
	}
	t, ok := ParseMediaType(parts[1])
	if !ok {
		return ID{}, false
	}
	num := parts[2]
	if num == "" {
		return ID{}, false
	}
	for i := 0; i < len(num); i++ {
		if num[i] < '0' || num[i] > '9' {
			return ID{}, false
		}
	}
	if len(num) > 1 && num[0] == '0' {
		return ID{}, false
	}
	n, err := strconv.Atoi(num)
	if err != nil || n <= 0 {
		return ID{}, false
	}
	return ID{Type: t, TMDBID: n}, true
}

// IsLegacy reports whether raw is an id carried over from the old source. Those
// rows cannot be resolved against TMDB, and the caller needs to be able to say
// so without attempting a parse that would only fail.
func IsLegacy(raw string) bool {
	return strings.HasPrefix(raw, LegacyPrefix)
}

// MediaItem is one row of a list: everything a grid card needs and nothing
// more. The JSON field names are the ones the frontend already consumes from
// the previous source, so only the id's type changes (int → opaque string).
type MediaItem struct {
	ID            string     `json:"id"`
	Title         string     `json:"title"`
	Type          MediaType  `json:"type"`
	Year          string     `json:"year"`
	Poster        string     `json:"poster"`
	Backdrop      string     `json:"backdrop"`
	Overview      string     `json:"overview"`
	VoteAverage   float64    `json:"vote_average"`
	ReleaseDate   string     `json:"release_date"`
	OriginalTitle string     `json:"original_title"`
	GenreIDs      []int      `json:"genre_ids"`
	Genres        []GenreRef `json:"genres"`
	Runtime       int        `json:"runtime,omitempty"`

	// Ranking inputs, not part of the API. Zero means "unknown" as well as "none":
	// a row read back from media_cache has neither.
	VoteCount  int     `json:"-"`
	Popularity float64 `json:"-"`

	// Episode-only fields, used by the latest_episodes shelf.
	EpisodeName   string `json:"episode_name,omitempty"`
	EpisodeNumber int    `json:"episode_number,omitempty"`
	SeasonNumber  *int   `json:"season_number,omitempty"` // nil unless the card is an episode; 0 is the specials
}

// GenreRef is a genre as a list row shows it: the project's stable key (used
// for filtering) plus the Turkish label (used for display).
type GenreRef struct {
	Key     string `json:"key"`
	LabelTR string `json:"label_tr"`
}

// PaginationInfo is what the source was able to say about the result set.
// Exact is false whenever the total is not trustworthy, and callers must not
// render a page count in that case: a fabricated total is worse than none,
// because it turns into pagination controls that lead nowhere.
type PaginationInfo struct {
	Total     int  `json:"total"`
	Page      int  `json:"page"`
	PerPage   int  `json:"per_page"`
	LastPage  int  `json:"last_page"`
	TotalPage int  `json:"total_pages"`
	Exact     bool `json:"exact"`
}

// Page is a list result. Items is always non-nil when the client builds it, so
// the JSON is `[]` and not `null`; the frontend reads `.items.length` and a
// null there is a crash, not an empty shelf.
type Page struct {
	Items      []MediaItem    `json:"items"`
	Pagination PaginationInfo `json:"pagination"`
}

// HasNext reports whether there is a page after the one in Pagination.
//
// TotalPage > 0 is required in addition to the comparison: with a source that
// reports no page count at all (TotalPage 0, which is what "unknown" looks
// like), Page 0 < 0 is false, but Page 1 < 0 is also false — the guard makes
// the intent explicit and keeps an unset Page from asking for page 2 of
// nothing.
func (p Page) HasNext() bool {
	return p.Pagination.TotalPage > 0 && p.Pagination.Page < p.Pagination.TotalPage
}

// Detail is the full title page. It embeds MediaItem so the fields the grid and
// the detail view share are declared exactly once and cannot disagree.
type Detail struct {
	MediaItem
	Tagline string   `json:"tagline"`
	Status  string   `json:"status"`
	Seasons []Season `json:"seasons"`
	Cast    []Person `json:"cast"`
	Crew    []Person `json:"crew"`
}

// Season groups episodes. Episodes is non-nil when built by the client for the
// same reason as Page.Items.
type Season struct {
	Number   int       `json:"season_number"`
	Name     string    `json:"name"`
	Episodes []Episode `json:"episodes"`
}

// Episode is one episode row.
type Episode struct {
	Number   int    `json:"episode_number"`
	Name     string `json:"name"`
	Overview string `json:"overview"`
	Still    string `json:"still"`
	AirDate  string `json:"air_date"`
	Runtime  int    `json:"runtime"`
}

// Person is a cast or crew entry. Character is set for cast, Job/Department for
// crew; Order preserves the source's billing order for cast (0 for crew, where
// it is meaningless).
type Person struct {
	ID         int    `json:"id"`
	Name       string `json:"name"`
	Character  string `json:"character,omitempty"`
	Job        string `json:"job,omitempty"`
	Department string `json:"department,omitempty"`
	Profile    string `json:"profile"`
	Order      int    `json:"order,omitempty"`
}

// DiscoverQuery is a browse request. Zero values mean "no filter", which is why
// the numeric bounds are plain ints and the year range is inclusive.
type DiscoverQuery struct {
	MediaType        MediaType
	GenreIDs         []int
	YearMin, YearMax int
	MinVote          float64
	OriginalLanguage string // ISO 639-1, e.g. "ko", "ja"
	Sort             string // TMDB sort_by value, e.g. "popularity.desc"
	Page             int
}

// Catalog is the metadata source. Implemented by *Client in tmdb.go.
//
// Declared here rather than next to the implementation on purpose: the handler
// depends on this interface, so its tests can use a fake and never touch the
// network. Adding a method here is a deliberate widening of that contract —
// every fake then has to grow it too.
type Catalog interface {
	Latest(ctx context.Context, t MediaType, page int) (Page, error)
	Search(ctx context.Context, query string, t MediaType, page int) (Page, error)
	// SearchMulti searches movies and series at once. It exists because the
	// frontend's search page has a "Hepsi" (all) tab: with one call per kind the
	// handler would have to interleave three paginated lists to answer a single
	// page, and the page boundaries would not match any of them.
	SearchMulti(ctx context.Context, query string, page int) (Page, error)
	Discover(ctx context.Context, q DiscoverQuery) (Page, error)
	Detail(ctx context.Context, id ID) (Detail, error)
	// Similar returns TMDB's recommendation list for the item.
	Similar(ctx context.Context, id ID, page int) (Page, error)
	// LatestEpisodes returns up to limit series, each carrying the episode that
	// aired most recently. It exists for the home page's "new episodes" shelf:
	// TMDB has no "recently added episodes" list, so this is on_the_air plus one
	// document per show, assembled here rather than in the handler so the fan-out
	// shares the client's admission semaphore and its cache. See tmdb.go.
	LatestEpisodes(ctx context.Context, limit int) ([]MediaItem, error)
	// Genres returns the TMDB genre lists for movie and tv, merged into the
	// project's flat genre keys. Implemented in genres.go by task 3.
	Genres(ctx context.Context) ([]Genre, error)
}

// Genre maps one of the project's stable genre keys onto TMDB's two id spaces.
//
// There are two spaces because TMDB numbers movie and TV genres separately:
// "action" is 28 for films but 10759 for series, while "comedy" is 35 in both.
// A single id field would therefore be wrong for one side of every filtered
// browse, so both are carried and the zero value means "not present in that
// space". Genre keys are what the rest of the project filters on and must not
// change with the source.
type Genre struct {
	Key     string
	LabelTR string
	MovieID int // 0 when the genre exists only in TV's id space
	TVID    int // 0 when the genre exists only in movie's id space
}

// GenreRefs maps TMDB genre ids onto this project's keys and labels, dropping any
// id that has no project key.
//
// Exported because the handler renders cached media_cache rows, which store only
// ids: without this it would need a second copy of the id→key table, and two
// copies of a mapping are two things that can disagree. The result is non-nil for
// the same reason every list in this package is — a null there is a TypeError in
// the frontend, not an empty section.
//
// The label comes from the static dictionary (the live labels are only on detail
// documents, and a cached row has none), which is why a TMDB label change reaches
// detail pages immediately and list rows at the next release.
func GenreRefs(ids []int, t MediaType) []GenreRef {
	return genreRefsForIDs(ids, t)
}
