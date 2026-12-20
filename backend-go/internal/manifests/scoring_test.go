package manifests

// scoring_test.go covers the hybrid ranking in scoring.go: the maths in a single
// row's calculate(), and the pool/order SQL behind ProviderScores and
// ProviderOrder.
//
// Two properties shape every test here. The first is that the clock is INJECTED
// (store.now through WithClock), because decay and the dead-provider retry window
// are both age comparisons: a test that read the wall clock would either need to
// sleep two weeks or could not assert an exact score. The second is that the
// expectations are written as numbers, not as "greater than the other one", so a
// changed prior strength or a moved half-life fails here instead of quietly
// reordering production traffic.

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"
	"testing"
	"time"
)

const scoreTolerance = 1e-9

// scoringNow is the instant every scoring test computes from. A fixed date, not
// time.Now(): last_attempt_at values are written as absolute timestamps and read
// back through the driver, so a moving "now" would make the ages (and the scores
// derived from them) drift between runs.
var scoringNow = time.Date(2026, 3, 4, 12, 0, 0, 0, time.UTC)

// scoreStore opens a migrated store whose clock is frozen at scoringNow, which is
// what makes calculate()'s age arithmetic exact.
func scoreStore(t *testing.T) *Store {
	t.Helper()
	return openTestStore(t, WithClock(func() time.Time { return scoringNow }))
}

// providerCategoryRow is one manifest_providers row for a provider in the given
// pools. The ids are deliberately not in measuredProviderPriors: a seeded prior
// would overwrite prior_rank and make the tie-breakers in these tests assert a
// number the test did not choose.
func providerCategoryRow(id string, categories ...string) ProviderRow {
	return ProviderRow{
		ProviderID: id,
		Name:       strings.ToUpper(id),
		Filename:   "providers/" + id + ".js",
		Categories: categories,
	}
}

// seedScoringManifest inserts a manifest and its provider rows. has_http_streams
// is a parameter because it decides whether the addon half of the pool query
// contributes a "<id>-stream" key.
func seedScoringManifest(t *testing.T, store *Store, id int, enabled, httpStreams bool, rows ...ProviderRow) {
	t.Helper()
	store.DB.MustExec(
		`INSERT INTO manifests (id, url, label, enabled, sort_order, has_http_streams)
		 VALUES (?, ?, ?, ?, ?, ?)`,
		id,
		fmt.Sprintf("https://manifest-%d.example.test/manifest.json", id),
		fmt.Sprintf("Manifest %d", id),
		enabled,
		id*10,
		httpStreams)
	if len(rows) == 0 {
		return
	}
	if err := store.ReplaceProviders(context.Background(), strconv.Itoa(id), rows); err != nil {
		t.Fatalf("ReplaceProviders(%d): %v", id, err)
	}
}

// statSeed is one provider_stats row. The zero value of the counters is
// meaningful (an unmeasured provider), so the fields are explicit rather than
// inferred from omissions.
type statSeed struct {
	key           string
	mediaType     string
	attempts      int64
	successes     int64
	priorRank     int
	ewmaHit       float64
	ewmaLatencyMS float64
	lastAttemptAt *time.Time
}

// seedProviderStat writes one stats row. A zero priorRank means "unmeasured",
// which is 1000 in the schema (see migration 009), so it is spelled out here
// rather than left to SQLite's default: the ordering tests then depend on this
// helper's documented meaning.
func seedProviderStat(t *testing.T, store *Store, s statSeed) {
	t.Helper()
	if s.mediaType == "" {
		s.mediaType = "movie"
	}
	if s.priorRank == 0 {
		s.priorRank = 1000
	}
	var lastAttempt any
	if s.lastAttemptAt != nil {
		lastAttempt = *s.lastAttemptAt
	}
	store.DB.MustExec(
		`INSERT INTO provider_stats
		   (provider_key, media_type, attempts, successes, prior_rank,
		    ewma_hit, ewma_latency_ms, last_attempt_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		s.key, s.mediaType, s.attempts, s.successes, s.priorRank,
		s.ewmaHit, s.ewmaLatencyMS, lastAttempt)
}

// statTemplate is the row a test starts from before overriding the one field it
// is about: a provider with a known track record, attempted just now.
func statTemplate(attempts int64, ewmaHit float64) ProviderScoreOut {
	last := scoringNow
	return ProviderScoreOut{
		ProviderKey:   "candidate",
		MediaType:     "movie",
		Attempts:      attempts,
		EWMAHit:       ewmaHit,
		PriorRank:     1000,
		LastAttemptAt: &last,
	}
}

func assertScoreClose(t *testing.T, label string, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > scoreTolerance {
		t.Errorf("%s = %v, want %v", label, got, want)
	}
}

func assertStatus(t *testing.T, label, got, want string) {
	t.Helper()
	if got != want {
		t.Errorf("%s status = %q, want %q", label, got, want)
	}
}

// scoreKeys projects a ProviderScores answer onto its keys, in the order the
// ranking produced.
func scoreKeys(rows []ProviderScoreOut) []string {
	out := make([]string, len(rows))
	for i := range rows {
		out[i] = rows[i].ProviderKey
	}
	return out
}

func mustProviderOrder(t *testing.T, store *Store, mediaType string) []string {
	t.Helper()
	order, err := store.ProviderOrder(context.Background(), mediaType)
	if err != nil {
		t.Fatalf("ProviderOrder(%q): %v", mediaType, err)
	}
	return order
}

func mustStreamOrder(t *testing.T, store *Store, mediaType string) []string {
	t.Helper()
	order, err := store.ProviderOrderForStream(context.Background(), mediaType)
	if err != nil {
		t.Fatalf("ProviderOrderForStream(%q): %v", mediaType, err)
	}
	return order
}

func sameStringSet(t *testing.T, label string, got, want []string) {
	t.Helper()
	seen := make(map[string]int, len(got))
	for _, key := range got {
		seen[key]++
	}
	for _, key := range want {
		seen[key]--
	}
	for key, n := range seen {
		if n > 0 {
			t.Errorf("%s contains %q, which it should not", label, key)
		}
		if n < 0 {
			t.Errorf("%s is missing %q", label, key)
		}
	}
}

// ---------------------------------------------------------------------------
// calculate
// ---------------------------------------------------------------------------

// TestCalculateGivesAnUnmeasuredProviderTheExplorePrior pins the prior itself.
//
// 0.35 is the hit rate the three virtual misses/scans express. A brand new
// provider must land exactly there, be marked explore (so it is eligible for a
// first-wave slot) and carry no latency penalty.
func TestCalculateGivesAnUnmeasuredProviderTheExplorePrior(t *testing.T) {
	row := ProviderScoreOut{ProviderKey: "fresh", MediaType: "movie"}
	row.calculate(scoringNow)

	assertScoreClose(t, "score", row.Score, PriorHit)
	assertStatus(t, "fresh", row.Status, "explore")
	if row.EWMAHit != 0 || row.Attempts != 0 {
		t.Errorf("calculate() mutated the inputs: hit=%v attempts=%d", row.EWMAHit, row.Attempts)
	}
}

// TestCalculateSmoothsAYoungRowTowardItsObservations is the Laplace property.
//
// One good scan must not make a provider "100% reliable": at one attempt the
// three prior scans still hold three quarters of the weight. As attempts grow the
// estimate moves toward the observation, from either side, and never reaches the
// extreme.
func TestCalculateSmoothsAYoungRowTowardItsObservations(t *testing.T) {
	// attempts=1: hit = (1*1 + 0.35*3) / (1 + 3) and (0 + 1.05) / 4.
	perfect := statTemplate(1, 1)
	perfect.calculate(scoringNow)
	assertScoreClose(t, "one perfect scan", perfect.Score, 2.05/4)

	failed := statTemplate(1, 0)
	failed.calculate(scoringNow)
	assertScoreClose(t, "one failed scan", failed.Score, 1.05/4)

	if failed.Score >= PriorHit || perfect.Score <= PriorHit {
		t.Fatalf("one observation did not bracket the prior: failed=%v perfect=%v prior=%v",
			failed.Score, perfect.Score, PriorHit)
	}

	// Monotonic in attempts, from both sides, and bounded by the observation.
	prevPerfect, prevFailed := 0.0, math.Inf(1)
	for _, attempts := range []int64{1, 3, 5} {
		p := statTemplate(attempts, 1)
		p.calculate(scoringNow)
		if p.Score <= prevPerfect {
			t.Errorf("a perfect hit rate at %d attempts scores %v, not above %v", attempts, p.Score, prevPerfect)
		}
		if p.Score >= 1 {
			t.Errorf("a perfect hit rate at %d attempts reached %v; smoothing has stopped", attempts, p.Score)
		}
		prevPerfect = p.Score

		f := statTemplate(attempts, 0)
		f.calculate(scoringNow)
		if f.Score >= prevFailed {
			t.Errorf("a zero hit rate at %d attempts scores %v, not below %v", attempts, f.Score, prevFailed)
		}
		if f.Score <= 0 {
			t.Errorf("a zero hit rate at %d attempts reached %v; smoothing has stopped", attempts, f.Score)
		}
		prevFailed = f.Score
	}
}

// TestCalculateCapsTheUsageBonus checks both ends of the bonus: it is 1.0 with no
// uses, and it stops at MaxUsageBonus (1.5) rather than growing with the log.
func TestCalculateCapsTheUsageBonus(t *testing.T) {
	unused := ProviderScoreOut{MediaType: "movie"}
	unused.calculate(scoringNow)
	assertScoreClose(t, "no uses", unused.Score, PriorHit)

	modest := ProviderScoreOut{MediaType: "movie", Uses: 10}
	modest.calculate(scoringNow)
	assertScoreClose(t, "10 uses", modest.Score, PriorHit*min(MaxUsageBonus, 1+math.Log1p(10)*UsageWeight))

	// ln1p(79)*0.12 > 0.5, so anything from here up is clamped.
	for _, uses := range []int64{100, 5000, 1_000_000} {
		capped := ProviderScoreOut{MediaType: "movie", Uses: uses}
		capped.calculate(scoringNow)
		assertScoreClose(t, fmt.Sprintf("%d uses", uses), capped.Score, PriorHit*MaxUsageBonus)
	}
}

// TestCalculatePenalisesLatency pins the divisor: 1 + ms/10000, so ten seconds
// halves the score and twenty seconds thirds it.
func TestCalculatePenalisesLatency(t *testing.T) {
	cases := []struct {
		name  string
		ms    float64
		scale float64
	}{
		{"instant", 0, 1},
		{"10s", LatencyScaleMS, 2},
		{"20s", 2 * LatencyScaleMS, 3},
	}
	for _, tc := range cases {
		row := ProviderScoreOut{MediaType: "movie", EWMALatencyMS: tc.ms}
		row.calculate(scoringNow)
		assertScoreClose(t, tc.name, row.Score, PriorHit/tc.scale)
	}

	// A negative latency is a zero sample, not a bonus.
	negative := ProviderScoreOut{MediaType: "movie", EWMALatencyMS: -5000}
	negative.calculate(scoringNow)
	assertScoreClose(t, "negative latency", negative.Score, PriorHit)
}

// TestCalculateRanksSpeedAndReliabilityTogether is the product's ordering rule at
// the row level: a provider that answers quickly AND usually has an answer beats one
// that is merely fast (and useless) and one that is reliable but slow.
func TestCalculateRanksSpeedAndReliabilityTogether(t *testing.T) {
	fastAndReliable := statTemplate(20, 0.9)
	fastAndReliable.EWMALatencyMS = 800

	fastButUseless := statTemplate(20, 0.1)
	fastButUseless.EWMALatencyMS = 800

	reliableButSlow := statTemplate(20, 0.9)
	reliableButSlow.EWMALatencyMS = 20000

	for _, row := range []*ProviderScoreOut{&fastAndReliable, &fastButUseless, &reliableButSlow} {
		row.calculate(scoringNow)
	}

	if !(fastAndReliable.Score > fastButUseless.Score) {
		t.Errorf("a useless provider scored %v against %v: the hit rate is not weighted",
			fastButUseless.Score, fastAndReliable.Score)
	}
	if !(fastAndReliable.Score > reliableButSlow.Score) {
		t.Errorf("a very slow provider scored %v against %v: latency is not weighted",
			reliableButSlow.Score, fastAndReliable.Score)
	}
	// Every score stays a finite number: a zero divisor would surface here as NaN or
	// +Inf and would sort unpredictably rather than badly.
	for name, row := range map[string]float64{
		"fast and reliable": fastAndReliable.Score,
		"fast but useless":  fastButUseless.Score,
		"reliable but slow": reliableButSlow.Score,
	} {
		if math.IsNaN(row) || math.IsInf(row, 0) || row <= 0 {
			t.Errorf("%s score is %v, want a positive finite number", name, row)
		}
	}
}

// TestCalculateDecaysByHalfEveryFourteenDays asserts the half-life as an
// equivalence rather than as a re-derived formula: ten attempts a fortnight ago
// must be worth exactly five attempts made now, which is what "confidence halves
// every two weeks" means.
func TestCalculateDecaysByHalfEveryFourteenDays(t *testing.T) {
	twoWeeksAgo := scoringNow.Add(-ScoreHalfLife)
	stale := statTemplate(10, 1)
	stale.LastAttemptAt = &twoWeeksAgo
	stale.calculate(scoringNow)

	fresh := statTemplate(5, 1)
	fresh.calculate(scoringNow)

	assertScoreClose(t, "10 attempts 14 days old vs 5 now", stale.Score, fresh.Score)
	if stale.Status != "active" {
		t.Errorf("a stale row's status = %q, want active (only the dead window is 6h)", stale.Status)
	}

	// And the shape around it: fresher is better, a month old is worse still.
	newer := statTemplate(10, 1)
	newer.calculate(scoringNow)
	if !(newer.Score > stale.Score) {
		t.Errorf("a fresh row (%v) did not beat its two-week-old twin (%v)", newer.Score, stale.Score)
	}

	aMonthAgo := scoringNow.Add(-2 * ScoreHalfLife)
	ancient := statTemplate(10, 1)
	ancient.LastAttemptAt = &aMonthAgo
	ancient.calculate(scoringNow)
	if !(stale.Score > ancient.Score) {
		t.Errorf("a two-week-old row (%v) did not beat a four-week-old one (%v)", stale.Score, ancient.Score)
	}
}

// TestCalculateMarksAProviderDeadOnlyInsideTheRetryWindow is the retry ladder: a
// provider is dead only while it has enough attempts, a thin hit rate, AND its
// last attempt is recent. Outside six hours it is a candidate again, which is what
// makes the retry automatic instead of permanent.
func TestCalculateMarksAProviderDeadOnlyInsideTheRetryWindow(t *testing.T) {
	hoursAgo := func(h int) *time.Time {
		at := scoringNow.Add(-time.Duration(h) * time.Hour)
		return &at
	}

	cases := []struct {
		name      string
		attempts  int64
		ewmaHit   float64
		last      *time.Time
		wantState string
	}{
		{"five attempts, thin rate, one hour ago", 5, 0.04, hoursAgo(1), "dead"},
		{"five attempts, thin rate, just now", 5, 0.0, hoursAgo(0), "dead"},
		{"four attempts, thin rate", 4, 0.04, hoursAgo(1), "active"},
		{"five attempts, rate at the threshold", 5, DeadHitThreshold, hoursAgo(1), "active"},
		{"five attempts, thin rate, seven hours ago", 5, 0.0, hoursAgo(7), "active"},
		{"five attempts, thin rate, never attempted", 5, 0.0, nil, "active"},
		{"two attempts", 2, 0.0, hoursAgo(1), "explore"},
		{"healthy", 20, 0.9, hoursAgo(1), "active"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			row := ProviderScoreOut{ProviderKey: "p", MediaType: "movie",
				Attempts: tc.attempts, EWMAHit: tc.ewmaHit, LastAttemptAt: tc.last}
			row.calculate(scoringNow)
			assertStatus(t, tc.name, row.Status, tc.wantState)
		})
	}
}

// ---------------------------------------------------------------------------
// ProviderScores: the pool query
// ---------------------------------------------------------------------------

// TestProviderScoresKeepsTheMediaPoolsApart is the isolation rule, including the
// two asymmetries the query encodes:
//
//   - anime falls back to a manifest's series providers ONLY when that manifest
//     declares no anime category (the same rule Registry.pool applies), so a
//     bundle that has real anime scrapers does not leak its series ones in;
//   - a disabled manifest or a disabled provider contributes nothing, but a key
//     that exists only in provider_stats still ranks, which is what keeps a
//     temporarily unsynced provider in the order.
func TestProviderScoresKeepsTheMediaPoolsApart(t *testing.T) {
	store := scoreStore(t)
	seedScoringManifest(t, store, 1, true, false,
		providerCategoryRow("p_movie", "movie"),
		providerCategoryRow("p_series", "series"),
		providerCategoryRow("p_anime", "anime"))
	// A series-only manifest: its provider has to appear in the anime pool.
	seedScoringManifest(t, store, 2, true, false, providerCategoryRow("s_fallback", "series"))
	// A manifest with real anime scrapers: its series provider must NOT.
	seedScoringManifest(t, store, 3, true, false,
		providerCategoryRow("a_series", "series"),
		providerCategoryRow("a_anime", "anime"))
	// Disabled manifest: nothing of it may rank.
	seedScoringManifest(t, store, 4, false, false, providerCategoryRow("d_movie", "movie"))
	// Stats-only keys, one per pool.
	seedProviderStat(t, store, statSeed{key: "ghost-movie", mediaType: "movie"})
	seedProviderStat(t, store, statSeed{key: "ghost-series", mediaType: "series"})

	cases := []struct {
		mediaType string
		want      []string
	}{
		{"movie", []string{"1-p_movie", "ghost-movie"}},
		{"series", []string{"1-p_series", "2-s_fallback", "3-a_series", "ghost-series"}},
		{"anime", []string{"1-p_anime", "2-s_fallback", "3-a_anime"}},
	}
	for _, tc := range cases {
		t.Run(tc.mediaType, func(t *testing.T) {
			rows, err := store.ProviderScores(context.Background(), tc.mediaType)
			if err != nil {
				t.Fatalf("ProviderScores(%q): %v", tc.mediaType, err)
			}
			keys := scoreKeys(rows)
			sameStringSet(t, tc.mediaType+" pool", keys, tc.want)
			if len(keys) != len(tc.want) {
				t.Fatalf("%s pool has %d keys %v, want %d", tc.mediaType, len(keys), keys, len(tc.want))
			}
			for _, row := range rows {
				if row.MediaType != tc.mediaType {
					t.Errorf("row %s carries media_type %q in the %q pool", row.ProviderKey, row.MediaType, tc.mediaType)
				}
			}
		})
	}

	// A disabled provider inside an enabled manifest is out too.
	seedScoringManifest(t, store, 5, true, false,
		providerCategoryRow("off", "movie"),
		providerCategoryRow("on", "movie"))
	if err := store.SetProviderEnabled(context.Background(), "5", "off", false); err != nil {
		t.Fatalf("SetProviderEnabled: %v", err)
	}
	rows, err := store.ProviderScores(context.Background(), "movie")
	if err != nil {
		t.Fatalf("ProviderScores: %v", err)
	}
	sameStringSet(t, "movie pool after disabling one provider", scoreKeys(rows),
		[]string{"1-p_movie", "5-on", "ghost-movie"})
}

// TestProviderScoresSortsByScoreThenPriorRank covers the three ordering rules:
// score descending, dead providers last regardless of score, and prior_rank as a
// tie-breaker ONLY (it must not move a score).
func TestProviderScoresSortsByScoreThenPriorRank(t *testing.T) {
	store := scoreStore(t)
	now := scoringNow
	hourAgo := now.Add(-time.Hour)

	seedProviderStat(t, store, statSeed{key: "high", attempts: 20, successes: 20, ewmaHit: 1, lastAttemptAt: &now})
	seedProviderStat(t, store, statSeed{key: "mid", attempts: 10, successes: 5, ewmaHit: 0.5, lastAttemptAt: &now})
	seedProviderStat(t, store, statSeed{key: "low", attempts: 5, successes: 1, ewmaHit: 0.1, lastAttemptAt: &hourAgo})
	// Identical stats, opposite priors: the tie is broken by the prior and by
	// nothing else.
	seedProviderStat(t, store, statSeed{key: "tieA", attempts: 4, ewmaHit: 0, priorRank: 7, lastAttemptAt: &now})
	seedProviderStat(t, store, statSeed{key: "tieB", attempts: 4, ewmaHit: 0, priorRank: 300, lastAttemptAt: &now})
	// Lowest score of all, but dead: it belongs after every live provider.
	seedProviderStat(t, store, statSeed{key: "dying", attempts: 8, ewmaHit: 0.01, lastAttemptAt: &hourAgo})

	rows, err := store.ProviderScores(context.Background(), "movie")
	if err != nil {
		t.Fatalf("ProviderScores: %v", err)
	}
	want := []string{"high", "mid", "low", "tieA", "tieB", "dying"}
	got := scoreKeys(rows)
	if len(got) != len(want) {
		t.Fatalf("got %d rows %v, want %v", len(got), got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("rank %d = %q, want %q (full order %v)", i, got[i], want[i], got)
		}
	}

	byKey := make(map[string]ProviderScoreOut, len(rows))
	for _, row := range rows {
		byKey[row.ProviderKey] = row
	}
	if byKey["tieA"].Score != byKey["tieB"].Score {
		t.Errorf("prior_rank changed the score: tieA=%v tieB=%v", byKey["tieA"].Score, byKey["tieB"].Score)
	}
	if byKey["dying"].Status != "dead" {
		t.Errorf("dying status = %q, want dead", byKey["dying"].Status)
	}
	// Ordering is a total order: two calls cannot disagree.
	again, err := store.ProviderScores(context.Background(), "movie")
	if err != nil {
		t.Fatalf("ProviderScores (second call): %v", err)
	}
	if strings.Join(scoreKeys(again), ",") != strings.Join(got, ",") {
		t.Errorf("ProviderScores is not deterministic: %v then %v", got, scoreKeys(again))
	}
}

// ---------------------------------------------------------------------------
// ProviderOrder: the legacy switch
// ---------------------------------------------------------------------------

// TestProviderOrderRollsBackToLegacyWithTheEnvSwitch is the kill switch. The
// legacy SQL is a different rule (bucket by failure, then prior rank, then
// success rate), so the two orders are asserted to DIFFER: an env var that is read
// and then ignored is the failure this test exists for.
func TestProviderOrderRollsBackToLegacyWithTheEnvSwitch(t *testing.T) {
	store := scoreStore(t)
	// A prior-ranked provider with no attempts, an unmeasured cold one, a decent
	// one, and one that has been tried and always failed.
	seedProviderStat(t, store, statSeed{key: "prior5", priorRank: 5})
	seedProviderStat(t, store, statSeed{key: "cold", attempts: 1, successes: 0})
	seedProviderStat(t, store, statSeed{key: "good", attempts: 2, successes: 2, ewmaHit: 1})
	seedProviderStat(t, store, statSeed{key: "dead", attempts: 5, successes: 0})

	scored := mustProviderOrder(t, store, "movie")

	for _, value := range []string{"legacy", "LEGACY", " legacy "} {
		t.Run("PROVIDER_SCORING="+value, func(t *testing.T) {
			t.Setenv("PROVIDER_SCORING", value)
			order := mustProviderOrder(t, store, "movie")
			want := []string{"prior5", "good", "cold", "dead"}
			if strings.Join(order, ",") != strings.Join(want, ",") {
				t.Fatalf("legacy order = %v, want %v", order, want)
			}
			if strings.Join(order, ",") == strings.Join(scored, ",") {
				t.Fatalf("the legacy switch returned the scored order %v; the env var is not wired", order)
			}
		})
	}

	// Any other value keeps the scored path.
	t.Run("PROVIDER_SCORING=hybrid", func(t *testing.T) {
		t.Setenv("PROVIDER_SCORING", "hybrid")
		order := mustProviderOrder(t, store, "movie")
		if strings.Join(order, ",") != strings.Join(scored, ",") {
			t.Fatalf("order with PROVIDER_SCORING=hybrid = %v, want the scored order %v", order, scored)
		}
	})
}

// ---------------------------------------------------------------------------
// ProviderOrderForStream: exploration slots
// ---------------------------------------------------------------------------

// seedWarmPool writes a pool that ranks the way the explore tests need: ten
// providers with a strong measured record (the first wave) and the given explore
// candidates behind them.
//
// The actives share one score, so their order is the provider key's; an explore
// candidate is "colder" the older its last attempt, and one with no stats row at
// all is the coldest there is (NULL sorts first).
func seedWarmPool(t *testing.T, store *Store, explore ...string) {
	t.Helper()
	rows := make([]ProviderRow, 0, FirstWaveSize+len(explore))
	for i := 0; i < FirstWaveSize; i++ {
		rows = append(rows, providerCategoryRow(fmt.Sprintf("a%02d", i), "movie"))
	}
	for _, id := range explore {
		rows = append(rows, providerCategoryRow(id, "movie"))
	}
	seedScoringManifest(t, store, 1, true, false, rows...)

	now := scoringNow
	for i := 0; i < FirstWaveSize; i++ {
		seedProviderStat(t, store, statSeed{
			key:           fmt.Sprintf("1-a%02d", i),
			attempts:      10,
			successes:     10,
			ewmaHit:       1,
			lastAttemptAt: &now,
		})
	}
}

// TestProviderOrderForStreamInterleavesExploreCandidates is the warm-pool case:
// two explore scans take the reserved positions (2 and 6) and everything else
// keeps its rank, so the second source on screen can arrive from a provider the
// order has never seen before.
func TestProviderOrderForStreamInterleavesExploreCandidates(t *testing.T) {
	store := scoreStore(t)
	seedWarmPool(t, store, "e0", "e1", "e2")
	// e0 has no stats row at all; e1 was tried three hours ago, e2 one hour ago.
	threeHoursAgo := scoringNow.Add(-3 * time.Hour)
	hourAgo := scoringNow.Add(-time.Hour)
	seedProviderStat(t, store, statSeed{key: "1-e1", attempts: 0, lastAttemptAt: &threeHoursAgo})
	seedProviderStat(t, store, statSeed{key: "1-e2", attempts: 0, lastAttemptAt: &hourAgo})

	listed := mustProviderOrder(t, store, "movie")
	streamed := mustStreamOrder(t, store, "movie")

	want := []string{
		"1-a00", "1-a01", "1-e0", "1-a02", "1-a03", "1-a04", "1-e1",
		"1-a05", "1-a06", "1-a07", "1-a08", "1-a09", "1-e2",
	}
	if strings.Join(streamed, ",") != strings.Join(want, ",") {
		t.Fatalf("stream order = %v\nwant %v", streamed, want)
	}
	// The JSON listing is untouched: same keys, no promotion.
	if len(listed) != len(want) {
		t.Fatalf("listing has %d keys, want %d: %v", len(listed), len(want), listed)
	}
	for i := 0; i < FirstWaveSize; i++ {
		if listed[i] != fmt.Sprintf("1-a%02d", i) {
			t.Fatalf("listing order was rearranged at %d: %v", i, listed)
		}
	}
	// The two chosen candidates are the coldest ones, and the warmest stays last.
	if streamed[len(streamed)-1] != "1-e2" {
		t.Errorf("the warmest explore candidate is at %d, want last: %v", len(streamed)-1, streamed)
	}
}

// TestProviderOrderForStreamPicksTheColdestCandidates is the determinism rule: the
// selection is by last_attempt_at ascending with NULL first, then by prior rank
// and key — so two identical calls agree and a provider that has never been tried
// is preferred over one tried an hour ago.
func TestProviderOrderForStreamPicksTheColdestCandidates(t *testing.T) {
	store := scoreStore(t)
	seedWarmPool(t, store, "e_a", "e_b", "e_c", "e_d")
	hourAgo := scoringNow.Add(-time.Hour)
	twoHoursAgo := scoringNow.Add(-2 * time.Hour)
	threeHoursAgo := scoringNow.Add(-3 * time.Hour)
	seedProviderStat(t, store, statSeed{key: "1-e_b", attempts: 0, lastAttemptAt: &twoHoursAgo})
	seedProviderStat(t, store, statSeed{key: "1-e_c", attempts: 0, lastAttemptAt: &hourAgo})
	seedProviderStat(t, store, statSeed{key: "1-e_d", attempts: 0, lastAttemptAt: &threeHoursAgo})

	first := mustStreamOrder(t, store, "movie")
	second := mustStreamOrder(t, store, "movie")
	if strings.Join(first, ",") != strings.Join(second, ",") {
		t.Fatalf("the selection is not deterministic: %v then %v", first, second)
	}

	// e_a (never attempted) and e_d (three hours ago) take the slots; e_c, the
	// warmest, is left alone at the end.
	if first[2] != "1-e_a" || first[6] != "1-e_d" {
		t.Fatalf("promoted %q and %q, want the never-tried and oldest candidates", first[2], first[6])
	}
	for _, key := range first[:FirstWaveSize+2] {
		if key == "1-e_c" || key == "1-e_b" {
			t.Errorf("%q was promoted although colder candidates existed: %v", key, first)
		}
	}
}

// TestProviderOrderForStreamKeepsAColdPoolRanked is the regression test for the
// promotion bug fixed with alreadyInWave.
//
// When EVERY provider is explore (a fresh install, or every bundle just synced),
// the ten best-ranked ones already occupy first-wave slots. Promoting two MORE
// explore candidates from behind them would push the top-ranked providers down for
// no gain — the first wave already consists entirely of exploration. The order
// must therefore be identical to the listing's.
func TestProviderOrderForStreamKeepsAColdPoolRanked(t *testing.T) {
	store := scoreStore(t)
	rows := make([]ProviderRow, 0, 12)
	for i := 0; i < 12; i++ {
		rows = append(rows, providerCategoryRow(fmt.Sprintf("p%02d", i), "movie"))
	}
	seedScoringManifest(t, store, 1, true, false, rows...)

	listed := mustProviderOrder(t, store, "movie")
	streamed := mustStreamOrder(t, store, "movie")

	if len(listed) != 12 {
		t.Fatalf("the cold pool has %d keys, want 12: %v", len(listed), listed)
	}
	if strings.Join(streamed, ",") != strings.Join(listed, ",") {
		t.Fatalf("a cold pool was reordered: stream=%v listing=%v", streamed, listed)
	}
	if streamed[0] != "1-p00" {
		t.Errorf("the top-ranked provider moved to %q", streamed[0])
	}
}

// TestProviderOrderForStreamHonoursTheSlotsEnvVar walks the knob: 0 disables
// exploration, an unparsable or negative value falls back to the default, a custom
// count moves the reserved positions, and a count above FirstWaveSize is clamped.
func TestProviderOrderForStreamHonoursTheSlotsEnvVar(t *testing.T) {
	store := scoreStore(t)
	seedWarmPool(t, store, "e0", "e1", "e2")
	now := scoringNow
	seedProviderStat(t, store, statSeed{key: "1-e0", attempts: 0, lastAttemptAt: &now})
	seedProviderStat(t, store, statSeed{key: "1-e1", attempts: 0, lastAttemptAt: &now})
	seedProviderStat(t, store, statSeed{key: "1-e2", attempts: 0, lastAttemptAt: &now})

	listed := mustProviderOrder(t, store, "movie")

	t.Run("zero disables exploration", func(t *testing.T) {
		t.Setenv("PROVIDER_EXPLORE_SLOTS", "0")
		order := mustStreamOrder(t, store, "movie")
		if strings.Join(order, ",") != strings.Join(listed, ",") {
			t.Fatalf("slots=0 reordered the pool: %v", order)
		}
	})

	t.Run("unset uses the default", func(t *testing.T) {
		t.Setenv("PROVIDER_EXPLORE_SLOTS", "")
		// Three equally cold candidates: the selection falls through to the key, so
		// the default count is readable from WHICH two were promoted.
		order := mustStreamOrder(t, store, "movie")
		if order[2] != "1-e0" || order[6] != "1-e1" {
			t.Fatalf("the default promoted %q and %q, want the first two candidates 1-e0 and 1-e1: %v",
				order[2], order[6], order)
		}
		// The default is still two slots: with distinct ages the promotions follow.
		hourAgo := now.Add(-time.Hour)
		store.DB.MustExec(`UPDATE provider_stats SET last_attempt_at = ? WHERE provider_key = '1-e0'`, hourAgo)
		store.DB.MustExec(`UPDATE provider_stats SET last_attempt_at = ? WHERE provider_key = '1-e1'`, hourAgo.Add(-time.Hour))
		store.DB.MustExec(`UPDATE provider_stats SET last_attempt_at = ? WHERE provider_key = '1-e2'`, hourAgo.Add(-2*time.Hour))
		order = mustStreamOrder(t, store, "movie")
		if order[0] != "1-a00" || order[2] != "1-e2" || order[6] != "1-e1" {
			t.Fatalf("default slots did not interleave two candidates: %v", order)
		}
	})

	t.Run("a custom count moves the reserved positions", func(t *testing.T) {
		t.Setenv("PROVIDER_EXPLORE_SLOTS", "1")
		order := mustStreamOrder(t, store, "movie")
		// One slot: pos = (2*0+1)*FirstWaveSize/(2*1) = 5.
		if order[5] != "1-e2" {
			t.Fatalf("a single slot promoted %q to index 5, want 1-e2: %v", order[5], order)
		}
		for i := 0; i < 5; i++ {
			if order[i] != fmt.Sprintf("1-a%02d", i) {
				t.Fatalf("the first wave was disturbed at %d: %v", i, order)
			}
		}
	})

	t.Run("a count above the first wave is clamped", func(t *testing.T) {
		t.Setenv("PROVIDER_EXPLORE_SLOTS", "500")
		order := mustStreamOrder(t, store, "movie")
		// Three candidates exist and all three are promoted; the clamp is what keeps
		// the positions inside the first wave.
		sameStringSet(t, "clamped order", order, listed)
		if len(order) != len(listed) {
			t.Fatalf("clamped order has %d keys, want %d", len(order), len(listed))
		}
		if order[0] != "1-e2" || order[1] != "1-e1" || order[2] != "1-e0" {
			t.Fatalf("clamped slots did not promote every candidate to the front: %v", order)
		}
	})

	t.Run("an unparsable or negative value falls back to the default", func(t *testing.T) {
		for _, value := range []string{"abc", "-2", " "} {
			t.Setenv("PROVIDER_EXPLORE_SLOTS", value)
			order := mustStreamOrder(t, store, "movie")
			if order[0] != "1-a00" || order[2] != "1-e2" || order[6] != "1-e1" {
				t.Fatalf("PROVIDER_EXPLORE_SLOTS=%q gave %v, want the default two slots", value, order)
			}
		}
	})
}

// ---------------------------------------------------------------------------
// Guards
// ---------------------------------------------------------------------------

// TestProviderOrderRejectsAnEmptyMediaType keeps a programming error a real error:
// an empty pool would be indistinguishable from "this title has no providers".
func TestProviderOrderRejectsAnEmptyMediaType(t *testing.T) {
	store := scoreStore(t)
	if _, err := store.ProviderOrder(context.Background(), ""); err == nil {
		t.Fatal("ProviderOrder(\"\") returned no error")
	} else if !strings.Contains(err.Error(), "media type") {
		t.Fatalf("ProviderOrder(\"\") error = %v, want it to name the media type", err)
	}
	if _, err := store.ProviderOrderForStream(context.Background(), ""); err == nil {
		t.Fatal("ProviderOrderForStream(\"\") returned no error")
	}
}

// TestProviderScoresToleratesAMissingDatabase is the nil guard: an empty slice and
// no error, so a Handler wired without a manifest store answers "no scores" rather
// than failing the dashboard or panicking on a nil *sqlx.DB.
func TestProviderScoresToleratesAMissingDatabase(t *testing.T) {
	var nilStore *Store
	emptyStore := &Store{}

	for name, store := range map[string]*Store{"nil store": nilStore, "zero store": emptyStore} {
		rows, err := store.ProviderScores(context.Background(), "movie")
		if err != nil {
			t.Fatalf("%s: ProviderScores returned %v", name, err)
		}
		if rows == nil {
			t.Errorf("%s: ProviderScores returned nil, want an empty slice", name)
		}
		if len(rows) != 0 {
			t.Errorf("%s: ProviderScores returned %d rows, want 0", name, len(rows))
		}
		order, err := store.ProviderOrder(context.Background(), "movie")
		if err != nil {
			t.Fatalf("%s: ProviderOrder returned %v", name, err)
		}
		if len(order) != 0 {
			t.Errorf("%s: ProviderOrder returned %v, want nothing", name, order)
		}
	}
}

func TestProviderQuarantineRotation(t *testing.T) {
	t.Setenv("PROVIDER_EXPLORE_SLOTS", "1")
	store := scoreStore(t)
	old := scoringNow.Add(-time.Hour)
	seedProviderStat(t, store, statSeed{key: "old", attempts: 5, lastAttemptAt: &old})
	seedProviderStat(t, store, statSeed{key: "recent", attempts: 7, lastAttemptAt: &scoringNow})
	seedProviderStat(t, store, statSeed{key: "good", attempts: 10, successes: 1})
	order, excluded, err := store.ProviderPlan(context.Background(), "movie", false)
	if err != nil || len(excluded) != 2 || strings.Join(order, ",") != "good" {
		t.Fatalf("normal %v %v %v", order, excluded, err)
	}
	order, excluded, err = store.ProviderPlan(context.Background(), "movie", true)
	if err != nil || strings.Join(excluded, ",") != "recent" || strings.Join(order, ",") != "good,old" {
		t.Fatalf("explore %v %v %v", order, excluded, err)
	}
	t.Setenv("PROVIDER_QUARANTINE_ATTEMPTS", "8")
	if len(mustProviderOrder(t, store, "movie")) != 3 {
		t.Fatal("threshold override ignored")
	}
}
