// This file is the SQLite half of the package: the manifests, the rows a parse
// produced, and the retry schedule.
//
// Two shapes of type live here, and the difference is deliberate. Entry is one
// row of `manifests` with Go types in it (bool, *time.Time, string id), because
// it is what the admin API serialises and the scheduler reads. ProviderRow and
// CatalogRow mirror their table's columns instead, because they are what a parse
// turns into and what the sidecar sync consumes; only the JSON-encoded columns
// (categories, formats, hooks, extra_json) are given typed fields, so no caller
// ever touches the encoding.
//
// Time is stored as a UTC string in dbTimeLayout and every comparison wraps both
// sides in SQLite's datetime(), which normalises the offset. Two reasons the
// formats cannot be left to the driver: go-sqlite3 binds a time.Time with its
// numeric offset, CURRENT_TIMESTAMP writes an offset-less string, and comparing
// those two as text is off by the offset — five hours of "not due yet" on a
// DATETIME column for a deployment east of UTC; and a scheduled value computed in
// SQL with datetime(?, '+1 hour') comes back without fractional seconds, so a
// reader that assumed nanoseconds would fail on exactly the rows the scheduler
// wrote.
package manifests

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jmoiron/sqlx"
)

const (
	// successInterval is how long a successful sync keeps a manifest out of the
	// queue. 24 h is the product requirement (one re-check a day), not a retry.
	//
	// The FAILURE ladder (1 h, then 6 h, then 24 h for every later failure) is not a
	// constant here: it exists once, as the CASE inside MarkResult's UPDATE, and it is
	// pinned by TestMarkResultBacksOff. A second Go copy of the same three numbers
	// would be a thing to keep in step with SQL that has no compile-time link to it —
	// and the copy with no caller is the one that drifts.
	successInterval = 24 * time.Hour

	// dbTimeLayout is how every timestamp this package writes is formatted: UTC,
	// fixed width, no zone suffix. The suffix is what would make two rows compare
	// wrongly as text, and the width is what keeps a value this package wrote
	// distinguishable from one CURRENT_TIMESTAMP wrote.
	dbTimeLayout = "2006-01-02 15:04:05.000000000"
)

// Store is the manifests tables.
//
// now is the clock the retry schedule is computed from. It is a field rather than
// a parameter of MarkResult so that the production call sites cannot each pass
// their own idea of the time and a test can drive the ladder in microseconds. A
// zero Store (a plain struct literal) uses the wall clock.
type Store struct {
	DB *sqlx.DB

	now func() time.Time
}

// clock returns the store's clock, defaulting to the wall clock.
func (s *Store) clock() time.Time {
	if s.now == nil {
		return time.Now().UTC()
	}
	return s.now().UTC()
}

// entryColumns is the one column list, so a read and a write cannot drift.
const entryColumns = `id, url, label, enabled, sort_order,
	has_catalogs, has_scrapers, has_http_streams, has_subtitles,
	etag, last_sha256, last_checked_at, last_ok_at, last_error,
	consecutive_failures, next_check_at, auto_approve_hashes`

// entryRow is the scan target for entryColumns. The id is an INTEGER in the
// schema and a string in Entry, so it is scanned as an int and formatted here
// rather than relying on SQLite's affinity rules to convert a string comparison.
type entryRow struct {
	ID                  int64      `db:"id"`
	URL                 string     `db:"url"`
	Label               string     `db:"label"`
	Enabled             bool       `db:"enabled"`
	SortOrder           int        `db:"sort_order"`
	HasCatalogs         bool       `db:"has_catalogs"`
	HasScrapers         bool       `db:"has_scrapers"`
	HasHTTPStreams      bool       `db:"has_http_streams"`
	HasSubtitles        bool       `db:"has_subtitles"`
	ETag                string     `db:"etag"`
	LastSHA256          string     `db:"last_sha256"`
	LastCheckedAt       *time.Time `db:"last_checked_at"`
	LastOKAt            *time.Time `db:"last_ok_at"`
	LastError           string     `db:"last_error"`
	ConsecutiveFailures int        `db:"consecutive_failures"`
	NextCheckAt         *time.Time `db:"next_check_at"`
	AutoApproveHashes   bool       `db:"auto_approve_hashes"`
}

func (r entryRow) entry() Entry {
	return Entry{
		ID:                  strconv.FormatInt(r.ID, 10),
		URL:                 r.URL,
		Label:               r.Label,
		Enabled:             r.Enabled,
		SortOrder:           r.SortOrder,
		HasCatalogs:         r.HasCatalogs,
		HasScrapers:         r.HasScrapers,
		HasHTTPStreams:      r.HasHTTPStreams,
		HasSubtitles:        r.HasSubtitles,
		ETag:                r.ETag,
		LastSHA256:          r.LastSHA256,
		LastCheckedAt:       r.LastCheckedAt,
		LastOKAt:            r.LastOKAt,
		LastError:           r.LastError,
		ConsecutiveFailures: r.ConsecutiveFailures,
		NextCheckAt:         r.NextCheckAt,
		AutoApproveHashes:   r.AutoApproveHashes,
	}
}

// List returns every manifest in panel order.
func (s *Store) List(ctx context.Context) ([]Entry, error) {
	var rows []entryRow
	if err := s.DB.SelectContext(ctx, &rows,
		`SELECT `+entryColumns+` FROM manifests ORDER BY sort_order, id`); err != nil {
		return nil, fmt.Errorf("manifests: list: %w", err)
	}
	out := make([]Entry, 0, len(rows))
	for _, row := range rows {
		out = append(out, row.entry())
	}
	return out, nil
}

// Get returns one manifest. The second result is false when there is no such row,
// which is not an error: the admin API answers 404 from it.
//
// A non-numeric id returns false without querying. SQLite would compare an INTEGER
// column against the text happily (and match nothing), but an id the schema cannot
// represent is a caller bug, and "no such manifest" is the truthful answer that
// does not depend on affinity.
func (s *Store) Get(ctx context.Context, id string) (Entry, bool, error) {
	n, ok := parseID(id)
	if !ok {
		return Entry{}, false, nil
	}
	var row entryRow
	err := s.DB.GetContext(ctx, &row, `SELECT `+entryColumns+` FROM manifests WHERE id = ?`, n)
	if errors.Is(err, sql.ErrNoRows) {
		return Entry{}, false, nil
	}
	if err != nil {
		return Entry{}, false, fmt.Errorf("manifests: get %s: %w", id, err)
	}
	return row.entry(), true, nil
}

// Upsert inserts or updates a manifest keyed by URL, and returns the stored row.
//
// Only the operator-editable columns (url, label, enabled, sort_order) are
// written. The sync state — etag, last_sha256, the three capability flags, the
// failure count — belongs to RecordParse and MarkResult, and an admin edit that
// carried the whole Entry back would let a stale panel tab reset a failure counter
// or claim capabilities the last parse did not find.
//
// A URL change is therefore not an update: the URL is the key, so editing it in
// the panel is a delete plus an add, and the panel has to say so. Treating it as an
// update would either lose the old row's state silently or collide with the UNIQUE
// constraint, depending on which row was found first.
func (s *Store) Upsert(ctx context.Context, e Entry) (Entry, error) {
	// Upsert OWNS the key (the row is keyed by URL), so it normalises the key:
	// surrounding whitespace is not part of a URL, and a key with a trailing space
	// is a different row from the same address without it. The value stored is the
	// trimmed one, so a row written here always has a URL the fetcher can parse.
	// Nothing else is touched — the path, the percent-escapes and the query stay
	// byte-exact, because a manifest's path is case- and percent-significant.
	url := strings.TrimSpace(e.URL)
	if url == "" {
		return Entry{}, errors.New("manifests: upsert: empty URL")
	}

	var existing entryRow
	err := s.DB.GetContext(ctx, &existing, `SELECT `+entryColumns+` FROM manifests WHERE url = ?`, url)
	switch {
	case err == nil:
		if _, err := s.DB.ExecContext(ctx,
			`UPDATE manifests SET label = ?, enabled = ?, sort_order = ? WHERE id = ?`,
			e.Label, e.Enabled, e.SortOrder, existing.ID); err != nil {
			return Entry{}, fmt.Errorf("manifests: update %d: %w", existing.ID, err)
		}
		return s.mustGet(ctx, strconv.FormatInt(existing.ID, 10))
	case errors.Is(err, sql.ErrNoRows):
		// sort_order defaults to 0 in the schema, which would put a new row ahead of
		// the four seeds (10..40). A manifest the operator just added belongs after
		// them unless they said otherwise.
		sortOrder := e.SortOrder
		if sortOrder == 0 {
			var max sql.NullInt64
			if err := s.DB.GetContext(ctx, &max, `SELECT MAX(sort_order) FROM manifests`); err != nil {
				return Entry{}, fmt.Errorf("manifests: upsert %s: read sort order: %w", redactURL(url), err)
			}
			if max.Valid {
				sortOrder = int(max.Int64) + 10
			} else {
				sortOrder = 10
			}
		}
		res, err := s.DB.ExecContext(ctx,
			`INSERT INTO manifests (url, label, enabled, sort_order) VALUES (?, ?, ?, ?)`,
			url, e.Label, e.Enabled, sortOrder)
		if err != nil {
			return Entry{}, fmt.Errorf("manifests: insert %s: %w", redactURL(url), err)
		}
		id, err := res.LastInsertId()
		if err != nil {
			return Entry{}, fmt.Errorf("manifests: insert %s: read id: %w", redactURL(url), err)
		}
		return s.mustGet(ctx, strconv.FormatInt(id, 10))
	default:
		return Entry{}, fmt.Errorf("manifests: upsert %s: %w", redactURL(url), err)
	}
}

// Update writes the operator-editable columns of ONE manifest, identified by id.
//
// It takes no URL, and that is the point rather than an omission. Identity here is
// the id — the row the panel selected — not a value re-derived from the field being
// edited. An update that looked the row up by URL would change which row it writes
// the moment the stored key and the value it was handed disagree, and they do
// disagree for every row written before Upsert learned to trim: Upsert trims its
// argument, misses the padded key, and INSERTs a second row for the same address.
// A caller cannot reach that path through this method, because it has no URL to
// normalise. Do not "unify" Update with Upsert; they answer different questions.
//
// Only label, enabled and sort_order are written, for the reason Upsert's comment
// gives: the sync state belongs to RecordParse and MarkResult.
//
// A row that vanishes between the handler's read and this write is an error, never
// a resurrecting insert (mustGet's "disappeared after it was written"). The handler
// has already answered 404 for a missing row; a disappearance after that is a race,
// and silently re-creating the row under a new id is the same bug in a narrower
// window.
func (s *Store) Update(ctx context.Context, id string, e Entry) (Entry, error) {
	n, ok := parseID(id)
	if !ok {
		return Entry{}, fmt.Errorf("manifests: update %q: not a manifest id", id)
	}
	if _, err := s.DB.ExecContext(ctx,
		`UPDATE manifests SET label = ?, enabled = ?, sort_order = ? WHERE id = ?`,
		e.Label, e.Enabled, e.SortOrder, n); err != nil {
		return Entry{}, fmt.Errorf("manifests: update %s: %w", id, err)
	}
	return s.mustGet(ctx, id)
}

// mustGet reads a row that was just written. A failure here means the row vanished
// between the write and the read, which is a real error and not a miss.
func (s *Store) mustGet(ctx context.Context, id string) (Entry, error) {
	e, ok, err := s.Get(ctx, id)
	if err != nil {
		return Entry{}, err
	}
	if !ok {
		return Entry{}, fmt.Errorf("manifests: manifest %s disappeared after it was written", id)
	}
	return e, nil
}

// Delete removes a manifest and, through the ON DELETE CASCADE in the schema, its
// providers and catalogs.
//
// A missing row is not an error: the panel's delete button is idempotent, and
// "already gone" is the outcome the caller wanted. The cascade needs foreign keys
// on; database.Open sets _foreign_keys=ON on every pooled connection.
func (s *Store) Delete(ctx context.Context, id string) error {
	n, ok := parseID(id)
	if !ok {
		return nil
	}
	if _, err := s.DB.ExecContext(ctx, `DELETE FROM manifests WHERE id = ?`, n); err != nil {
		return fmt.Errorf("manifests: delete %s: %w", id, err)
	}
	return nil
}

// Due returns the enabled manifests whose next check is at or before now, oldest
// first, capped at limit.
//
// A NULL next_check_at means "never checked", which is due: the four seeded rows
// start that way so the first sync after a deploy populates them.
//
// A limit of zero or less means "no bound" rather than "nothing". The scheduler
// will pass a positive number, but "0 rows due" and "0 means all" both read
// plausibly from a call site, and silently returning nothing is the failure nobody
// debugged.
func (s *Store) Due(ctx context.Context, now time.Time, limit int) ([]Entry, error) {
	query := `SELECT ` + entryColumns + ` FROM manifests
		WHERE enabled = 1
		  AND (next_check_at IS NULL OR datetime(next_check_at) <= datetime(?))
		ORDER BY sort_order, id`
	args := []any{formatDBTime(now)}
	if limit > 0 {
		query += ` LIMIT ?`
		args = append(args, limit)
	}

	var rows []entryRow
	if err := s.DB.SelectContext(ctx, &rows, query, args...); err != nil {
		return nil, fmt.Errorf("manifests: due: %w", err)
	}
	out := make([]Entry, 0, len(rows))
	for _, row := range rows {
		out = append(out, row.entry())
	}
	return out, nil
}

// ProviderRow is one row of manifest_providers.
//
// Categories, Formats and Hooks are typed slices even though the columns hold JSON:
// the encoding is this file's business, and a caller that had to marshal its own
// JSON would eventually write invalid JSON into a column nothing validates.
type ProviderRow struct {
	ManifestID string   `db:"manifest_id" json:"manifest_id"`
	ProviderID string   `db:"provider_id" json:"provider_id"`
	Name       string   `db:"name"        json:"name"`
	Filename   string   `db:"filename"    json:"filename"`
	Categories []string `db:"categories"  json:"categories"`
	Formats    []string `db:"formats"     json:"formats"`
	SHA256     string   `db:"sha256"      json:"sha256"`
	SizeBytes  int64    `db:"size_bytes"  json:"size_bytes"`
	Hooks      []string `db:"hooks"       json:"hooks"`
	Loaded     bool     `db:"loaded"      json:"loaded"`
	LoadError  string   `db:"load_error"  json:"load_error"`
	// Disabled is true when an operator has switched this individual provider off.
	// Storing the inverse of the SQLite `enabled` column keeps the Go zero value
	// enabled by default so callers constructing a ProviderRow literal without
	// setting it produce an enabled row.
	Disabled bool `db:"-" json:"disabled"`
}

// CatalogRow is one row of manifest_catalogs.
//
// Extra is the manifest's extra[] array verbatim, because its shape is
// per-catalogue and the catalogue client only has to put it back on the wire.
type CatalogRow struct {
	ManifestID string `db:"manifest_id" json:"manifest_id"`
	CatalogID  string `db:"catalog_id"  json:"catalog_id"`
	Type       string `db:"type"        json:"type"`
	Name       string `db:"name"        json:"name"`
	Via        string `db:"via"         json:"via"`
	Extra      []byte `db:"extra_json"  json:"extra"`
	Enabled    bool   `db:"enabled"     json:"enabled"`
	// Owner is the id of the scraper that declared a `via:"bundle"` catalogue:
	// only that bundle can answer it, so it is the sidecar key the shelf builder
	// must use. Empty for a root catalogue, which the manifest serves itself.
	Owner string `db:"owner" json:"owner"`
	// HomeOrder pins a catalogue to an explicit homepage shelf slot across all
	// manifests when > 0 (smaller numbers appear first); 0 uses manifest order.
	HomeOrder int `db:"home_order" json:"home_order"`
}

// providerRowDB is the scan target: the JSON columns as the TEXT SQLite stores.
type providerRowDB struct {
	ManifestID string `db:"manifest_id"`
	ProviderID string `db:"provider_id"`
	Name       string `db:"name"`
	Filename   string `db:"filename"`
	Categories string `db:"categories"`
	Formats    string `db:"formats"`
	SHA256     string `db:"sha256"`
	SizeBytes  int64  `db:"size_bytes"`
	Hooks      string `db:"hooks"`
	Loaded     bool   `db:"loaded"`
	LoadError  string `db:"load_error"`
	Enabled    bool   `db:"enabled"`
}

type catalogRowDB struct {
	ManifestID string `db:"manifest_id"`
	CatalogID  string `db:"catalog_id"`
	Type       string `db:"type"`
	Name       string `db:"name"`
	Via        string `db:"via"`
	Extra      string `db:"extra_json"`
	Enabled    bool   `db:"enabled"`
	Owner      string `db:"owner"`
	HomeOrder  int    `db:"home_order"`
}

// ListProviders returns the providers of one manifest, in id order so two reads of
// one manifest produce the same list.
func (s *Store) ListProviders(ctx context.Context, manifestID string) ([]ProviderRow, error) {
	n, ok := parseID(manifestID)
	if !ok {
		return nil, nil
	}
	var rows []providerRowDB
	if err := s.DB.SelectContext(ctx, &rows,
		`SELECT manifest_id, provider_id, name, filename, categories, formats,
		        sha256, size_bytes, hooks, loaded, load_error, enabled
		   FROM manifest_providers WHERE manifest_id = ? ORDER BY provider_id`, n); err != nil {
		return nil, fmt.Errorf("manifests: list providers of %s: %w", manifestID, err)
	}

	out := make([]ProviderRow, 0, len(rows))
	for _, row := range rows {
		categories, err := decodeStringList(row.Categories)
		if err != nil {
			return nil, fmt.Errorf("manifests: provider %s of %s: categories: %w", row.ProviderID, manifestID, err)
		}
		formats, err := decodeStringList(row.Formats)
		if err != nil {
			return nil, fmt.Errorf("manifests: provider %s of %s: formats: %w", row.ProviderID, manifestID, err)
		}
		hooks, err := decodeStringList(row.Hooks)
		if err != nil {
			return nil, fmt.Errorf("manifests: provider %s of %s: hooks: %w", row.ProviderID, manifestID, err)
		}
		out = append(out, ProviderRow{
			ManifestID: row.ManifestID,
			ProviderID: row.ProviderID,
			Name:       row.Name,
			Filename:   row.Filename,
			Categories: categories,
			Formats:    formats,
			SHA256:     row.SHA256,
			SizeBytes:  row.SizeBytes,
			Hooks:      hooks,
			Loaded:     row.Loaded,
			LoadError:  row.LoadError,
			Disabled:   !row.Enabled,
		})
	}
	return out, nil
}

func (s *Store) legacyProviderOrder(ctx context.Context, mediaType string) ([]string, error) {
	if mediaType == "" {
		return nil, fmt.Errorf("manifests: provider order: media type is empty")
	}
	var keys []string
	if err := s.DB.SelectContext(ctx, &keys,
		`SELECT provider_key FROM provider_stats
		  WHERE media_type = ?
		  ORDER BY
		    CASE
		      WHEN attempts >= 3 AND successes = 0 THEN 2
		      WHEN prior_rank < 1000 THEN 0
		      WHEN successes > 0 THEN 0
		      ELSE 1
		    END,
		    CASE WHEN prior_rank < 1000 THEN prior_rank ELSE 500 END,
		    CASE WHEN attempts > 0 THEN -(successes * 100 / attempts) ELSE 0 END,
		    provider_key`, mediaType); err != nil {
		return nil, fmt.Errorf("manifests: provider order for %q: %w", mediaType, err)
	}
	return keys, nil
}

// ListCatalogs returns the catalogs of one manifest in manifest declaration
// order (SQLite rowid order as inserted by ReplaceCatalogs).
func (s *Store) ListCatalogs(ctx context.Context, manifestID string) ([]CatalogRow, error) {
	n, ok := parseID(manifestID)
	if !ok {
		return nil, nil
	}
	var rows []catalogRowDB
	if err := s.DB.SelectContext(ctx, &rows,
		`SELECT manifest_id, catalog_id, type, name, via, extra_json, enabled, owner, home_order
		   FROM manifest_catalogs WHERE manifest_id = ?
		  ORDER BY rowid`, n); err != nil {
		return nil, fmt.Errorf("manifests: list catalogs of %s: %w", manifestID, err)
	}

	out := make([]CatalogRow, 0, len(rows))
	for _, row := range rows {
		extra := []byte(row.Extra)
		if len(extra) == 0 {
			extra = []byte("[]")
		}
		out = append(out, CatalogRow{
			ManifestID: row.ManifestID,
			CatalogID:  row.CatalogID,
			Type:       row.Type,
			Name:       row.Name,
			Via:        row.Via,
			Extra:      extra,
			Enabled:    row.Enabled,
			Owner:      row.Owner,
			HomeOrder:  row.HomeOrder,
		})
	}
	return out, nil
}

// ReplaceProviders replaces a manifest's provider rows wholesale.
//
// ReplaceProviders(ctx, id, nil) and ReplaceProviders(ctx, id, []ProviderRow{})
// mean the SAME thing — empty the table — and that is a deliberate change from the
// first draft, which treated nil as "do not touch this table". The two spellings of
// one intent are a trap: a caller holding a nil slice because a parse found nothing
// would silently leave the previous provider set in place, and the manifest would
// look synced while offering a pool its own document no longer declares. "Replace"
// is the whole contract, so an empty argument empties.
//
// Delete-then-insert inside one transaction, not an upsert per row: a manifest that
// drops a scraper must not leave its row behind, and an upsert set cannot express
// "this provider is gone". The transaction is what makes the delete and the insert
// one visible state — without it a concurrent read between the two statements sees
// a manifest with no providers at all, and the panel would show "0 providers" for
// something that is merely mid-sync.
func (s *Store) ReplaceProviders(ctx context.Context, manifestID string, rows []ProviderRow) error {
	return s.replace(ctx, manifestID, &rows, nil)
}

// ReplaceCatalogs replaces a manifest's catalog rows wholesale. Empty means empty,
// for the same reason as ReplaceProviders.
func (s *Store) ReplaceCatalogs(ctx context.Context, manifestID string, rows []CatalogRow) error {
	return s.replace(ctx, manifestID, nil, &rows)
}

// replace writes both row sets in one transaction. A nil POINTER means "this table
// is not part of this call" — that is how SyncOne passes both at once while the two
// exported methods each pass one; a pointer to an empty slice means "empty it". The
// distinction is on the pointer, not on nil-ness of the slice, precisely so the
// exported contract can be "empty replaces, always".
func (s *Store) replace(ctx context.Context, manifestID string, providers *[]ProviderRow, catalogs *[]CatalogRow) error {
	n, ok := parseID(manifestID)
	if !ok {
		return fmt.Errorf("manifests: replace rows of %q: not a manifest id", manifestID)
	}
	tx, err := s.DB.BeginTxx(ctx, nil)
	if err != nil {
		return fmt.Errorf("manifests: replace rows of %s: begin: %w", manifestID, err)
	}
	defer func() { _ = tx.Rollback() }()

	if providers != nil {
		if err := replaceProviderRows(ctx, tx, n, *providers); err != nil {
			return fmt.Errorf("manifests: replace providers of %s: %w", manifestID, err)
		}
	}
	if catalogs != nil {
		if err := replaceCatalogRows(ctx, tx, n, *catalogs); err != nil {
			return fmt.Errorf("manifests: replace catalogs of %s: %w", manifestID, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("manifests: replace rows of %s: commit: %w", manifestID, err)
	}
	return nil
}

func replaceProviderRows(ctx context.Context, tx *sqlx.Tx, manifestID int64, rows []ProviderRow) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM manifest_providers WHERE manifest_id = ?`, manifestID); err != nil {
		return fmt.Errorf("delete: %w", err)
	}
	stmt, err := tx.PreparexContext(ctx,
		`INSERT INTO manifest_providers
		   (manifest_id, provider_id, name, filename, categories, formats,
		    sha256, size_bytes, hooks, loaded, load_error, enabled)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return fmt.Errorf("prepare: %w", err)
	}
	defer stmt.Close()

	for _, row := range rows {
		// The manifest id comes from the argument, not from the row: a caller that
		// mislabelled a row then cannot write it under a different manifest.
		if row.ProviderID == "" {
			return errors.New("provider row with an empty provider_id")
		}
		if _, err := stmt.ExecContext(ctx,
			manifestID, row.ProviderID, row.Name, row.Filename,
			encodeStringList(row.Categories), encodeStringList(row.Formats),
			row.SHA256, row.SizeBytes, encodeStringList(row.Hooks),
			row.Loaded, row.LoadError, !row.Disabled,
		); err != nil {
			return fmt.Errorf("insert %s: %w", row.ProviderID, err)
		}
	}
	return nil
}

func replaceCatalogRows(ctx context.Context, tx *sqlx.Tx, manifestID int64, rows []CatalogRow) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM manifest_catalogs WHERE manifest_id = ?`, manifestID); err != nil {
		return fmt.Errorf("delete: %w", err)
	}
	stmt, err := tx.PreparexContext(ctx,
		`INSERT INTO manifest_catalogs
		   (manifest_id, catalog_id, type, name, via, extra_json, enabled, owner, home_order)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return fmt.Errorf("prepare: %w", err)
	}
	defer stmt.Close()

	for _, row := range rows {
		if row.CatalogID == "" {
			return errors.New("catalog row with an empty catalog_id")
		}
		extra := row.Extra
		if len(extra) == 0 {
			extra = []byte("[]")
		}
		if _, err := stmt.ExecContext(ctx,
			manifestID, row.CatalogID, row.Type, row.Name, row.Via, string(extra), row.Enabled, row.Owner, row.HomeOrder,
		); err != nil {
			// The primary key is (manifest_id, catalog_id, type). Parse collapses a
			// duplicate that normalises to the same triple, so reaching here means a
			// caller built the rows itself — the panel's own writes included. Naming the
			// catalogue makes that a fixable error rather than "constraint failed".
			return fmt.Errorf("insert catalog %s (%s): %w", row.CatalogID, row.Type, err)
		}
	}
	return nil
}

// RecordParse stores what a successful parse found out about the manifest itself:
// its digest and capability flags, and fills an empty label from the manifest's
// declared name.
//
// These columns are written here rather than by Upsert because they are facts
// about the last download, not operator settings, and has_* is derived from the
// parsed result (see Parse) — so it cannot claim a capability whose rows are not in
// the table.
func (s *Store) RecordParse(ctx context.Context, manifestID string, m Manifest) error {
	n, ok := parseID(manifestID)
	if !ok {
		return fmt.Errorf("manifests: record parse of %q: not a manifest id", manifestID)
	}
	if _, err := s.DB.ExecContext(ctx,
		`UPDATE manifests
		    SET etag = ?, last_sha256 = ?,
		        has_catalogs = ?, has_scrapers = ?, has_http_streams = ?, has_subtitles = ?,
		        label = CASE WHEN label = '' AND ? <> '' THEN ? ELSE label END
		  WHERE id = ?`,
		m.ETag, m.SHA256, m.HasCatalogs, m.HasScrapers, m.HasHTTPStreams, m.HasSubtitles,
		m.Label, m.Label, n); err != nil {
		return fmt.Errorf("manifests: record parse of %s: %w", manifestID, err)
	}
	return nil
}

// ErrProviderNotFound is returned by SetProviderEnabled when the manifest does
// not declare a provider with the given id.
var ErrProviderNotFound = errors.New("provider not found")

// SetProviderEnabled enables or disables one individual provider row belonging
// to a manifest.
func (s *Store) SetProviderEnabled(ctx context.Context, manifestID, providerID string, enabled bool) error {
	n, ok := parseID(manifestID)
	if !ok {
		return fmt.Errorf("manifests: set provider enabled for %q: not a manifest id", manifestID)
	}
	if strings.TrimSpace(providerID) == "" {
		return fmt.Errorf("manifests: set provider enabled for %s: %w", manifestID, ErrProviderNotFound)
	}
	res, err := s.DB.ExecContext(ctx,
		`UPDATE manifest_providers SET enabled = ? WHERE manifest_id = ? AND provider_id = ?`,
		enabled, n, providerID)
	if err != nil {
		return fmt.Errorf("manifests: set provider %s enabled for %s: %w", providerID, manifestID, err)
	}
	if affected, err := res.RowsAffected(); err == nil && affected == 0 {
		return fmt.Errorf("manifests: set provider %s enabled for %s: %w", providerID, manifestID, ErrProviderNotFound)
	}
	return nil
}

// SetManifestProvidersEnabled enables or disables all provider rows belonging
// to one manifest.
func (s *Store) SetManifestProvidersEnabled(ctx context.Context, manifestID string, enabled bool) error {
	n, ok := parseID(manifestID)
	if !ok {
		return fmt.Errorf("manifests: set providers enabled for %q: not a manifest id", manifestID)
	}
	if _, err := s.DB.ExecContext(ctx,
		`UPDATE manifest_providers SET enabled = ? WHERE manifest_id = ?`, enabled, n); err != nil {
		return fmt.Errorf("manifests: set providers enabled for %s: %w", manifestID, err)
	}
	return nil
}

// SetManifestCatalogsEnabled enables or disables all catalog rows belonging to
// one manifest so an operator can control which manifest drives the Home page
// without disabling its stream scrapers.
func (s *Store) SetManifestCatalogsEnabled(ctx context.Context, manifestID string, enabled bool) error {
	n, ok := parseID(manifestID)
	if !ok {
		return fmt.Errorf("manifests: set catalogs enabled for %q: not a manifest id", manifestID)
	}
	if _, err := s.DB.ExecContext(ctx,
		`UPDATE manifest_catalogs SET enabled = ? WHERE manifest_id = ?`, enabled, n); err != nil {
		return fmt.Errorf("manifests: set catalogs enabled for %s: %w", manifestID, err)
	}
	return nil
}

// SetAutoApproveHashes enables or disables automatic hash approval for a
// manifest's provider bundles. When enabled, the scheduler omits expected_sha256
// when pushing this manifest to the sidecar while still recording the measured
// SHA-256 in SQLite for audit visibility.
func (s *Store) SetAutoApproveHashes(ctx context.Context, manifestID string, enabled bool) error {
	n, ok := parseID(manifestID)
	if !ok {
		return fmt.Errorf("manifests: set auto approve hashes of %q: not a manifest id", manifestID)
	}
	if _, err := s.DB.ExecContext(ctx,
		`UPDATE manifests SET auto_approve_hashes = ? WHERE id = ?`, enabled, n); err != nil {
		return fmt.Errorf("manifests: set auto approve hashes of %s: %w", manifestID, err)
	}
	return nil
}

// ResetProviderHashes clears recorded SHA-256 digests and load errors on a
// manifest's provider rows so an operator can explicitly approve updated
// upstream bundles without deleting and re-adding the manifest.
func (s *Store) ResetProviderHashes(ctx context.Context, manifestID string) error {
	n, ok := parseID(manifestID)
	if !ok {
		return fmt.Errorf("manifests: reset provider hashes of %q: not a manifest id", manifestID)
	}
	if _, err := s.DB.ExecContext(ctx,
		`UPDATE manifest_providers SET sha256 = '', load_error = '' WHERE manifest_id = ?`, n); err != nil {
		return fmt.Errorf("manifests: reset provider hashes of %s: %w", manifestID, err)
	}
	return nil
}

// MarkResult records the outcome of one sync attempt and schedules the next.
//
// next is the next check time the caller wants after a SUCCESS — SyncOne passes
// now+24h. On failure it is ignored and the store schedules from its own clock plus
// the ladder in the CASE below (1 h, 6 h, then 24 h), because only the store knows
// the failure count that this attempt produces: a caller computing the delay from the
// Entry it happened to hold would race another writer and could restart a ladder it
// had already climbed. The ladder has no Go copy on purpose — one expression, in the
// statement that also stores the count, so the two cannot drift.
//
// On success the failure count resets to zero and last_ok_at moves. On failure it
// increments and last_ok_at is left alone — "when did this last work" stays
// answerable while a manifest is broken, which is the first thing an operator asks.
func (s *Store) MarkResult(ctx context.Context, manifestID string, ok bool, errText string, next time.Time) error {
	n, okID := parseID(manifestID)
	if !okID {
		return fmt.Errorf("manifests: mark %q: not a manifest id", manifestID)
	}
	now := s.clock()

	if ok {
		if _, err := s.DB.ExecContext(ctx,
			`UPDATE manifests
			    SET last_checked_at = ?, last_ok_at = ?, last_error = '',
			        consecutive_failures = 0, next_check_at = ?
			  WHERE id = ?`,
			formatDBTime(now), formatDBTime(now), formatDBTime(next), n); err != nil {
			return fmt.Errorf("manifests: mark %s ok: %w", manifestID, err)
		}
		return nil
	}

	// One statement, with the ladder chosen by the count the increment produces.
	//
	// Deliberately not "read the count, compute a delay, UPDATE": that is a read
	// transaction upgraded to a write, and SQLite answers SQLITE_BUSY_SNAPSHOT when
	// another connection committed in between — without consulting busy_timeout, so
	// the failure it produces is instant and unexplained. In UPDATE, every right-hand
	// side reads the OLD row, so consecutive_failures + 1 below is exactly one past
	// the stored value, computed by the same statement that stores it.
	if _, err := s.DB.ExecContext(ctx,
		`UPDATE manifests
		    SET last_checked_at = ?,
		        last_error = ?,
		        consecutive_failures = consecutive_failures + 1,
		        next_check_at = datetime(?, CASE
		            WHEN consecutive_failures + 1 <= 1 THEN '+1 hour'
		            WHEN consecutive_failures + 1 =  2 THEN '+6 hours'
		            ELSE '+24 hours' END)
		  WHERE id = ?`,
		formatDBTime(now), errText, formatDBTime(now), n); err != nil {
		return fmt.Errorf("manifests: mark %s failed: %w", manifestID, err)
	}
	return nil
}

// formatDBTime renders a timestamp for a DATETIME column in the layout this package
// reads back through. UTC always: see the file comment.
func formatDBTime(t time.Time) string {
	return t.UTC().Format(dbTimeLayout)
}

// parseID converts an Entry id into the integer the schema stores.
func parseID(id string) (int64, bool) {
	n, err := strconv.ParseInt(id, 10, 64)
	if err != nil || n <= 0 {
		return 0, false
	}
	return n, true
}

// decodeStringList reads a JSON array column, where a corrupt value is an error
// naming the column rather than an empty list: "this provider has no formats" and
// "this provider's formats are unreadable" lead to different fixes.
func decodeStringList(raw string) ([]string, error) {
	if raw == "" {
		return nil, nil
	}
	var out []string
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil, fmt.Errorf("decode %q: %w", raw, err)
	}
	return out, nil
}

// encodeStringList writes a JSON array for a TEXT column. A nil or empty slice
// becomes [] so the column's NOT NULL default shape is preserved and a reader never
// has to treat "" as a third case.
func encodeStringList(list []string) string {
	if len(list) == 0 {
		return "[]"
	}
	encoded, err := json.Marshal(list)
	if err != nil {
		// Unreachable: []string always marshals. The fallback keeps the write path
		// from panicking on a value json cannot represent.
		return "[]"
	}
	return string(encoded)
}
