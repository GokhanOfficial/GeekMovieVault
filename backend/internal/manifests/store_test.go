package manifests

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sort"
	"testing"
	"time"

	_ "github.com/mattn/go-sqlite3"

	"geekmovievault/internal/database"
)

// newTestSyncer points the manifest row id at a loopback httptest server — the host
// is named in MANIFEST_HOST_ALLOWLIST, so the exception is exercised rather than
// bypassed — and returns the re-read entry plus a Syncer whose clock is frozen at
// now.
//
// The clock arrives through NewSyncer's options and nowhere else: that is the
// production path, and the wiring under test is that BOTH the syncer and the store
// end up on the same instant. Assigning store.now here would hide a NewSyncer that
// forgot to install it, and the symptom in production would be a next_check_at
// computed from one clock and a last_ok_at from another.
func newTestSyncer(t *testing.T, store *Store, id string, now time.Time, handler http.HandlerFunc) (Entry, *Syncer) {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)

	cfg := allowLoopbackConfig(t, srv)

	if _, err := store.DB.Exec(`UPDATE manifests SET url = ? WHERE id = ?`, srv.URL+"/manifest.json", id); err != nil {
		t.Fatalf("seed manifest url: %v", err)
	}
	entry, ok, err := store.Get(context.Background(), id)
	if err != nil || !ok {
		t.Fatalf("Get(%s): %v (found=%v)", id, err, ok)
	}
	return entry, NewSyncer(cfg, store, WithClock(func() time.Time { return now }))
}

func keysOf[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// openTestStore opens a migrated database in a temp directory, through the exported
// constructor so the clock wiring is the production one.
//
// A file, never ":memory:": SQLite treats an in-memory database as per-connection,
// so as soon as the pool hands out a second connection the schema is simply not
// there (the same reason database's own tests use a file). database.Migrate is
// what applies migration 007, which is how the suite exercises the migration this
// task wrote rather than a hand-copied schema that could drift from it.
func openTestStore(t *testing.T, opts ...Option) *Store {
	t.Helper()
	db, err := database.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("database.Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := database.Migrate(db); err != nil {
		t.Fatalf("database.Migrate: %v", err)
	}
	return NewStore(db, opts...)
}

// openSeededTestStore opens a migrated store and inserts four test manifest rows
// (ids 1..4) for store/sync tests that exercise updates, deletes and cascades.
func openSeededTestStore(t *testing.T, opts ...Option) *Store {
	t.Helper()
	store := openTestStore(t, opts...)
	store.DB.MustExec(`INSERT INTO manifests (id, url, label, enabled, sort_order) VALUES
		(1, 'https://addon-1.example.test/manifest.json', 'Addon 1', 1, 10),
		(2, 'https://addon-2.example.test/manifest.json', 'Addon 2', 1, 20),
		(3, 'https://addon-3.example.test/manifest.json', 'Addon 3', 1, 30),
		(4, 'https://addon-4.example.test/manifest.json', 'Addon 4', 1, 40)`)
	return store
}

// TestMigrationStartsWithZeroManifests guarantees that no third-party manifests
// are hard-coded in SQL migrations; operators add them manually via the panel.
func TestMigrationStartsWithZeroManifests(t *testing.T) {
	store := openTestStore(t)

	entries, err := store.List(context.Background())
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("got %d seeded manifests on fresh DB, want 0", len(entries))
	}
}

// TestDeleteCascadesToProvidersAndCatalogs is the schema's cascade, and the reason
// a manifest the panel deletes cannot leave a provider in the pool.
func TestDeleteCascadesToProvidersAndCatalogs(t *testing.T) {
	ctx := context.Background()
	store := openSeededTestStore(t)

	if err := store.ReplaceProviders(ctx, "4", []ProviderRow{{ProviderID: "provider-a", Filename: "providers/imu.js", Categories: []string{"movie"}}}); err != nil {
		t.Fatalf("ReplaceProviders: %v", err)
	}
	if err := store.ReplaceCatalogs(ctx, "4", []CatalogRow{{CatalogID: "top", Type: "movie", Via: "http", Extra: []byte(`[]`)}}); err != nil {
		t.Fatalf("ReplaceCatalogs: %v", err)
	}
	if err := store.Delete(ctx, "4"); err != nil {
		t.Fatalf("Delete: %v", err)
	}

	var rows int
	if err := store.DB.Get(&rows, `SELECT COUNT(*) FROM manifest_providers`); err != nil {
		t.Fatalf("count providers: %v", err)
	}
	if rows != 0 {
		t.Errorf("%d provider rows survived the manifest delete, want 0: ON DELETE CASCADE is not in force", rows)
	}
	if err := store.DB.Get(&rows, `SELECT COUNT(*) FROM manifest_catalogs`); err != nil {
		t.Fatalf("count catalogs: %v", err)
	}
	if rows != 0 {
		t.Errorf("%d catalog rows survived the manifest delete, want 0", rows)
	}

	// Deleting again is a no-op: the panel's delete button is idempotent.
	if err := store.Delete(ctx, "4"); err != nil {
		t.Errorf("second Delete: %v, want nil", err)
	}
}

// TestStoreReplaceProvidersIsAtomic is the ghost-row guarantee: a manifest that
// drops a scraper must lose its row in the same call that writes the new set.
func TestStoreReplaceProvidersIsAtomic(t *testing.T) {
	ctx := context.Background()
	store := openSeededTestStore(t)

	first := []ProviderRow{
		{ProviderID: "provider-a", Filename: "providers/imu.js", Categories: []string{"movie", "series"}},
		{ProviderID: "provider-b", Filename: "providers/provider-b.js", Categories: []string{"movie"}},
		{ProviderID: "provider-c", Filename: "providers/provider-c.js", Categories: []string{"series"}},
	}
	if err := store.ReplaceProviders(ctx, "3", first); err != nil {
		t.Fatalf("first ReplaceProviders: %v", err)
	}
	get := func() map[string]ProviderRow {
		t.Helper()
		rows, err := store.ListProviders(ctx, "3")
		if err != nil {
			t.Fatalf("ListProviders: %v", err)
		}
		out := make(map[string]ProviderRow, len(rows))
		for _, r := range rows {
			out[r.ProviderID] = r
		}
		return out
	}
	if got := get(); len(got) != 3 {
		t.Fatalf("after first write: %d providers, want 3", len(got))
	}

	// provider-a keeps only its film pool and carries a sidecar-measured digest; provider-b and
	// provider-c are gone.
	second := []ProviderRow{
		{
			ProviderID: "provider-a", Name: "Imu", Filename: "providers/imu.js",
			Categories: []string{"movie"}, Formats: []string{"hls"},
			SHA256: "abc123", SizeBytes: 4096, Hooks: []string{"getStreams"},
			Loaded: true,
		},
	}
	if err := store.ReplaceProviders(ctx, "3", second); err != nil {
		t.Fatalf("second ReplaceProviders: %v", err)
	}

	rows := get()
	if len(rows) != 1 {
		t.Fatalf("after second write: %d providers (%v), want 1 — the dropped ones left ghost rows", len(rows), keysOf(rows))
	}
	imu, ok := rows["provider-a"]
	if !ok {
		t.Fatal("imu disappeared")
	}
	if len(imu.Categories) != 1 || imu.Categories[0] != "movie" {
		t.Errorf("imu categories = %v, want [movie]: a replace must rewrite the JSON columns too", imu.Categories)
	}
	if imu.SHA256 != "abc123" || imu.SizeBytes != 4096 || !imu.Loaded {
		t.Errorf("imu runtime columns = (%q, %d, %v), want (abc123, 4096, true)", imu.SHA256, imu.SizeBytes, imu.Loaded)
	}
	if len(imu.Hooks) != 1 || imu.Hooks[0] != "getStreams" {
		t.Errorf("imu hooks = %v, want [getStreams]", imu.Hooks)
	}

	// An empty set empties the table, and nil means exactly the same thing. The two
	// spellings used to differ (nil was "leave this table alone"), which made a caller
	// holding a nil slice because a parse found nothing leave the previous pool in
	// place while the manifest looked synced. Both are asserted so the merge cannot
	// silently come back.
	if err := store.ReplaceProviders(ctx, "3", []ProviderRow{}); err != nil {
		t.Fatalf("empty ReplaceProviders: %v", err)
	}
	if got := get(); len(got) != 0 {
		t.Errorf("after an empty replace: %d providers, want 0", len(got))
	}

	if err := store.ReplaceProviders(ctx, "3", first[:1]); err != nil {
		t.Fatalf("re-seed ReplaceProviders: %v", err)
	}
	if err := store.ReplaceProviders(ctx, "3", nil); err != nil {
		t.Fatalf("nil ReplaceProviders: %v", err)
	}
	if got := get(); len(got) != 0 {
		t.Errorf("after a nil replace: %d providers (%v), want 0 — nil must mean empty, not \"leave alone\"",
			len(got), keysOf(got))
	}
}

// TestStoreReplaceCatalogsKeepsTypeAndExtra pins the two columns a catalogue is
// useless without: the normalised media type and the manifest's extra[] array.
func TestStoreReplaceCatalogsKeepsTypeAndExtra(t *testing.T) {
	ctx := context.Background()
	store := openSeededTestStore(t)

	extra := []byte(`[{"name":"genre","options":["Action"]}]`)
	rows := []CatalogRow{
		{CatalogID: "top", Type: "movie", Name: "Popüler", Via: "http", Extra: extra, Enabled: true},
		{CatalogID: "top", Type: "serie", Name: "Popüler", Via: "http", Extra: extra, Enabled: false},
		{CatalogID: "bundle_provider_a_series", Type: "serie", Name: "Imu", Via: "bundle", Extra: []byte(`[]`), Enabled: true},
	}
	if err := store.ReplaceCatalogs(ctx, "2", rows); err != nil {
		t.Fatalf("ReplaceCatalogs: %v", err)
	}

	got, err := store.ListCatalogs(ctx, "2")
	if err != nil {
		t.Fatalf("ListCatalogs: %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("got %d catalogs, want 3: the same id under two media types is two rows", len(got))
	}

	byKey := make(map[string]CatalogRow, len(got))
	for _, r := range got {
		byKey[r.Type+"/"+r.CatalogID] = r
	}
	movie, ok := byKey["movie/top"]
	if !ok {
		t.Fatal("the movie catalogue is missing")
	}
	if string(movie.Extra) != string(extra) {
		t.Errorf("extra = %s, want it verbatim as %s", movie.Extra, extra)
	}
	serie, ok := byKey["serie/top"]
	if !ok {
		t.Fatal("the serie catalogue is missing: tv and series must both land under that type")
	}
	if serie.Enabled {
		t.Error("the serie catalogue is enabled, want the stored false preserved")
	}
	bundle, ok := byKey["serie/bundle_provider_a_series"]
	if !ok {
		t.Fatal("the bundle catalogue is missing")
	}
	if bundle.Via != "bundle" {
		t.Errorf("via = %q, want bundle", bundle.Via)
	}
}

// TestStoreUpsertLeavesSyncStateAlone is the admin-edit contract: a panel save
// carries label, enabled and sort_order, and must not reset the sync bookkeeping a
// stale form knows nothing about.
func TestStoreUpsertLeavesSyncStateAlone(t *testing.T) {
	ctx := context.Background()
	store := openSeededTestStore(t)

	// Break the seed row's state as a real failure would.
	if _, err := store.DB.Exec(
		`UPDATE manifests SET etag = 'W/"e"', last_sha256 = 'deadbeef',
		 has_scrapers = 1, has_catalogs = 1, consecutive_failures = 3,
		 last_error = 'HTTP 403', last_ok_at = '2026-10-01 00:00:00'
		 WHERE id = 1`); err != nil {
		t.Fatalf("seed sync state: %v", err)
	}

	updated, err := store.Upsert(ctx, Entry{
		URL:       "https://addon-1.example.test/manifest.json",
		Label:     "Addon 1 (renamed)",
		Enabled:   false,
		SortOrder: 15,
	})
	if err != nil {
		t.Fatalf("Upsert: %v", err)
	}
	if updated.ID != "1" {
		t.Errorf("id = %q, want the existing row 1", updated.ID)
	}
	if updated.Label != "Addon 1 (renamed)" || updated.Enabled || updated.SortOrder != 15 {
		t.Errorf("operator columns = (%q, %v, %d), want the edit applied", updated.Label, updated.Enabled, updated.SortOrder)
	}
	if updated.ConsecutiveFailures != 3 || updated.LastError != "HTTP 403" ||
		updated.ETag != `W/"e"` || updated.LastSHA256 != "deadbeef" ||
		!updated.HasScrapers || !updated.HasCatalogs || updated.LastOKAt == nil {
		t.Errorf("sync state was reset by an admin edit: %+v", updated)
	}

	// A new URL inserts, and lands after the seeds rather than at sort_order 0.
	added, err := store.Upsert(ctx, Entry{URL: "https://example.com/manifest.json", Label: "Mine", Enabled: true})
	if err != nil {
		t.Fatalf("Upsert new: %v", err)
	}
	if added.ID == "" || added.ID == "1" {
		t.Fatalf("new row id = %q, want a fresh id", added.ID)
	}
	if added.SortOrder <= 40 {
		t.Errorf("new manifest sort_order = %d, want it after the seeds (10..40) so the panel order is stable", added.SortOrder)
	}
}

// TestMarkResultBacksOff is the retry ladder: 1 h, 6 h, 24 h, then 24 h for every
// later failure, and a reset on success.
//
// The expected delays are written as literals here on purpose. MarkResult's ladder
// exists only inside the SQL CASE, so a test that restated it by calling a Go helper
// would pass whatever the helper said; the assertion has to be against the numbers the
// product fixes, checked against what the database actually stored.
func TestMarkResultBacksOff(t *testing.T) {
	ctx := context.Background()

	start := time.Date(2026, 10, 28, 3, 32, 0, 0, time.UTC)
	store := openSeededTestStore(t, WithClock(func() time.Time { return start }))

	wantDelays := []struct {
		failure int
		want    time.Duration
	}{
		{1, time.Hour},
		{2, 6 * time.Hour},
		{3, 24 * time.Hour},
		{4, 24 * time.Hour}, // the ceiling holds
	}
	for _, step := range wantDelays {
		if err := store.MarkResult(ctx, "1", false, "HTTP 500", start.Add(successInterval)); err != nil {
			t.Fatalf("MarkResult failure %d: %v", step.failure, err)
		}
		e, ok, err := store.Get(ctx, "1")
		if err != nil || !ok {
			t.Fatalf("Get after failure %d: %v (found=%v)", step.failure, err, ok)
		}
		if e.ConsecutiveFailures != step.failure {
			t.Fatalf("after %d failures consecutive_failures = %d", step.failure, e.ConsecutiveFailures)
		}
		if e.NextCheckAt == nil {
			t.Fatalf("after failure %d next_check_at is NULL", step.failure)
		}
		if got := e.NextCheckAt.Sub(start); got != step.want {
			t.Fatalf("after failure %d the next check is %v away, want %v", step.failure, got, step.want)
		}
		if e.LastError != "HTTP 500" {
			t.Errorf("last_error = %q, want the failure text", e.LastError)
		}
		if e.LastOKAt != nil {
			t.Errorf("last_ok_at moved on a failed attempt, want it untouched")
		}
	}

	// Success resets the count and schedules a day out, whatever the ladder reached.
	if err := store.MarkResult(ctx, "1", true, "", start.Add(successInterval)); err != nil {
		t.Fatalf("MarkResult success: %v", err)
	}
	e, _, err := store.Get(ctx, "1")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if e.ConsecutiveFailures != 0 {
		t.Errorf("consecutive_failures after success = %d, want 0", e.ConsecutiveFailures)
	}
	if e.LastError != "" {
		t.Errorf("last_error after success = %q, want it cleared", e.LastError)
	}
	if e.NextCheckAt == nil || !e.NextCheckAt.Equal(start.Add(successInterval)) {
		t.Errorf("next_check_at after success = %v, want %v", e.NextCheckAt, start.Add(successInterval))
	}
	if e.LastOKAt == nil || !e.LastOKAt.Equal(start) {
		t.Errorf("last_ok_at = %v, want the attempt's clock", e.LastOKAt)
	}

	// And the ladder starts over: one failure after a success waits an hour again.
	if err := store.MarkResult(ctx, "1", false, "HTTP 500", start.Add(successInterval)); err != nil {
		t.Fatalf("MarkResult after success: %v", err)
	}
	e, _, err = store.Get(ctx, "1")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got := e.NextCheckAt.Sub(start); got != time.Hour {
		t.Errorf("first failure after a success waits %v, want %v", got, time.Hour)
	}
}

// TestNewSyncerInstallsTheClockOnBothComponents is the wiring guarantee behind D.
//
// Syncer decides the next check time (now + 24 h) and the Store stamps when an attempt
// happened. If NewSyncer installed its clock only on itself, a caller with an injected
// clock — the scheduler task's fake clock, or the admin API's sync button sharing one
// store — would get a next_check_at from one instant and a last_ok_at from another, and
// the panel would show a schedule that is not 24 hours after the recorded check. The
// test drives it through the exported constructors only.
func TestNewSyncerInstallsTheClockOnBothComponents(t *testing.T) {
	ctx := context.Background()

	start := time.Date(2026, 10, 28, 3, 32, 0, 0, time.UTC)
	// The store is opened with NO clock, so it starts on the wall clock. That is what
	// makes this test about NewSyncer rather than about WithClock: if the store were
	// opened with the same frozen clock, every assertion below would pass even if
	// NewSyncer never touched it, and the failure it is guarding against — a syncer
	// scheduling from one clock and a store stamping from another — would be invisible.
	store := openSeededTestStore(t)
	entry, syncer := newTestSyncer(t, store, "4", start, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, bundleFixture)
	})
	if _, err := syncer.SyncOne(ctx, entry); err != nil {
		t.Fatalf("SyncOne: %v", err)
	}

	after, _, err := store.Get(ctx, "4")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if after.LastOKAt == nil || !after.LastOKAt.Equal(start) {
		t.Fatalf("last_ok_at = %v, want the syncer's clock %v: NewSyncer did not install it on the store", after.LastOKAt, start)
	}
	if after.LastCheckedAt == nil || !after.LastCheckedAt.Equal(start) {
		t.Fatalf("last_checked_at = %v, want the syncer's clock %v", after.LastCheckedAt, start)
	}
	// The gap between the two is what an operator reads as "the schedule". It must be
	// exactly the success interval, not that interval plus the difference between two
	// clocks.
	if after.NextCheckAt == nil {
		t.Fatal("next_check_at is NULL after a successful sync")
	}
	if got := after.NextCheckAt.Sub(*after.LastCheckedAt); got != successInterval {
		t.Errorf("next check is %v after last_checked_at, want %v", got, successInterval)
	}
}

// TestNewSyncerAdoptsTheStoresClock is the other direction of the clock wiring, and
// the mirror of the test above: one instant must drive both the store's stamps and
// the syncer's schedule, whichever side supplied it.
//
// When the caller supplies no clock to NewSyncer, the store's own clock is the only
// instant in play, and the syncer adopts it. Leaving the syncer on a nil clock instead
// would let it fall back to the wall clock while the store kept the caller's frozen
// one — with a 2020 store that is a next_check_at in 2026, 59835 hours after a
// last_checked_at dated 2020, which is exactly the disagreement NewSyncer's doc comment
// forbids. The date is far from now on purpose: a wall-clock fallback is then
// unmistakable in the assertion below.
func TestNewSyncerAdoptsTheStoresClock(t *testing.T) {
	ctx := context.Background()

	start := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	store := openSeededTestStore(t, WithClock(func() time.Time { return start }))

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, bundleFixture)
	}))
	t.Cleanup(srv.Close)
	cfg := allowLoopbackConfig(t, srv)
	if _, err := store.DB.Exec(`UPDATE manifests SET url = ? WHERE id = ?`, srv.URL+"/manifest.json", "4"); err != nil {
		t.Fatalf("seed manifest url: %v", err)
	}

	// No WithClock on NewSyncer: it has to take the store's.
	syncer := NewSyncer(cfg, store)
	if got := store.clock(); !got.Equal(start) {
		t.Fatalf("store clock = %v after NewSyncer without a clock, want the supplied %v: it was clobbered", got, start)
	}
	if got := syncer.clock(); !got.Equal(start) {
		t.Fatalf("syncer clock = %v with no clock of its own, want the store's %v: it fell back to the wall clock", got, start)
	}

	entry, ok, err := store.Get(ctx, "4")
	if err != nil || !ok {
		t.Fatalf("Get(4): %v (found=%v)", err, ok)
	}
	if _, err := syncer.SyncOne(ctx, entry); err != nil {
		t.Fatalf("SyncOne: %v", err)
	}

	after, _, err := store.Get(ctx, "4")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if after.LastCheckedAt == nil || !after.LastCheckedAt.Equal(start) {
		t.Errorf("last_checked_at = %v, want the store's own clock %v", after.LastCheckedAt, start)
	}
	if after.LastOKAt == nil || !after.LastOKAt.Equal(start) {
		t.Errorf("last_ok_at = %v, want the store's own clock %v", after.LastOKAt, start)
	}
	// The assertion the whole contract exists for: the schedule is the store's instant
	// plus the interval, not the wall clock's.
	if after.NextCheckAt == nil || !after.NextCheckAt.Equal(start.Add(successInterval)) {
		t.Errorf("next_check_at = %v, want %v (the store's clock plus %v, not wall-clock plus %v)",
			after.NextCheckAt, start.Add(successInterval), successInterval, successInterval)
	}
}

// TestDueSelectsEnabledAndDueOnly is the scheduler's query. A disabled manifest, one
// scheduled in the future, and a future-dated row must all stay out.
func TestDueSelectsEnabledAndDueOnly(t *testing.T) {
	ctx := context.Background()
	store := openSeededTestStore(t)

	now := time.Date(2026, 10, 28, 12, 0, 0, 0, time.UTC)
	statements := []struct {
		query string
		args  []any
	}{
		// 1: due an hour ago -> selected
		{`UPDATE manifests SET next_check_at = ? WHERE id = 1`, []any{formatDBTime(now.Add(-time.Hour))}},
		// 2: scheduled an hour ahead -> not selected
		{`UPDATE manifests SET next_check_at = ? WHERE id = 2`, []any{formatDBTime(now.Add(time.Hour))}},
		// 3: disabled, even though it is due -> not selected
		{`UPDATE manifests SET enabled = 0, next_check_at = ? WHERE id = 3`, []any{formatDBTime(now.Add(-time.Hour))}},
		// 4: still NULL -> selected (never checked)
	}
	for _, st := range statements {
		if _, err := store.DB.Exec(st.query, st.args...); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}

	due, err := store.Due(ctx, now, 0)
	if err != nil {
		t.Fatalf("Due: %v", err)
	}
	ids := make([]string, 0, len(due))
	for _, e := range due {
		ids = append(ids, e.ID)
	}
	if len(ids) != 2 || ids[0] != "1" || ids[1] != "4" {
		t.Fatalf("due = %v, want [1 4] (2 is scheduled ahead, 3 is disabled)", ids)
	}

	// A positive limit is honoured; a negative one is treated as "no bound" rather
	// than as "nothing due".
	one, err := store.Due(ctx, now, 1)
	if err != nil {
		t.Fatalf("Due(limit 1): %v", err)
	}
	if len(one) != 1 {
		t.Errorf("Due(limit 1) returned %d rows, want 1", len(one))
	}
	unbounded, err := store.Due(ctx, now, -1)
	if err != nil {
		t.Fatalf("Due(limit -1): %v", err)
	}
	if len(unbounded) != 2 {
		t.Errorf("Due(limit -1) returned %d rows, want 2 (negative means unbounded)", len(unbounded))
	}
}

// TestSyncOneKeepsRowsWhenTheManifestStopsParsing is the rule that a temporarily
// broken manifest keeps its last known pool.
//
// The failure sequence is measured, not imagined: a manifest endpoint that starts
// answering with a Cloudflare HTML page returns 200, so the fetch succeeds and the
// parse is what fails. Clearing rows there would empty the provider pool for a whole
// vault on one bad minute upstream.
func TestSyncOneKeepsRowsWhenTheManifestStopsParsing(t *testing.T) {
	ctx := context.Background()
	store := openSeededTestStore(t)

	providers := []ProviderRow{
		{ProviderID: "provider-a", Filename: "providers/imu.js", Categories: []string{"movie"}, SHA256: "keep-me"},
	}
	if err := store.ReplaceProviders(ctx, "3", providers); err != nil {
		t.Fatalf("ReplaceProviders: %v", err)
	}

	now := time.Date(2026, 10, 28, 3, 32, 0, 0, time.UTC)
	entry, syncer := newTestSyncer(t, store, "3", now, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, "<!DOCTYPE html><html><title>Just a moment...</title></html>")
	})

	result, err := syncer.SyncOne(ctx, entry)
	if !errors.Is(err, ErrNotAManifest) {
		t.Fatalf("SyncOne of an HTML page: error = %v, want ErrNotAManifest", err)
	}
	if result.Err == nil {
		t.Error("SyncResult.Err = nil, want the failure it recorded")
	}

	rows, err := store.ListProviders(ctx, "3")
	if err != nil {
		t.Fatalf("ListProviders: %v", err)
	}
	if len(rows) != 1 || rows[0].ProviderID != "provider-a" || rows[0].SHA256 != "keep-me" {
		t.Fatalf("providers after a failed parse = %+v, want the last known imu row untouched", rows)
	}

	after, _, err := store.Get(ctx, "3")
	if err != nil {
		t.Fatalf("Get after failure: %v", err)
	}
	if after.ConsecutiveFailures != 1 {
		t.Errorf("consecutive_failures = %d, want 1", after.ConsecutiveFailures)
	}
	if after.LastError == "" {
		t.Error("last_error is empty after a failed parse; the panel has nothing to show")
	}
	if after.NextCheckAt == nil || !after.NextCheckAt.Equal(now.Add(time.Hour)) {
		t.Errorf("next_check_at = %v, want %v (first failure waits an hour)", after.NextCheckAt, now.Add(time.Hour))
	}
}

// TestSyncOneWritesProvidersCatalogsAndDigest is the success path end to end:
// fetch, parse, both row sets, the digest, and the etag.
func TestSyncOneWritesProvidersCatalogsAndDigest(t *testing.T) {
	ctx := context.Background()
	store := openSeededTestStore(t)

	now := time.Date(2026, 10, 28, 3, 32, 0, 0, time.UTC)
	var seenIfNoneMatch string
	entry, syncer := newTestSyncer(t, store, "4", now, func(w http.ResponseWriter, r *http.Request) {
		seenIfNoneMatch = r.Header.Get("If-None-Match")
		w.Header().Set("ETag", `"v1"`)
		fmt.Fprint(w, bundleFixture)
	})

	result, err := syncer.SyncOne(ctx, entry)
	if err != nil {
		t.Fatalf("SyncOne: %v", err)
	}
	if seenIfNoneMatch != "" {
		t.Errorf("first sync sent If-None-Match %q, want none on a cold manifest", seenIfNoneMatch)
	}
	if result.NotModified {
		t.Error("NotModified = true on a 200")
	}

	// The channel-only bundle is absent; provider-a and m3u.bundle.addon are
	// present, and m3u's filename is verbatim.
	providers, err := store.ListProviders(ctx, "4")
	if err != nil {
		t.Fatalf("ListProviders: %v", err)
	}
	byID := make(map[string]ProviderRow, len(providers))
	for _, p := range providers {
		byID[p.ProviderID] = p
	}
	if _, ok := byID["bundle_channel_only"]; ok {
		t.Error("a channel-only bundle was written as a provider")
	}
	if p, ok := byID["m3u.bundle.addon"]; !ok {
		t.Error("m3u.bundle.addon was not written")
	} else if p.Filename != "providers/live/channels.js" {
		t.Errorf("m3u filename = %q, want it verbatim", p.Filename)
	}
	// The padded fixture is the one that makes trimming visible: the value has to
	// come back from the row byte-identical to what the manifest declared, because
	// the sidecar is asked to fetch exactly this string.
	if p, ok := byID["padded.bundle.addon"]; !ok {
		t.Error("padded.bundle.addon was not written")
	} else if p.Filename != " providers/x.js " {
		t.Errorf("padded filename = %q, want %q byte-identical after the store round trip", p.Filename, " providers/x.js ")
	}

	catalogs, err := store.ListCatalogs(ctx, "4")
	if err != nil {
		t.Fatalf("ListCatalogs: %v", err)
	}
	if len(catalogs) == 0 {
		t.Fatal("no catalogs written from a manifest that declares them")
	}
	for _, c := range catalogs {
		if c.Via != "bundle" {
			t.Errorf("catalog %q via = %q, want bundle", c.CatalogID, c.Via)
		}
		if c.Type == "series" || c.Type == "tv" {
			t.Errorf("catalog %q type = %q, want this project's spelling", c.CatalogID, c.Type)
		}
	}

	after, _, err := store.Get(ctx, "4")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if !after.HasScrapers || !after.HasCatalogs || after.HasHTTPStreams {
		t.Errorf("flags = scrapers:%v catalogs:%v httpStreams:%v, want true/true/false",
			after.HasScrapers, after.HasCatalogs, after.HasHTTPStreams)
	}
	if after.ETag != `"v1"` {
		t.Errorf("etag = %q, want the response's", after.ETag)
	}
	if after.LastSHA256 != Digest([]byte(bundleFixture)) {
		t.Errorf("last_sha256 = %q, want the digest of the body that was parsed", after.LastSHA256)
	}
	if after.ConsecutiveFailures != 0 || after.LastError != "" || after.LastOKAt == nil {
		t.Errorf("sync state after success = %+v, want a clean row", after)
	}
	if after.NextCheckAt == nil || !after.NextCheckAt.Equal(now.Add(successInterval)) {
		t.Errorf("next_check_at = %v, want %v", after.NextCheckAt, now.Add(successInterval))
	}

	// The second sync sends the stored ETag, and a 304 keeps the rows without
	// re-parsing a body it does not have.
	entry, syncer = newTestSyncer(t, store, "4", now.Add(time.Hour), func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("If-None-Match") != `"v1"` {
			t.Errorf("second sync sent If-None-Match %q, want the stored etag", r.Header.Get("If-None-Match"))
		}
		w.WriteHeader(http.StatusNotModified)
	})
	result, err = syncer.SyncOne(ctx, entry)
	if err != nil {
		t.Fatalf("second SyncOne: %v", err)
	}
	if !result.NotModified {
		t.Error("NotModified = false on a 304")
	}
	again, err := store.ListProviders(ctx, "4")
	if err != nil {
		t.Fatalf("ListProviders: %v", err)
	}
	if len(again) != len(providers) {
		t.Errorf("providers after a 304 = %d, want the %d rows already stored", len(again), len(providers))
	}
}

// TestSyncOneStoresTheETagOnlyAfterTheRows is the ordering guarantee, and it is a
// data-loss bug rather than a tidiness one.
//
// The ETag is what makes the NEXT fetch answer 304, and a 304 means "nothing changed,
// keep what you have". If the ETag were stored before the rows were replaced, a sync
// whose row write failed would leave the manifest with a matching ETag and no new
// rows: every later attempt would 304, be marked healthy, and never retry the rows —
// a permanently empty provider pool that reports as fine. The test provokes exactly
// that failure with a trigger that rejects the insert, then removes it and shows the
// next sync re-fetches the body and completes.
func TestSyncOneStoresTheETagOnlyAfterTheRows(t *testing.T) {
	ctx := context.Background()
	store := openSeededTestStore(t)

	now := time.Date(2026, 10, 28, 3, 32, 0, 0, time.UTC)
	var requests int
	var sentIfNoneMatch []string
	entry, syncer := newTestSyncer(t, store, "4", now, func(w http.ResponseWriter, r *http.Request) {
		requests++
		sentIfNoneMatch = append(sentIfNoneMatch, r.Header.Get("If-None-Match"))
		w.Header().Set("ETag", `"v1"`)
		fmt.Fprint(w, bundleFixture)
	})

	if _, err := store.DB.Exec(`CREATE TRIGGER reject_providers BEFORE INSERT ON manifest_providers
		BEGIN SELECT RAISE(ABORT, 'provoked failure'); END`); err != nil {
		t.Fatalf("create trigger: %v", err)
	}
	if _, err := syncer.SyncOne(ctx, entry); err == nil {
		t.Fatal("SyncOne with a failing row write returned no error")
	}

	afterFail, _, err := store.Get(ctx, "4")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if afterFail.ETag != "" {
		t.Fatalf("etag = %q after a failed row write, want it unstored: the next fetch would 304 and never retry the rows", afterFail.ETag)
	}
	if afterFail.LastSHA256 != "" {
		t.Errorf("last_sha256 = %q after a failed row write, want it unstored", afterFail.LastSHA256)
	}
	if afterFail.ConsecutiveFailures != 1 {
		t.Errorf("consecutive_failures = %d after a failed row write, want 1: it must be scheduled for a retry", afterFail.ConsecutiveFailures)
	}

	if _, err := store.DB.Exec(`DROP TRIGGER reject_providers`); err != nil {
		t.Fatalf("drop trigger: %v", err)
	}

	entry, _, err = store.Get(ctx, "4")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	result, err := syncer.SyncOne(ctx, entry)
	if err != nil {
		t.Fatalf("retry SyncOne: %v", err)
	}
	if result.NotModified {
		t.Fatal("the retry was answered 304: the failed attempt had already stored an ETag")
	}
	if got := sentIfNoneMatch[len(sentIfNoneMatch)-1]; got != "" {
		t.Errorf("the retry sent If-None-Match %q, want none", got)
	}
	if requests != 2 {
		t.Errorf("the manifest was fetched %d times, want 2", requests)
	}
	rows, err := store.ListProviders(ctx, "4")
	if err != nil {
		t.Fatalf("ListProviders: %v", err)
	}
	if len(rows) == 0 {
		t.Fatal("the retry wrote no providers")
	}
	if after, _, gerr := store.Get(ctx, "4"); gerr != nil {
		t.Fatalf("Get: %v", gerr)
	} else if after.ETag != `"v1"` {
		t.Errorf("etag = %q after the retry, want the response's", after.ETag)
	}
}

// TestSyncOnePreservesRuntimeState is the re-sync guarantee the plan calls a
// supply-chain gate and an operator setting: a sync must not blank the digests the
// sidecar measured, and must not turn a catalogue the operator disabled back on.
func TestSyncOnePreservesRuntimeState(t *testing.T) {
	ctx := context.Background()
	store := openSeededTestStore(t)

	// Stand in for what a sidecar load and a panel toggle would have written.
	if err := store.ReplaceProviders(ctx, "4", []ProviderRow{
		{ProviderID: "provider-a", Filename: "providers/provider-a.js", Categories: []string{"movie"},
			SHA256: "measured-digest", SizeBytes: 1234, Hooks: []string{"getStreams"}, Loaded: true},
	}); err != nil {
		t.Fatalf("seed providers: %v", err)
	}
	if err := store.ReplaceCatalogs(ctx, "4", []CatalogRow{
		{CatalogID: "bundle_provider_a_movies", Type: "movie", Via: "bundle", Extra: []byte(`[]`), Enabled: false},
	}); err != nil {
		t.Fatalf("seed catalogs: %v", err)
	}

	entry, syncer := newTestSyncer(t, store, "4", time.Now().UTC(), func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, bundleFixture)
	})
	if _, err := syncer.SyncOne(ctx, entry); err != nil {
		t.Fatalf("SyncOne: %v", err)
	}

	providers, err := store.ListProviders(ctx, "4")
	if err != nil {
		t.Fatalf("ListProviders: %v", err)
	}
	var providerFound bool
	for _, p := range providers {
		if p.ProviderID != "provider-a" {
			continue
		}
		providerFound = true
		if p.SHA256 != "measured-digest" || p.SizeBytes != 1234 || !p.Loaded || len(p.Hooks) != 1 {
			t.Errorf("provider-a after re-sync = %+v, want the sidecar-measured columns preserved; a blanked sha256 disarms the hash gate", p)
		}
	}
	// The flag matters as much as the assertions above: without it, a sync that wrote
	// no provider rows at all passes every check in that loop by never entering it.
	if !providerFound {
		t.Fatalf("provider-a is missing after the re-sync (%d providers present); the preserved columns could not be checked", len(providers))
	}

	catalogs, err := store.ListCatalogs(ctx, "4")
	if err != nil {
		t.Fatalf("ListCatalogs: %v", err)
	}
	var found bool
	for _, c := range catalogs {
		if c.CatalogID == "bundle_provider_a_movies" && c.Type == "movie" {
			found = true
			if c.Enabled {
				t.Error("the operator-disabled catalogue came back enabled after a sync")
			}
		}
	}
	if !found {
		t.Fatal("the seeded catalogue is missing after the sync")
	}
}

// TestSyncOneReschedulesEveryFailure is the hot-loop guarantee.
//
// Two of SyncOne's failure paths are easy to write as a bare `return` — the merge that
// carries the sidecar's digests forward, and the write of the ETag/digest — because
// neither is a network failure and neither "looks like" a sync failure. But SyncOne
// decides nothing about the schedule: Due hands back any manifest whose
// next_check_at is past, and a manifest that returns without updating
// consecutive_failures/next_check_at stays past it. So a bare return there is not one
// missed schedule, it is an unbounded loop — every pass re-downloads and re-parses the
// whole manifest body, once per pass, forever, and the panel reads consecutive_failures
// = 0 the whole time.
//
// Both paths are forced here rather than mocked. preserveRuntimeState is broken by
// dropping the table it reads; RecordParse is broken by a trigger that aborts the
// UPDATE, which leaves MarkResult (a different statement on the same table) working —
// so the test can distinguish "the failure was recorded and scheduled" from "the whole
// database stopped answering".
func TestSyncOneReschedulesEveryFailure(t *testing.T) {
	const id = "4"
	cases := map[string]string{
		"preserveRuntimeState": `DROP TABLE manifest_providers`,
		"RecordParse": `CREATE TRIGGER refuse_etag BEFORE UPDATE OF last_sha256 ON manifests
		                BEGIN SELECT RAISE(ABORT, 'forced for the test'); END`,
	}
	for name, breakIt := range cases {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			// A frozen clock, so "+1 hour" is a fact and not an approximation.
			now := time.Date(2026, 10, 28, 12, 0, 0, 0, time.UTC)
			store := openSeededTestStore(t, WithClock(func() time.Time { return now }))
			entry, syncer := newTestSyncer(t, store, id, now, func(w http.ResponseWriter, r *http.Request) {
				fmt.Fprint(w, bundleFixture)
			})
			if _, err := store.DB.Exec(breakIt); err != nil {
				t.Fatalf("apply the fault: %v", err)
			}

			if _, err := syncer.SyncOne(ctx, entry); err == nil {
				t.Fatalf("SyncOne reported success although %s failed", name)
			}

			after, found, err := store.Get(ctx, id)
			if err != nil || !found {
				t.Fatalf("Get(%s): %v (found=%v)", id, err, found)
			}
			if after.ConsecutiveFailures != 1 {
				t.Errorf("consecutive_failures = %d, want 1: the failure was not recorded, so the retry ladder never starts", after.ConsecutiveFailures)
			}
			// The ladder's first rung is one hour; the point is that it is in the
			// future at all. A NULL or past next_check_at is the hot loop.
			if after.NextCheckAt == nil {
				t.Fatal("next_check_at is NULL after a recorded failure: Due would hand this manifest back on the next pass")
			}
			if !after.NextCheckAt.After(now) {
				t.Errorf("next_check_at = %v, want it after %v", after.NextCheckAt, now)
			}
			due, err := store.Due(ctx, now, 0)
			if err != nil {
				t.Fatalf("Due: %v", err)
			}
			for _, d := range due {
				if d.ID == id {
					t.Fatalf("manifest %s is still due immediately after a recorded failure: an unbounded retry loop", id)
				}
			}
		})
	}
}
