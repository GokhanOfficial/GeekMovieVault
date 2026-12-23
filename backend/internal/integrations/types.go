// Package integrations implements local watch progress, user lists
// (watchlist, watched, custom & synced collections), and per-user external
// tracker integrations for Trakt, SIMKL, and MDBList.
package integrations

import (
	"encoding/json"
	"errors"
	"io"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode"

	"geekmovievault/internal/catalog"
	"geekmovievault/internal/httputil"
)

const (
	ProviderTrakt   = "trakt"
	ProviderSimkl   = "simkl"
	ProviderMDBList = "mdblist"

	KindWatchlist  = "watchlist"
	KindWatched    = "watched"
	KindCollection = "collection"

	SourceLocal   = "local"
	SourceTrakt   = "trakt"
	SourceSimkl   = "simkl"
	SourceMDBList = "mdblist"

	DefaultWatchlistSlug = "watchlist"
	DefaultWatchlistName = "Daha Sonra İzle"
	DefaultWatchedSlug   = "watched"
	DefaultWatchedName   = "İzlenenler"

	// CompletionThreshold marks an item completed once 90% has been watched.
	CompletionThreshold = 0.90

	// defaultHTTPTimeout bounds every single external API call.
	defaultHTTPTimeout = 15 * time.Second
	// maxExternalBodyBytes limits ordinary responses. Episode baselines use responseLimit.
	maxExternalBodyBytes = 4 << 20
	// maxCustomLists caps how many external custom collections one sync fetches.
	maxCustomLists = 30
)

// AllProviders lists the supported external providers in display order.
var AllProviders = []string{ProviderTrakt, ProviderSimkl, ProviderMDBList}

// Sentinel errors returned by Store and Service methods.
var (
	ErrNotFound          = errors.New("not found")
	ErrInvalidProvider   = errors.New("invalid integration provider")
	ErrProtectedList     = errors.New("system list cannot be deleted")
	ErrNotConfigured     = errors.New("integration is not configured")
	ErrInvalidInput      = errors.New("invalid input")
	ErrUnauthorized      = errors.New("upstream unauthorized")
	ErrInvalidOAuthState = errors.New("invalid or expired oauth state")
)

// ValidProvider reports whether provider is one of trakt, simkl, or mdblist.
func ValidProvider(provider string) bool {
	switch provider {
	case ProviderTrakt, ProviderSimkl, ProviderMDBList:
		return true
	default:
		return false
	}
}

// ProgressItem represents one watch_progress row for a movie or episode.
type ProgressItem struct {
	UserID          int        `db:"user_id" json:"user_id,omitempty"`
	MediaID         string     `db:"media_id" json:"media_id"`
	MediaType       string     `db:"media_type" json:"media_type"`
	Season          int        `db:"season" json:"season"`
	Episode         int        `db:"episode" json:"episode"`
	PositionSeconds float64    `db:"position_seconds" json:"position_seconds"`
	DurationSeconds float64    `db:"duration_seconds" json:"duration_seconds"`
	ProgressPercent float64    `db:"-" json:"progress_percent"`
	Completed       bool       `db:"completed" json:"completed"`
	Title           string     `db:"title" json:"title"`
	Poster          string     `db:"poster" json:"poster"`
	Backdrop        string     `db:"backdrop" json:"backdrop"`
	SourceProvider  string     `db:"source_provider" json:"source_provider,omitempty"`
	SourceQuality   string     `db:"source_quality" json:"source_quality,omitempty"`
	SourceLang      string     `db:"source_lang" json:"source_lang,omitempty"`
	SourceUpdatedAt *time.Time `db:"source_updated_at" json:"source_updated_at,omitempty"`
	UpdatedAt       time.Time  `db:"updated_at" json:"updated_at"`
	NextSeason      *int       `db:"-" json:"next_season,omitempty"`
	NextEpisode     *int       `db:"-" json:"next_episode,omitempty"`
}

// ShouldMarkCompleted reports whether the playback ratio meets CompletionThreshold.
func ShouldMarkCompleted(positionSeconds, durationSeconds float64) bool {
	if durationSeconds <= 0 || positionSeconds <= 0 {
		return false
	}
	return positionSeconds/durationSeconds >= CompletionThreshold
}

// ComputeProgressPercent returns a 0..100 percentage rounded to 1 decimal place.
func ComputeProgressPercent(positionSeconds, durationSeconds float64, completed bool) float64 {
	if durationSeconds > 0 && positionSeconds > 0 {
		pct := (positionSeconds / durationSeconds) * 100.0
		if pct > 100 {
			pct = 100
		}
		if pct < 0 {
			pct = 0
		}
		return math.Round(pct*10) / 10
	}
	if completed {
		return 100
	}
	return 0
}

// UserList represents one row from user_lists plus its current item count.
type UserList struct {
	ID         int       `db:"id" json:"id"`
	UserID     int       `db:"user_id" json:"user_id,omitempty"`
	Slug       string    `db:"slug" json:"slug"`
	Name       string    `db:"name" json:"name"`
	Kind       string    `db:"kind" json:"kind"`
	Source     string    `db:"source" json:"source"`
	ExternalID string    `db:"external_id" json:"external_id,omitempty"`
	ItemCount  int       `db:"item_count" json:"item_count"`
	CreatedAt  time.Time `db:"created_at" json:"created_at"`
	UpdatedAt  time.Time `db:"updated_at" json:"updated_at"`
}

// ListItem represents one title saved in a user list.
type ListItem struct {
	ListID      int       `db:"list_id" json:"list_id,omitempty"`
	MediaID     string    `db:"media_id" json:"media_id"`
	MediaType   string    `db:"media_type" json:"media_type"`
	IMDbID      string    `db:"imdb_id" json:"imdb_id,omitempty"`
	TMDBID      int       `db:"tmdb_id" json:"tmdb_id,omitempty"`
	Title       string    `db:"title" json:"title"`
	Poster      string    `db:"poster" json:"poster"`
	Year        string    `db:"year" json:"year"`
	VoteAverage float64   `db:"vote_average" json:"vote_average"`
	AddedAt     time.Time `db:"added_at" json:"added_at"`
}

// IntegrationConfig holds raw provider credentials stored in SQLite.
// Secret fields carry json:"-" as defense-in-depth so this struct can never
// accidentally leak raw secrets if encoded.
type IntegrationConfig struct {
	Lifetime       int `db:"token_lifetime_seconds" json:"-"`
	server         bool
	storedRefresh  string     // refresh_token as it is in the row, possibly encrypted
	UserID         int        `db:"user_id" json:"-"`
	Provider       string     `db:"provider" json:"provider"`
	APIKey         string     `db:"api_key" json:"-"`
	APISecret      string     `db:"api_secret" json:"-"`
	AccessToken    string     `db:"access_token" json:"-"`
	RefreshToken   string     `db:"refresh_token" json:"-"`
	TokenExpiresAt *time.Time `db:"token_expires_at" json:"token_expires_at,omitempty"`
	RedirectURI    string     `db:"redirect_uri" json:"redirect_uri,omitempty"`
	Username       string     `db:"username" json:"username"`
	Enabled        bool       `db:"enabled" json:"enabled"`
	LastSyncAt     *time.Time `db:"last_sync_at" json:"last_sync_at,omitempty"`
	LastError      string     `db:"last_error" json:"last_error"`
	UpdatedAt      time.Time  `db:"updated_at" json:"updated_at"`
}

// IntegrationSaveInput carries fields submitted by PUT /api/user/integrations/{provider}.
// Empty secret strings preserve any previously stored value.
type IntegrationSaveInput struct {
	Lifetime       int
	APIKey         string
	APISecret      string
	AccessToken    string
	RefreshToken   string
	TokenExpiresAt *time.Time
	RedirectURI    string
	Username       string
	Enabled        *bool
}

// IntegrationStatus is the public, secret-safe representation returned by API endpoints.
type IntegrationStatus struct {
	CredentialSource  string         `json:"credential_source"`
	Provider          string         `json:"provider"`
	Configured        bool           `json:"configured"`
	Connected         bool           `json:"connected"`
	Enabled           bool           `json:"enabled"`
	Username          string         `json:"username"`
	APIKeyMasked      string         `json:"api_key_masked"`
	HasAPISecret      bool           `json:"has_api_secret"`
	HasAccessToken    bool           `json:"has_access_token"`
	HasRefreshToken   bool           `json:"has_refresh_token"`
	AccessTokenMasked string         `json:"access_token_masked"`
	TokenExpiresAt    *time.Time     `json:"token_expires_at,omitempty"`
	RedirectURI       string         `json:"redirect_uri,omitempty"`
	LastSyncAt        *time.Time     `json:"last_sync_at,omitempty"`
	LastError         string         `json:"last_error"`
	LastErrorCode     string         `json:"last_error_code,omitempty"`
	LastErrorParams   map[string]any `json:"last_error_params,omitempty"`
	UpdatedAt         *time.Time     `json:"updated_at,omitempty"`
}

// Status converts raw IntegrationConfig into a masked IntegrationStatus.
func (c IntegrationConfig) Status() IntegrationStatus {
	var configured, connected bool
	switch c.Provider {
	case ProviderMDBList:
		configured = c.APIKey != ""
		connected = c.APIKey != ""
	default: // trakt, simkl
		configured = c.APIKey != ""
		connected = c.APIKey != "" && c.AccessToken != ""
	}
	source := "none"
	if c.APIKey != "" {
		source = "user"
	}
	if c.server {
		source = "server"
		c.APIKey = ""
		c.APISecret = ""
	}
	var updatedAt *time.Time
	if !c.UpdatedAt.IsZero() {
		t := c.UpdatedAt
		updatedAt = &t
	}
	return IntegrationStatus{
		Provider:          c.Provider,
		CredentialSource:  source,
		Configured:        configured,
		Connected:         connected,
		Enabled:           c.Enabled,
		Username:          c.Username,
		APIKeyMasked:      MaskSecret(c.APIKey),
		HasAPISecret:      c.APISecret != "",
		HasAccessToken:    c.AccessToken != "",
		HasRefreshToken:   c.RefreshToken != "",
		AccessTokenMasked: MaskSecret(c.AccessToken),
		TokenExpiresAt:    c.TokenExpiresAt,
		RedirectURI:       c.RedirectURI,
		LastSyncAt:        c.LastSyncAt,
		LastError:         c.LastError,
		UpdatedAt:         updatedAt,
	}
}

// EmptyStatus returns the unconfigured status for a provider.
func EmptyStatus(provider string) IntegrationStatus {
	return IntegrationStatus{
		Provider:         provider,
		CredentialSource: "none",
		Enabled:          true,
	}
}

// OAuthStartResponse is returned when starting an OAuth2 authorization code flow.
type OAuthStartResponse struct {
	Provider     string `json:"provider"`
	AuthorizeURL string `json:"authorize_url"`
	RedirectURI  string `json:"redirect_uri"`
}

// OAuthTokenResponse holds tokens returned by an OAuth2 token exchange or refresh.
// All fields carry json:"-" so secrets can never be accidentally serialized.
type OAuthTokenResponse struct {
	AccessToken  string     `json:"-"`
	RefreshToken string     `json:"-"`
	TokenType    string     `json:"-"`
	ExpiresIn    int        `json:"-"`
	ExpiresAt    *time.Time `json:"-"`
}

// SyncSummary reports counts imported during one provider sync run.
type SyncSummary struct {
	changedSeries    map[string]ListItem
	Provider         string    `json:"provider"`
	Username         string    `json:"username,omitempty"`
	ContinueWatching int       `json:"continue_watching"`
	Watched          int       `json:"watched"`
	Watchlist        int       `json:"watchlist"`
	Collections      int       `json:"collections"`
	CollectionItems  int       `json:"collection_items"`
	SyncedAt         time.Time `json:"synced_at"`
}

// DeviceCodeResponse is returned when starting Trakt Device OAuth or SIMKL PIN linking.
type DeviceCodeResponse struct {
	Provider        string `json:"provider"`
	DeviceCode      string `json:"device_code,omitempty"`
	UserCode        string `json:"user_code"`
	VerificationURL string `json:"verification_url"`
	ExpiresIn       int    `json:"expires_in"`
	Interval        int    `json:"interval"`
}

// DevicePollResult is returned by polling Trakt Device Token or SIMKL PIN status.
// AccessToken, RefreshToken, and ExpiresAt carry json:"-" so they are never returned to clients.
type DevicePollResult struct {
	Lifetime     int        `json:"-"`
	Status       string     `json:"status"`
	AccessToken  string     `json:"-"`
	RefreshToken string     `json:"-"`
	ExpiresAt    *time.Time `json:"-"`
	Username     string     `json:"username,omitempty"`
	Message      string     `json:"message,omitempty"`
}

// ExternalList represents a custom collection returned by an external provider.
type ExternalList struct {
	ExternalID string
	Slug       string
	Name       string
	Items      []ListItem
}

// MaskSecret obscures a secret key or token while keeping a tiny non-sensitive
// prefix/suffix for user recognition. Empty input returns "".
func MaskSecret(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	n := len(s)
	if n <= 4 {
		return "****"
	}
	if n <= 8 {
		return s[:1] + "****" + s[n-1:]
	}
	return s[:2] + "******" + s[n-4:]
}

// SanitizeError scrubs any secret values from err and caps length so raw keys
// or query-string tokens can never leak into logs, DB rows, or API responses.
func SanitizeError(err error, secrets ...string) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	for _, sec := range secrets {
		sec = strings.TrimSpace(sec)
		if sec != "" {
			msg = strings.ReplaceAll(msg, sec, "[REDACTED]")
		}
	}
	if len(msg) > 400 {
		msg = msg[:400] + "..."
	}
	return msg
}

// Slugify produces a clean lowercase ASCII slug for a list name.
func Slugify(name string) string {
	replacer := strings.NewReplacer(
		"ğ", "g", "Ğ", "g",
		"ü", "u", "Ü", "u",
		"ş", "s", "Ş", "s",
		"ı", "i", "İ", "i",
		"ö", "o", "Ö", "o",
		"ç", "c", "Ç", "c",
	)
	s := strings.ToLower(replacer.Replace(strings.TrimSpace(name)))
	var b strings.Builder
	prevDash := false
	for _, r := range s {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
			prevDash = false
		case unicode.IsSpace(r) || r == '-' || r == '_' || r == '/' || r == '.':
			if !prevDash && b.Len() > 0 {
				b.WriteByte('-')
				prevDash = true
			}
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return "liste"
	}
	if len(out) > 64 {
		out = strings.TrimRight(out[:64], "-")
	}
	return out
}

// CanonicalMediaID builds a canonical catalogue media ID ("tmdb:<type>:<id>").
// Returns "" if mediaType is invalid or tmdbID <= 0.
func CanonicalMediaID(mediaType string, tmdbID int) string {
	mt, ok := catalog.ParseMediaType(mediaType)
	if !ok || tmdbID <= 0 {
		return ""
	}
	return catalog.ID{Type: mt, TMDBID: tmdbID}.String()
}

// catalogSeasonLimit mirrors the catalogue's own cap on how many seasons one
// Detail carries. A list that long may be cut short, so "no later season" in it
// proves nothing.
const catalogSeasonLimit = 30

// NextEpisodeState says how much is known about what follows a finished episode.
type NextEpisodeState int

const (
	// NextEpisodeUnknown: the catalogue could not answer. Any suggestion that comes
	// with it is a guess (episode + 1), or nil when there is nothing to count from.
	NextEpisodeUnknown NextEpisodeState = iota
	// NextEpisodeKnown: the catalogue lists the suggested episode.
	NextEpisodeKnown
	// NextEpisodeNone: the catalogue lists the watched episode and nothing after it.
	NextEpisodeNone
)

// ResolveNextEpisode finds the episode that follows a completed one, and says how
// far the answer can be trusted.
//
// The distinction matters to the continue-watching shelf: it drops a title only on
// NextEpisodeNone. That answer needs positive evidence — a season list that is
// present and not truncated, with the watched episode in it and no later episode.
// Anything less is NextEpisodeUnknown and the title stays: no metadata, a numbering
// the catalogue does not share (absolute anime episodes, an episode TMDB has not
// listed yet), or a row without a regular season and episode.
//
// A later season that lists no episodes is skipped. TMDB announces a season long
// before it has anything in it, and suggesting its first episode sends the viewer
// to a page that does not exist.
func ResolveNextEpisode(mediaType string, season, episode int, completed bool, seasons []catalog.Season) (*int, *int, NextEpisodeState) {
	if !completed || (mediaType != string(catalog.TypeSerie) && mediaType != string(catalog.TypeAnime)) {
		return nil, nil, NextEpisodeUnknown
	}
	if season <= 0 || episode <= 0 {
		return nil, nil, NextEpisodeUnknown
	}

	var currentSeason *catalog.Season
	for i := range seasons {
		if seasons[i].Number == season {
			currentSeason = &seasons[i]
			break
		}
	}
	if currentSeason == nil {
		ns, ne := season, episode+1
		return &ns, &ne, NextEpisodeUnknown
	}

	watchedListed := false
	nextEp := 0
	for _, ep := range currentSeason.Episodes {
		if ep.Number == episode {
			watchedListed = true
		}
		if ep.Number > episode && (nextEp == 0 || ep.Number < nextEp) {
			nextEp = ep.Number
		}
	}
	if nextEp > 0 {
		ns, ne := season, nextEp
		return &ns, &ne, NextEpisodeKnown
	}

	// Current season finished — look for the next one that has an episode in it.
	nextSeason, firstEp := 0, 0
	for i := range seasons {
		number := seasons[i].Number
		if number <= season || (nextSeason != 0 && number >= nextSeason) {
			continue
		}
		first := 0
		for _, ep := range seasons[i].Episodes {
			if ep.Number > 0 && (first == 0 || ep.Number < first) {
				first = ep.Number
			}
		}
		if first > 0 {
			nextSeason, firstEp = number, first
		}
	}
	if nextSeason > 0 {
		return &nextSeason, &firstEp, NextEpisodeKnown
	}

	if !watchedListed || len(seasons) >= catalogSeasonLimit {
		ns, ne := season, episode+1
		return &ns, &ne, NextEpisodeUnknown
	}
	return nil, nil, NextEpisodeNone
}

// NextEpisodeSuggestion is ResolveNextEpisode for a caller that only renders the
// suggestion and does not care whether it is a guess.
func NextEpisodeSuggestion(mediaType string, season, episode int, completed bool, seasons []catalog.Season) (*int, *int) {
	ns, ne, _ := ResolveNextEpisode(mediaType, season, episode, completed, seasons)
	return ns, ne
}

// readBoundedBody reads at most limit bytes from r.
func readBoundedBody(r io.Reader, limit int64) ([]byte, error) {
	if limit <= 0 {
		limit = maxExternalBodyBytes
	}
	return httputil.ReadBounded(r, limit)
}

// flexInt unmarshals JSON numbers OR numeric strings (e.g. "603" or 603) into int.
// SIMKL and MDBList occasionally emit TMDB IDs as strings.
type flexInt int

func (f *flexInt) UnmarshalJSON(b []byte) error {
	s := strings.TrimSpace(string(b))
	if s == "" || s == "null" || s == `""` {
		*f = 0
		return nil
	}
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		var str string
		if err := json.Unmarshal(b, &str); err != nil {
			return err
		}
		str = strings.TrimSpace(str)
		if str == "" {
			*f = 0
			return nil
		}
		n, err := strconv.Atoi(str)
		if err != nil {
			*f = 0
			return nil
		}
		*f = flexInt(n)
		return nil
	}
	var n int
	if err := json.Unmarshal(b, &n); err != nil {
		// Handle float JSON numbers gracefully if any upstream sends 603.0.
		var fl float64
		if ferr := json.Unmarshal(b, &fl); ferr == nil {
			*f = flexInt(int(fl))
			return nil
		}
		return err
	}
	*f = flexInt(n)
	return nil
}
