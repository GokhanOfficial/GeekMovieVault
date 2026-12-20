package manifests

// outcomes_test.go covers RecordProviderOutcomes, which is the only writer of a
// provider's track record on the streaming path.
//
// The row it writes is what the ranking reads back, so the assertions here are on
// stored values rather than on a return value: a counter added to the wrong column,
// or an EWMA updated without the alpha, is invisible in an error and wrong on the
// next fan-out. Every test drives the injected clock, because last_attempt_at is
// half of what the dead-provider retry window compares.

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/jmoiron/sqlx"
)

// outcomeTolerance is the slack for the EWMA arithmetic: the rates are stored as
// REAL and rebuilt from 0.2 increments, so exact equality would be a test of
// float64 rather than of the formula.
const outcomeTolerance = 1e-9

// outcomeRow is the projection of provider_stats these tests assert on. Every
// field carries an explicit db tag: sqlx maps the rest by name, and a column that
// silently failed to scan would read as a zero the test then "confirms".
type outcomeRow struct {
	ProviderKey   string     `db:"provider_key"`
	MediaType     string     `db:"media_type"`
	Attempts      int64      `db:"attempts"`
	Successes     int64      `db:"successes"`
	Empties       int64      `db:"empties"`
	Timeouts      int64      `db:"timeouts"`
	Failures      int64      `db:"failures"`
	PriorRank     int        `db:"prior_rank"`
	EWMAHit       float64    `db:"ewma_hit"`
	EWMALatencyMS float64    `db:"ewma_latency_ms"`
	LastSuccessAt *time.Time `db:"last_success_at"`
	LastUsedAt    *time.Time `db:"last_used_at"`
	LastAttemptAt *time.Time `db:"last_attempt_at"`
}

// outcomeStore opens a migrated store whose clock is frozen at scoringNow (the
// instant scoring_test.go defines), so a written last_attempt_at is predictable.
func outcomeStore(t *testing.T) *Store {
	t.Helper()
	return openTestStore(t, WithClock(func() time.Time { return scoringNow }))
}

// readOutcome reads one provider_stats row, failing when it is absent.
func readOutcome(t *testing.T, db *sqlx.DB, key, mediaType string) outcomeRow {
	t.Helper()
	var row outcomeRow
	if err := db.Get(&row,
		`SELECT provider_key, media_type, attempts, successes, empties, timeouts, failures,
		        prior_rank, ewma_hit, ewma_latency_ms,
		        last_success_at, last_used_at, last_attempt_at
		   FROM provider_stats WHERE provider_key = ? AND media_type = ?`,
		key, mediaType); err != nil {
		t.Fatalf("read provider_stats(%s, %s): %v", key, mediaType, err)
	}
	return row
}

func countStats(t *testing.T, db *sqlx.DB) int {
	t.Helper()
	var n int
	if err := db.Get(&n, `SELECT COUNT(*) FROM provider_stats`); err != nil {
		t.Fatalf("count provider_stats: %v", err)
	}
	return n
}

func assertOutcomeFloat(t *testing.T, label string, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > outcomeTolerance {
		t.Errorf("%s = %v, want %v", label, got, want)
	}
}

func assertOutcomeCount(t *testing.T, label string, got, want int64) {
	t.Helper()
	if got != want {
		t.Errorf("%s = %d, want %d", label, got, want)
	}
}

// TestRecordProviderOutcomesCountsEachKind writes one of every outcome and asserts
// the four columns it feeds.
//
// The distinctions are the point: an empty answer is NOT a failure (the provider
// answered, it just had nothing), a timeout IS one (it counts twice, in timeouts
// and in failures), and only a source is a success.
func TestRecordProviderOutcomesCountsEachKind(t *testing.T) {
	store := outcomeStore(t)
	ctx := context.Background()

	outcomes := map[string]ProviderOutcome{
		"1-good":   {Kind: OutcomeSource, LatencyMS: 800},
		"1-empty":  {Kind: OutcomeEmpty, LatencyMS: 900},
		"1-slow":   {Kind: OutcomeTimeout, LatencyMS: 120000},
		"1-broken": {Kind: OutcomeError, LatencyMS: 300},
	}
	if err := store.RecordProviderOutcomes(ctx, "movie", outcomes); err != nil {
		t.Fatalf("RecordProviderOutcomes: %v", err)
	}

	good := readOutcome(t, store.DB, "1-good", "movie")
	assertOutcomeCount(t, "good attempts", good.Attempts, 1)
	assertOutcomeCount(t, "good successes", good.Successes, 1)
	assertOutcomeCount(t, "good empties", good.Empties, 0)
	assertOutcomeCount(t, "good timeouts", good.Timeouts, 0)
	assertOutcomeCount(t, "good failures", good.Failures, 0)
	assertOutcomeFloat(t, "good ewma_hit", good.EWMAHit, 1)
	assertOutcomeFloat(t, "good ewma_latency_ms", good.EWMALatencyMS, 800)
	if good.LastSuccessAt == nil {
		t.Error("a source outcome left last_success_at NULL")
	}
	assertSameInstant(t, "good last_attempt_at", good.LastAttemptAt, scoringNow)
	assertSameInstant(t, "good last_used_at", good.LastUsedAt, scoringNow)

	empty := readOutcome(t, store.DB, "1-empty", "movie")
	assertOutcomeCount(t, "empty attempts", empty.Attempts, 1)
	assertOutcomeCount(t, "empty successes", empty.Successes, 0)
	assertOutcomeCount(t, "empty empties", empty.Empties, 1)
	assertOutcomeCount(t, "empty failures", empty.Failures, 0)
	assertOutcomeFloat(t, "empty ewma_hit", empty.EWMAHit, 0)
	if empty.LastSuccessAt != nil {
		t.Error("an empty outcome set last_success_at; only a source is a success")
	}

	slow := readOutcome(t, store.DB, "1-slow", "movie")
	assertOutcomeCount(t, "timeout attempts", slow.Attempts, 1)
	assertOutcomeCount(t, "timeout successes", slow.Successes, 0)
	assertOutcomeCount(t, "timeout timeouts", slow.Timeouts, 1)
	assertOutcomeCount(t, "timeout failures", slow.Failures, 1)
	assertOutcomeFloat(t, "timeout ewma_hit", slow.EWMAHit, 0)

	broken := readOutcome(t, store.DB, "1-broken", "movie")
	assertOutcomeCount(t, "error attempts", broken.Attempts, 1)
	assertOutcomeCount(t, "error failures", broken.Failures, 1)
	assertOutcomeCount(t, "error timeouts", broken.Timeouts, 0)
	assertOutcomeCount(t, "error empties", broken.Empties, 0)
	if broken.LastSuccessAt != nil {
		t.Error("an error outcome set last_success_at")
	}
}

// assertSameInstant compares a stored timestamp with an expected one, in UTC and
// to the second: the column is a DATETIME written from a time.Time, and the driver
// keeps nanoseconds, but a test should not care about the sub-second part.
func assertSameInstant(t *testing.T, label string, got *time.Time, want time.Time) {
	t.Helper()
	if got == nil {
		t.Errorf("%s is NULL, want %v", label, want)
		return
	}
	if delta := got.UTC().Sub(want.UTC()); delta > time.Second || delta < -time.Second {
		t.Errorf("%s = %v, want %v", label, got.UTC(), want.UTC())
	}
}

// TestRecordProviderOutcomesAppliesTheEWMAAlpha is the smoothing arithmetic across
// successive scans: each sample is 20% of the average, and a sample with no latency
// leaves the latency average alone instead of pulling it toward zero.
func TestRecordProviderOutcomesAppliesTheEWMAAlpha(t *testing.T) {
	store := outcomeStore(t)
	ctx := context.Background()

	step := func(o ProviderOutcome, wantHit, wantLatency float64, wantAttempts, wantSuccesses int64) {
		t.Helper()
		if err := store.RecordProviderOutcomes(ctx, "movie", map[string]ProviderOutcome{"1-p": o}); err != nil {
			t.Fatalf("RecordProviderOutcomes(%v): %v", o.Kind, err)
		}
		row := readOutcome(t, store.DB, "1-p", "movie")
		assertOutcomeCount(t, string(o.Kind)+" attempts", row.Attempts, wantAttempts)
		assertOutcomeCount(t, string(o.Kind)+" successes", row.Successes, wantSuccesses)
		assertOutcomeFloat(t, string(o.Kind)+" ewma_hit", row.EWMAHit, wantHit)
		assertOutcomeFloat(t, string(o.Kind)+" ewma_latency_ms", row.EWMALatencyMS, wantLatency)
	}

	// The first sample SEEDS both averages: there is no history to blend with.
	step(ProviderOutcome{Kind: OutcomeSource, LatencyMS: 1000}, 1, 1000, 1, 1)
	// A miss: 1 + 0.2*(0-1) = 0.8. No latency in the sample, so the average stays.
	step(ProviderOutcome{Kind: OutcomeEmpty}, 0.8, 1000, 2, 1)
	// A slower hit: 0.8 + 0.2*(1-0.8) = 0.84, 1000 + 0.2*(3000-1000) = 1400.
	step(ProviderOutcome{Kind: OutcomeSource, LatencyMS: 3000}, 0.84, 1400, 3, 2)
}

// TestRecordProviderOutcomesKeepsTheLastLatencyWhenAScanHasNone covers the
// zero-latency branches on both sides of the insert: a miss must not drag a real
// measurement to zero, and a real measurement must replace the initial zero
// instead of being averaged with it.
func TestRecordProviderOutcomesKeepsTheLastLatencyWhenAScanHasNone(t *testing.T) {
	store := outcomeStore(t)
	ctx := context.Background()

	// Established measurement, then a sample with no latency at all.
	if err := store.RecordProviderOutcomes(ctx, "movie",
		map[string]ProviderOutcome{"1-p": {Kind: OutcomeSource, LatencyMS: 2000}}); err != nil {
		t.Fatalf("first sample: %v", err)
	}
	if err := store.RecordProviderOutcomes(ctx, "movie",
		map[string]ProviderOutcome{"1-p": {Kind: OutcomeSource, LatencyMS: 0}}); err != nil {
		t.Fatalf("second sample: %v", err)
	}
	row := readOutcome(t, store.DB, "1-p", "movie")
	assertOutcomeFloat(t, "ewma_latency_ms after a zero sample", row.EWMALatencyMS, 2000)
	assertOutcomeFloat(t, "ewma_hit after a second hit", row.EWMAHit, 1)

	// A row created by a sample with no latency starts at zero, and the next real
	// measurement takes over rather than being halved against it.
	if err := store.RecordProviderOutcomes(ctx, "movie",
		map[string]ProviderOutcome{"1-q": {Kind: OutcomeEmpty}}); err != nil {
		t.Fatalf("first sample for 1-q: %v", err)
	}
	created := readOutcome(t, store.DB, "1-q", "movie")
	assertOutcomeFloat(t, "fresh ewma_latency_ms", created.EWMALatencyMS, 0)

	if err := store.RecordProviderOutcomes(ctx, "movie",
		map[string]ProviderOutcome{"1-q": {Kind: OutcomeSource, LatencyMS: 2500}}); err != nil {
		t.Fatalf("second sample for 1-q: %v", err)
	}
	row = readOutcome(t, store.DB, "1-q", "movie")
	assertOutcomeFloat(t, "ewma_latency_ms after the first real sample", row.EWMALatencyMS, 2500)
	assertOutcomeFloat(t, "ewma_hit after the first hit", row.EWMAHit, EWMAAlpha)
}

// TestRecordProviderOutcomesPrefersTheFirstSourceLatency pins the relay's contract:
// what a provider is scored on is the time to its FIRST source, so a settlement
// that carries both numbers must use FirstSourceMS.
func TestRecordProviderOutcomesPrefersTheFirstSourceLatency(t *testing.T) {
	store := outcomeStore(t)
	ctx := context.Background()

	if err := store.RecordProviderOutcomes(ctx, "movie", map[string]ProviderOutcome{
		"1-p": {Kind: OutcomeSource, LatencyMS: 500, FirstSourceMS: 9000},
	}); err != nil {
		t.Fatalf("RecordProviderOutcomes: %v", err)
	}
	row := readOutcome(t, store.DB, "1-p", "movie")
	assertOutcomeFloat(t, "ewma_latency_ms", row.EWMALatencyMS, 9000)

	// Without a first-source measurement the settlement's own latency is used.
	if err := store.RecordProviderOutcomes(ctx, "movie", map[string]ProviderOutcome{
		"1-q": {Kind: OutcomeSource, LatencyMS: 750},
	}); err != nil {
		t.Fatalf("RecordProviderOutcomes: %v", err)
	}
	fallback := readOutcome(t, store.DB, "1-q", "movie")
	assertOutcomeFloat(t, "fallback ewma_latency_ms", fallback.EWMALatencyMS, 750)
}

// TestRecordProviderOutcomesIgnoresAnonymousEntries is the "no sample" rule: a
// provider key the relay could not name, or a kind this build does not know, must
// leave the table untouched rather than write a row nothing can be ranked by.
func TestRecordProviderOutcomesIgnoresAnonymousEntries(t *testing.T) {
	store := outcomeStore(t)
	ctx := context.Background()

	outcomes := map[string]ProviderOutcome{
		"":       {Kind: OutcomeSource, LatencyMS: 100},
		"1-spin": {Kind: OutcomeKind("invented")},
	}
	if err := store.RecordProviderOutcomes(ctx, "movie", outcomes); err != nil {
		t.Fatalf("RecordProviderOutcomes: %v", err)
	}
	if got := countStats(t, store.DB); got != 0 {
		t.Fatalf("%d rows were written for entries that carry no outcome", got)
	}
}

// TestRecordProviderOutcomesIsANoOpWithoutAStore is the nil guard the relay relies
// on: it calls the store after every run, and a Handler wired without a manifest
// store must not panic there.
func TestRecordProviderOutcomesIsANoOpWithoutAStore(t *testing.T) {
	ctx := context.Background()
	outcomes := map[string]ProviderOutcome{"1-p": {Kind: OutcomeSource, LatencyMS: 10}}

	var nilStore *Store
	if err := nilStore.RecordProviderOutcomes(ctx, "movie", outcomes); err != nil {
		t.Errorf("nil store: %v", err)
	}
	if err := (&Store{}).RecordProviderOutcomes(ctx, "movie", outcomes); err != nil {
		t.Errorf("store with no database: %v", err)
	}

	store := outcomeStore(t)
	if err := store.RecordProviderOutcomes(ctx, "", outcomes); err != nil {
		t.Errorf("empty media type: %v", err)
	}
	if err := store.RecordProviderOutcomes(ctx, "movie", nil); err != nil {
		t.Errorf("nil outcomes: %v", err)
	}
	if got := countStats(t, store.DB); got != 0 {
		t.Fatalf("%d rows were written by a no-op call", got)
	}
}

// TestRecordProviderOutcomesKeepsMediaTypesApart guards the second half of the
// primary key: one provider can be fast for films and useless for series, and a
// write that ignored media_type would blur the two into one row.
func TestRecordProviderOutcomesKeepsMediaTypesApart(t *testing.T) {
	store := outcomeStore(t)
	ctx := context.Background()

	if err := store.RecordProviderOutcomes(ctx, "movie",
		map[string]ProviderOutcome{"1-p": {Kind: OutcomeSource, LatencyMS: 100}}); err != nil {
		t.Fatalf("movie: %v", err)
	}
	if err := store.RecordProviderOutcomes(ctx, "series",
		map[string]ProviderOutcome{"1-p": {Kind: OutcomeTimeout}}); err != nil {
		t.Fatalf("series: %v", err)
	}

	movie := readOutcome(t, store.DB, "1-p", "movie")
	series := readOutcome(t, store.DB, "1-p", "series")
	assertOutcomeCount(t, "movie successes", movie.Successes, 1)
	assertOutcomeCount(t, "movie timeouts", movie.Timeouts, 0)
	assertOutcomeCount(t, "series successes", series.Successes, 0)
	assertOutcomeCount(t, "series timeouts", series.Timeouts, 1)
	if got := countStats(t, store.DB); got != 2 {
		t.Fatalf("%d rows for two media types, want 2", got)
	}
}

// TestRecordProviderOutcomesLeavesThePriorRankAlone is the interaction with
// provider_stats: the measured rank is written when a manifest syncs, and a scan must not
// reset it to the unmeasured default.
func TestRecordProviderOutcomesLeavesThePriorRankAlone(t *testing.T) {
	store := outcomeStore(t)
	ctx := context.Background()

	store.DB.MustExec(
		`INSERT INTO provider_stats (provider_key, media_type, prior_rank) VALUES (?, ?, ?)`,
		"1-p", "movie", 7)
	if err := store.RecordProviderOutcomes(ctx, "movie",
		map[string]ProviderOutcome{"1-p": {Kind: OutcomeSource, LatencyMS: 400}}); err != nil {
		t.Fatalf("RecordProviderOutcomes: %v", err)
	}
	row := readOutcome(t, store.DB, "1-p", "movie")
	if row.PriorRank != 7 {
		t.Errorf("prior_rank = %d, want the seeded 7", row.PriorRank)
	}
	assertOutcomeCount(t, "attempts", row.Attempts, 1)
}
