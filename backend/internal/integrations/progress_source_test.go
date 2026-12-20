package integrations

// progress_source_test.go covers the four source columns migration 018 added to
// watch_progress, from the side that writes them: the store.
//
// The behaviour has three states and they are all reachable from one endpoint, so
// each gets its own case:
//
//   - a progress write that names a provider records the provider, its quality and
//     its language, and stamps source_updated_at;
//   - a later write that names NO provider (an ordinary playback tick, which has no
//     reason to know which mirror is playing) must leave all four alone, because
//     the alternative is that every tick erases the one fact the "continue with
//     this source" button needs;
//   - a write that names a DIFFERENT provider replaces all four, including the
//     timestamp, or the UI would offer a source the viewer abandoned.
//
// The timestamps are seeded rather than compared against the wall clock: SQLite's
// CURRENT_TIMESTAMP has one-second resolution, so "it changed" and "it was
// preserved" are indistinguishable inside a single second unless the stored value
// is moved out of today first.

import (
	"context"
	"strings"
	"testing"
	"time"
)

const oldSourceStamp = "2020-01-01 00:00:00"

// sourceProgressUpsert writes one movie progress row with whatever source set the
// case is about.
func sourceProgressUpsert(t *testing.T, store *Store, uid int, provider, quality, lang string) ProgressItem {
	t.Helper()
	saved, err := store.UpsertProgress(context.Background(), ProgressItem{
		UserID:          uid,
		MediaID:         "tmdb:movie:603",
		MediaType:       "movie",
		PositionSeconds: 600,
		DurationSeconds: 7200,
		Title:           "The Matrix",
		SourceProvider:  provider,
		SourceQuality:   quality,
		SourceLang:      lang,
	})
	if err != nil {
		t.Fatalf("upsert progress (provider %q): %v", provider, err)
	}
	return saved
}

// ageSourceStamp moves a row's source_updated_at into 2020 so the next upsert's
// effect on it is observable.
func ageSourceStamp(t *testing.T, store *Store, uid int) {
	t.Helper()
	if _, err := store.db.Exec(
		`UPDATE watch_progress SET source_updated_at = ? WHERE user_id = ? AND media_id = ?`,
		oldSourceStamp, uid, "tmdb:movie:603"); err != nil {
		t.Fatalf("age source_updated_at: %v", err)
	}
}

func TestUpsertProgressRecordsTheSourceItWasGiven(t *testing.T) {
	db, uid := openIntegrationTestDB(t)
	store := NewStore(db)

	before := time.Now().UTC().Add(-time.Minute)
	saved := sourceProgressUpsert(t, store, uid, "5-imu", "1080p", "tr")

	if saved.SourceProvider != "5-imu" || saved.SourceQuality != "1080p" || saved.SourceLang != "tr" {
		t.Fatalf("saved source = %q/%q/%q, want 5-imu/1080p/tr",
			saved.SourceProvider, saved.SourceQuality, saved.SourceLang)
	}
	if saved.SourceUpdatedAt == nil {
		t.Fatal("source_updated_at is NULL after a write that named a provider")
	}
	if saved.SourceUpdatedAt.Before(before) {
		t.Errorf("source_updated_at = %v, want a timestamp from this write", saved.SourceUpdatedAt)
	}

	// The stored row, not just the returned struct: the SELECT that builds the
	// return value is a second statement that could name the wrong columns.
	var row struct {
		Provider  string     `db:"source_provider"`
		Quality   string     `db:"source_quality"`
		Lang      string     `db:"source_lang"`
		UpdatedAt *time.Time `db:"source_updated_at"`
	}
	if err := db.Get(&row, `SELECT source_provider, source_quality, source_lang, source_updated_at
		FROM watch_progress WHERE user_id = ? AND media_id = ?`, uid, "tmdb:movie:603"); err != nil {
		t.Fatalf("read stored row: %v", err)
	}
	if row.Provider != "5-imu" || row.Quality != "1080p" || row.Lang != "tr" || row.UpdatedAt == nil {
		t.Errorf("stored source = %q/%q/%q/%v, want 5-imu/1080p/tr/timestamp",
			row.Provider, row.Quality, row.Lang, row.UpdatedAt)
	}
}

// TestUpsertProgressKeepsTheSourceWhenNoProviderIsGiven is the ordinary-tick case:
// playback reports its position every few seconds and does not name a provider.
// A tick must not be read as "the viewer stopped using that source".
func TestUpsertProgressKeepsTheSourceWhenNoProviderIsGiven(t *testing.T) {
	db, uid := openIntegrationTestDB(t)
	store := NewStore(db)

	sourceProgressUpsert(t, store, uid, "5-imu", "1080p", "tr")
	ageSourceStamp(t, store, uid)

	saved := sourceProgressUpsert(t, store, uid, "", "", "")

	if saved.SourceProvider != "5-imu" {
		t.Errorf("source_provider = %q after a provider-less tick, want it preserved at 5-imu", saved.SourceProvider)
	}
	if saved.SourceQuality != "1080p" || saved.SourceLang != "tr" {
		t.Errorf("source = %q/%q after a provider-less tick, want 1080p/tr preserved",
			saved.SourceQuality, saved.SourceLang)
	}
	if saved.SourceUpdatedAt == nil {
		t.Fatal("source_updated_at was cleared by a provider-less tick")
	}
	want, err := time.Parse("2006-01-02 15:04:05", oldSourceStamp)
	if err != nil {
		t.Fatalf("parse the seed stamp: %v", err)
	}
	if !saved.SourceUpdatedAt.UTC().Equal(want.UTC()) {
		t.Errorf("source_updated_at = %v after a provider-less tick, want it preserved at %v",
			saved.SourceUpdatedAt.UTC(), want.UTC())
	}

	// The position, meanwhile, must have moved — otherwise this test would pass on
	// a store that simply did nothing.
	if saved.PositionSeconds != 600 {
		t.Errorf("position = %v, want the tick's 600", saved.PositionSeconds)
	}
}

// TestUpsertProgressReplacesTheSourceWhenTheProviderChanges is the retry case: the
// viewer switched mirrors, so the recorded source and its date are the new ones.
// Keeping the old date would make a source look as old as the one it replaced.
func TestUpsertProgressReplacesTheSourceWhenTheProviderChanges(t *testing.T) {
	db, uid := openIntegrationTestDB(t)
	store := NewStore(db)

	sourceProgressUpsert(t, store, uid, "5-imu", "1080p", "tr")
	ageSourceStamp(t, store, uid)

	saved := sourceProgressUpsert(t, store, uid, "1-good", "720p", "en")

	if saved.SourceProvider != "1-good" || saved.SourceQuality != "720p" || saved.SourceLang != "en" {
		t.Errorf("source = %q/%q/%q after switching mirrors, want 1-good/720p/en",
			saved.SourceProvider, saved.SourceQuality, saved.SourceLang)
	}
	if saved.SourceUpdatedAt == nil {
		t.Fatal("source_updated_at is NULL after switching mirrors")
	}
	want, err := time.Parse("2006-01-02 15:04:05", oldSourceStamp)
	if err != nil {
		t.Fatalf("parse the seed stamp: %v", err)
	}
	if !saved.SourceUpdatedAt.After(want) {
		t.Errorf("source_updated_at = %v after switching mirrors, want it stamped now (the seed was %v)",
			saved.SourceUpdatedAt.UTC(), want.UTC())
	}
}

// TestProgressReadsReturnTheSourceColumns covers both read paths the UI uses. They
// are separate SQL statements with hand-written column lists, so one of them
// forgetting a column is exactly the sort of bug that only shows up as an empty
// button in production.
func TestProgressReadsReturnTheSourceColumns(t *testing.T) {
	db, uid := openIntegrationTestDB(t)
	store := NewStore(db)
	ctx := context.Background()

	sourceProgressUpsert(t, store, uid, "5-imu", "1080p", "tr")

	rows, err := store.GetMediaProgress(ctx, uid, "tmdb:movie:603")
	if err != nil {
		t.Fatalf("GetMediaProgress: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("GetMediaProgress returned %d rows, want 1", len(rows))
	}
	got := rows[0]
	if got.SourceProvider != "5-imu" || got.SourceQuality != "1080p" || got.SourceLang != "tr" {
		t.Errorf("GetMediaProgress source = %q/%q/%q, want 5-imu/1080p/tr",
			got.SourceProvider, got.SourceQuality, got.SourceLang)
	}
	if got.SourceUpdatedAt == nil {
		t.Error("GetMediaProgress dropped source_updated_at")
	}

	shelf, err := store.ListContinueWatching(ctx, uid, 20)
	if err != nil {
		t.Fatalf("ListContinueWatching: %v", err)
	}
	if len(shelf) != 1 {
		t.Fatalf("ListContinueWatching returned %d items, want 1", len(shelf))
	}
	item := shelf[0]
	if item.SourceProvider != "5-imu" || item.SourceQuality != "1080p" || item.SourceLang != "tr" {
		t.Errorf("ListContinueWatching source = %q/%q/%q, want 5-imu/1080p/tr",
			item.SourceProvider, item.SourceQuality, item.SourceLang)
	}
	if item.SourceUpdatedAt == nil {
		t.Error("ListContinueWatching dropped source_updated_at")
	}
}

// TestCleanSourceFieldTrimsCapsAndStripsControlCharacters pins the sanitiser the
// three columns share. The limits are the ones the API documents, and each half is
// checked separately because they fail differently: a missing trim leaves visible
// padding, a missing cap lets an arbitrary blob into a row the UI renders, and a
// missing control-character strip puts a newline into a value that ends up in a
// label.
func TestCleanSourceFieldTrimsCapsAndStripsControlCharacters(t *testing.T) {
	long := strings.Repeat("p", 200)
	cases := []struct {
		name  string
		in    string
		limit int
		want  string
	}{
		{"trimmed", "  5-imu  ", 128, "5-imu"},
		{"tab and newline", "5\nimu\t", 128, "5imu"},
		{"control characters removed mid-value", "5-imu\x00\x01\x1f", 128, "5-imu"},
		{"capped at 128", long, 128, strings.Repeat("p", 128)},
		{"capped at 32", strings.Repeat("q", 40), 32, strings.Repeat("q", 32)},
		{"exactly at the limit", strings.Repeat("r", 32), 32, strings.Repeat("r", 32)},
		{"empty stays empty", "", 128, ""},
		{"whitespace only is empty", "   ", 128, ""},
		{"a control character alone is empty", "\x01", 128, ""},
		// The cap counts runes, not bytes: a Turkish or CJK label must not be cut in
		// the middle of a multi-byte character.
		{"capped by rune not byte", strings.Repeat("ğ", 40), 32, strings.Repeat("ğ", 32)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := cleanSourceField(tc.in, tc.limit); got != tc.want {
				t.Errorf("cleanSourceField(%q, %d) = %q, want %q", tc.in, tc.limit, got, tc.want)
			}
		})
	}
}

// TestUpsertProgressClearsQualityAndLangWithoutAProvider records the consequence of
// the rule above: quality and language describe a provider, so they are only
// meaningful beside one. A quality with no provider would render as "720p from
// nowhere".
func TestUpsertProgressClearsQualityAndLangWithoutAProvider(t *testing.T) {
	db, uid := openIntegrationTestDB(t)
	store := NewStore(db)

	saved := sourceProgressUpsert(t, store, uid, "", "1080p", "tr")

	if saved.SourceProvider != "" {
		t.Fatalf("source_provider = %q, want empty", saved.SourceProvider)
	}
	if saved.SourceQuality != "" || saved.SourceLang != "" {
		t.Errorf("source = %q/%q with no provider, want both empty", saved.SourceQuality, saved.SourceLang)
	}
	if saved.SourceUpdatedAt != nil {
		t.Errorf("source_updated_at = %v with no provider, want NULL", saved.SourceUpdatedAt)
	}
}
