// This file is one manifest's round trip: fetch, decide, parse, store.
//
// There is deliberately no SyncAll and no goroutine here. The 24-hour loop is a
// later task, and the split is what makes this testable without a clock: every
// instant SyncOne uses arrives as a parameter or from the Store's clock, and one
// call touches exactly one manifest.
package manifests

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jmoiron/sqlx"

	"geekmovievault/internal/config"
)

// ErrNoManifestURL is returned by SyncOne for an entry with no URL. It is a
// sentinel so a caller can tell a row that cannot work from a host that did not
// answer, without a second lookup.
var ErrNoManifestURL = errors.New("manifest has no URL")

// Syncer runs one manifest at a time against a Store.
type Syncer struct {
	fetcher *Fetcher
	store   *Store
	now     func() time.Time
}

// NewStore builds a Store whose retry schedule is computed from the given clock.
// The default is the wall clock; only tests pass WithClock.
func NewStore(db *sqlx.DB, opts ...Option) *Store {
	o := options{}
	for _, opt := range opts {
		opt(&o)
	}
	return &Store{DB: db, now: o.now}
}

// NewSyncer builds a Syncer from a config, a store and the shared options.
//
// One instant drives both components, and it is whichever side supplied one. The
// Syncer decides when the next check is (now + 24 h, passed to MarkResult) and the
// Store records when an attempt happened (last_checked_at, last_ok_at, and the failure
// ladder's next_check_at). If those two came from different clocks — a frozen one on
// the store and the wall clock on the syncer, or the reverse — a manifest would be
// stamped "checked now" and scheduled a day out from a different "now", and the panel
// would show a next check that is not 24 hours after the last one. The store may be
// shared with other callers — the admin API's own sync button — so the clock has to
// live on it.
//
// Both directions of the wiring follow from that. A clock supplied here is installed on
// the store, so the store stamps what this syncer schedules. No clock supplied here
// means the store's own clock is the instant in play, and the syncer adopts it rather
// than falling back to the wall clock — the store was built by NewStore, possibly with
// WithClock, and its choice is the one that must win. Assigning the nil option over the
// store instead (an earlier version) silently reset a caller's frozen clock to the wall
// clock: both halves still agreed in the end, but neither agreed with the caller.
func NewSyncer(cfg *config.Config, store *Store, opts ...Option) *Syncer {
	o := options{}
	for _, opt := range opts {
		opt(&o)
	}
	if store != nil {
		if o.now != nil {
			store.now = o.now
		} else {
			o.now = store.now
		}
	}
	return &Syncer{
		fetcher: NewFetcher(cfg, opts...),
		store:   store,
		now:     o.now,
	}
}

// now returns the syncer's clock.
//
// It defaults to the wall clock only when nothing supplied one: NewStore leaves
// store.now nil in the same case, and NewSyncer adopts whatever the store has, so this
// fallback and the store's read the same clock. They are two time.Now() calls, not
// one shared instant, and the distinction matters — the guarantee is that a
// deployment reaches for the same source of time on both sides, not that every
// timestamp in a sync is byte-identical. A syncer built with a store that has a clock
// never reaches it.
func (s *Syncer) clock() time.Time {
	if s.now == nil {
		return time.Now().UTC()
	}
	return s.now().UTC()
}

// SyncResult is what one SyncOne did, for the admin API's "sync now" response.
//
// Err is the failure the manifest now carries. It is also returned from SyncOne
// itself, so a caller can either log the result or check the error; having the
// value carry it means the per-manifest detail survives a caller that chooses to
// log rather than return.
type SyncResult struct {
	ManifestID  string
	NotModified bool
	Providers   []ProviderRow
	Catalogs    []CatalogRow
	Err         error
}

// SyncOne brings one manifest up to date.
//
// The sequence, and what each branch is protecting:
//
//   - a 304 means nothing changed, so the manifest is marked OK and its rows are
//     left exactly as they are. Re-parsing is not possible anyway — a 304 has no
//     body — and replacing rows from an empty parse would delete the pool.
//   - a parse failure is a FAILURE, not an empty manifest: it takes the same
//     backoff as a network failure and it does NOT touch manifest_providers or
//     manifest_catalogs. A manifest endpoint that starts answering with a
//     Cloudflare HTML page keeps its last known providers, so playback keeps
//     working on data that was correct an hour ago. The alternative — clearing
//     rows on every failed parse — turns one bad minute upstream into an empty
//     provider pool for the whole vault.
//   - a successful parse replaces both row sets before MarkResult(ok), so a crash
//     between them leaves the manifest marked as failing rather than as freshly
//     synced with half the rows.
//
// The error text stored in last_check is capped: it is rendered in the panel, and
// an upstream that answers with a megabyte of HTML would otherwise be copied into
// the column and back out into the JSON response.
func (s *Syncer) SyncOne(ctx context.Context, e Entry) (SyncResult, error) {
	result := SyncResult{ManifestID: e.ID}

	if e.URL == "" {
		result.Err = ErrNoManifestURL
		return result, fmt.Errorf("manifests: sync %s: %w", e.ID, ErrNoManifestURL)
	}
	if s.store == nil {
		return result, errors.New("manifests: sync: no store")
	}

	body, etag, notModified, err := s.fetcher.Fetch(ctx, e.URL, e.ETag)
	if err != nil {
		return s.fail(ctx, e, result, err)
	}
	if notModified {
		result.NotModified = true
		if err := s.store.MarkResult(ctx, e.ID, true, "", s.clock().Add(successInterval)); err != nil {
			result.Err = err
			return result, err
		}
		return result, nil
	}

	parsed, err := Parse(body, e.URL)
	if err != nil {
		return s.fail(ctx, e, result, err)
	}
	parsed.ETag = etag
	parsed.SHA256 = Digest(body)

	providers := providerRows(e.ID, parsed.Providers)
	catalogs := catalogRows(e.ID, parsed.Catalogs)

	// Carry forward the columns a parse cannot produce. Both row sets are replaced
	// wholesale below, and the columns that come from somewhere other than the
	// manifest would otherwise be reset on every sync:
	//
	//   - sha256/size_bytes/hooks/loaded/load_error are measured by the sidecar when
	//     it loads a bundle. Losing sha256 is a security regression, not an
	//     inconvenience: the plan's supply-chain gate is "the digest the first load
	//     recorded must match what is downloaded now", and a sync that blanked it
	//     would re-arm that gate to accept whatever arrives next.
	//   - catalogs.enabled is the operator's toggle. A daily sync that turned every
	//     catalogue back on would undo the panel on a schedule.
	if err := s.preserveRuntimeState(ctx, e.ID, providers, catalogs); err != nil {
		// Through fail, not a bare return: this is a real failure, and a manifest that
		// returns without touching consecutive_failures/next_check_at stays due, so Due
		// would hand it back on every pass — the hot retry loop fail's own comment
		// warns about, at one database read per iteration.
		return s.fail(ctx, e, result, err)
	}

	// One transaction for both row sets, so a manifest never has the new providers
	// beside the old catalogs.
	if err := s.store.replace(ctx, e.ID, &providers, &catalogs); err != nil {
		return s.fail(ctx, e, result, err)
	}

	// RecordParse runs AFTER the rows, and the order is load-bearing. The ETag and
	// the digest are what make the next fetch return 304 — "nothing changed, keep what
	// you have". Storing them before the rows would mean that if replacing the rows
	// failed, the next attempt would get a 304 and treat the manifest as healthy while
	// its rows were never written, so the empty pool would become permanent and
	// invisible. After the rows, a failed replace leaves the old ETag in place and the
	// body is fetched and parsed again — the retry does the work.
	if err := s.store.RecordParse(ctx, e.ID, parsed); err != nil {
		// Same reasoning as the preserveRuntimeState branch: reschedule it, or it is due
		// again immediately and the body is re-downloaded on every pass.
		return s.fail(ctx, e, result, err)
	}

	if err := s.store.MarkResult(ctx, e.ID, true, "", s.clock().Add(successInterval)); err != nil {
		result.Err = err
		return result, err
	}

	result.Providers = providers
	result.Catalogs = catalogs
	return result, nil
}

// preserveRuntimeState copies the columns a manifest parse cannot know into the rows
// about to be written.
//
// It is a read of the CURRENT rows followed by a merge in memory, rather than a
// smarter SQL "replace only the manifest-owned columns": the replace is
// delete-then-insert, so at the moment of the merge the old rows are still there to
// be read and the new ones are plain Go values. Doing it in SQL would mean an upsert
// plus a targeted delete of the ids that disappeared — the same three statements, in
// a form where the delete and the upsert can disagree.
func (s *Syncer) preserveRuntimeState(ctx context.Context, manifestID string, providers []ProviderRow, catalogs []CatalogRow) error {
	oldProviders, err := s.store.ListProviders(ctx, manifestID)
	if err != nil {
		return fmt.Errorf("manifests: sync %s: read existing providers: %w", manifestID, err)
	}
	byID := make(map[string]ProviderRow, len(oldProviders))
	for _, row := range oldProviders {
		byID[row.ProviderID] = row
	}
	for i := range providers {
		old, ok := byID[providers[i].ProviderID]
		if !ok {
			continue
		}
		providers[i].SHA256 = old.SHA256
		providers[i].SizeBytes = old.SizeBytes
		providers[i].Hooks = old.Hooks
		providers[i].Loaded = old.Loaded
		providers[i].LoadError = old.LoadError
		providers[i].Disabled = old.Disabled
	}

	oldCatalogs, err := s.store.ListCatalogs(ctx, manifestID)
	if err != nil {
		return fmt.Errorf("manifests: sync %s: read existing catalogs: %w", manifestID, err)
	}
	// Keyed by id and type, the table's primary key: the same catalogue id can exist
	// under two media types (a "top" catalogue can be both a film and a series
	// shelf), and they are two independent toggles.
	type catalogKey struct{ id, mediaType string }
	type catalogPrefs struct {
		enabled   bool
		homeOrder int
	}
	prefs := make(map[catalogKey]catalogPrefs, len(oldCatalogs))
	for _, row := range oldCatalogs {
		prefs[catalogKey{row.CatalogID, row.Type}] = catalogPrefs{
			enabled:   row.Enabled,
			homeOrder: row.HomeOrder,
		}
	}
	for i := range catalogs {
		if prev, ok := prefs[catalogKey{catalogs[i].CatalogID, catalogs[i].Type}]; ok {
			catalogs[i].Enabled = prev.enabled
			catalogs[i].HomeOrder = prev.homeOrder
		}
	}
	return nil
}

// fail records a failed attempt with the retry ladder and returns the error.
//
// The next check time passed here is the SUCCESS interval and is ignored on the
// failure path — the store schedules from its own clock and the failure count it
// increments, because a caller computing the delay from the Entry it happened to hold
// would race another writer and could restart a ladder it had already climbed.
//
// MarkResult's own error is not discarded: if the bookkeeping write fails the caller
// must know the manifest was not rescheduled, or the scheduler would retry it
// immediately, forever.
func (s *Syncer) fail(ctx context.Context, e Entry, result SyncResult, cause error) (SyncResult, error) {
	text := truncateError(cause, maxStoredErrorBytes)
	result.Err = cause
	next := s.clock().Add(successInterval)
	if err := s.store.MarkResult(ctx, e.ID, false, text, next); err != nil {
		return result, errors.Join(cause, fmt.Errorf("manifests: record failure of %s: %w", e.ID, err))
	}
	return result, cause
}

// maxStoredErrorBytes bounds last_error. The panel renders it in one cell and the
// admin API returns it in every list response, so a long upstream body must not
// become a long-lived column value; 512 bytes is several times the longest real
// cause ("HTTP 403 " + a Cloudflare title).
const maxStoredErrorBytes = 512

// truncateError renders err for storage, capped at limit bytes on a rune boundary
// so the stored value stays valid UTF-8.
func truncateError(err error, limit int) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	if len(msg) <= limit {
		return msg
	}
	cut := limit
	for cut > 0 && !utf8Boundary(msg, cut) {
		cut--
	}
	return msg[:cut] + "…"
}

// utf8Boundary reports whether i is a valid split point in s: the byte at i is not
// a continuation byte.
func utf8Boundary(s string, i int) bool {
	return i >= len(s) || s[i]&0xC0 != 0x80
}

// providerRows converts parsed providers into their table rows for one manifest.
func providerRows(manifestID string, providers []Provider) []ProviderRow {
	rows := make([]ProviderRow, 0, len(providers))
	for _, p := range providers {
		rows = append(rows, ProviderRow{
			ManifestID: manifestID,
			ProviderID: p.ID,
			Name:       p.Name,
			Filename:   p.Filename,
			Categories: p.Categories,
			Formats:    p.Formats,
			// sha256, size_bytes, hooks and loaded are measured by the sidecar when
			// it loads the bundle. Writing anything here would be a claim this
			// process cannot make: it never downloads a bundle.
		})
	}
	return rows
}

// catalogRows converts parsed catalogs into their table rows for one manifest.
func catalogRows(manifestID string, catalogs []Catalog) []CatalogRow {
	rows := make([]CatalogRow, 0, len(catalogs))
	for _, c := range catalogs {
		rows = append(rows, CatalogRow{
			ManifestID: manifestID,
			CatalogID:  c.ID,
			Type:       c.Type,
			Name:       c.Name,
			Via:        c.Via,
			Extra:      c.Extra,
			Owner:      c.Owner,
			// Default on for a catalogue the vault has not seen before; preserveRuntimeState
			// keeps whatever the panel last chose for one it has.
			Enabled: true,
		})
	}
	return rows
}
