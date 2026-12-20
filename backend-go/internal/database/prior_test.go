package database

import (
	"context"
	"slices"
	"testing"

	"github.com/jmoiron/sqlx"

	"geekmovievault/internal/manifests"
)

func migratedDB(t *testing.T) *sqlx.DB {
	t.Helper()
	db := openTestDB(t)
	if err := Migrate(db); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	return db
}

func seedTestManifestProviders(t *testing.T, db *sqlx.DB) string {
	t.Helper()
	store := manifests.NewStore(db)
	entry, err := store.Upsert(context.Background(), manifests.Entry{
		URL:     "https://providers.example.test/manifest.json",
		Label:   "Test Addon",
		Enabled: true,
	})
	if err != nil {
		t.Fatalf("upsert test manifest: %v", err)
	}
	rows := []manifests.ProviderRow{
		{ManifestID: entry.ID, ProviderID: "alpha", Name: "Alpha", Filename: "providers/alpha.js", Categories: []string{"movie"}},
		{ManifestID: entry.ID, ProviderID: "beta", Name: "Beta", Filename: "providers/beta.js", Categories: []string{"movie"}},
		{ManifestID: entry.ID, ProviderID: "gamma", Name: "Gamma", Filename: "providers/gamma.js", Categories: []string{"movie"}},
	}
	if err := store.ReplaceProviders(context.Background(), entry.ID, rows); err != nil {
		t.Fatalf("ReplaceProviders: %v", err)
	}
	return entry.ID
}

func providerOrderRows(db *sqlx.DB, mediaType string) ([]string, error) {
	return manifests.NewStore(db).ProviderOrder(context.Background(), mediaType)
}

func TestProviderStatsPriorDefaultsToUnmeasured(t *testing.T) {
	db := migratedDB(t)

	if _, err := db.Exec(
		`INSERT INTO provider_stats (provider_key, media_type) VALUES ('1-alpha', 'movie')`,
	); err != nil {
		t.Fatalf("insert default stats row: %v", err)
	}

	var rank int
	if err := db.Get(&rank,
		`SELECT prior_rank FROM provider_stats WHERE provider_key = '1-alpha' AND media_type = 'movie'`); err != nil {
		t.Fatalf("read prior_rank: %v", err)
	}
	if rank != 1000 {
		t.Errorf("default prior_rank = %d, want 1000", rank)
	}
}

func TestReplaceProvidersPreservesObservedStats(t *testing.T) {
	db := migratedDB(t)
	manifestID := seedTestManifestProviders(t, db)
	key := manifestID + "-alpha"

	if _, err := db.Exec(
		`INSERT INTO provider_stats (provider_key, media_type, prior_rank, attempts, successes, failures, ewma_hit)
		 VALUES (?, 'movie', 1, 99, 98, 1, 0.99)`,
		key,
	); err != nil {
		t.Fatalf("seed stats: %v", err)
	}

	// Re-syncing providers must NOT overwrite real observed stats.
	rows := []manifests.ProviderRow{
		{ManifestID: manifestID, ProviderID: "alpha", Name: "Alpha", Filename: "providers/alpha.js", Categories: []string{"movie"}},
		{ManifestID: manifestID, ProviderID: "beta", Name: "Beta", Filename: "providers/beta.js", Categories: []string{"movie"}},
	}
	if err := manifests.NewStore(db).ReplaceProviders(context.Background(), manifestID, rows); err != nil {
		t.Fatalf("re-run ReplaceProviders: %v", err)
	}

	var attempts, successes int
	if err := db.QueryRow(
		`SELECT attempts, successes FROM provider_stats WHERE provider_key = ? AND media_type = 'movie'`,
		key,
	).Scan(&attempts, &successes); err != nil {
		t.Fatalf("re-read: %v", err)
	}
	if attempts != 99 || successes != 98 {
		t.Errorf("re-syncing overwrote real stats: attempts=%d successes=%d, want 99/98", attempts, successes)
	}
}

func TestProviderOrderRanksByEWMAAndPriorRankTieBreaker(t *testing.T) {
	db := migratedDB(t)
	manifestID := seedTestManifestProviders(t, db)

	alpha := manifestID + "-alpha"
	beta := manifestID + "-beta"
	gamma := manifestID + "-gamma"

	// beta has the highest EWMA hit rate; alpha and gamma tie on stats so prior_rank breaks the tie.
	for _, stmt := range []struct {
		key       string
		priorRank int
		attempts  int
		successes int
		ewmaHit   float64
	}{
		{alpha, 2, 10, 5, 0.50},
		{beta, 3, 10, 9, 0.90},
		{gamma, 1, 10, 5, 0.50},
	} {
		if _, err := db.Exec(
			`INSERT INTO provider_stats (provider_key, media_type, prior_rank, attempts, successes, failures, ewma_hit, last_attempt_at)
			 VALUES (?, 'movie', ?, ?, ?, ?, ?, CURRENT_TIMESTAMP)`,
			stmt.key, stmt.priorRank, stmt.attempts, stmt.successes, stmt.attempts-stmt.successes, stmt.ewmaHit,
		); err != nil {
			t.Fatalf("seed %s: %v", stmt.key, err)
		}
	}

	keys, err := providerOrderRows(db, "movie")
	if err != nil {
		t.Fatalf("ProviderOrder: %v", err)
	}
	want := []string{beta, gamma, alpha}
	if !slices.Equal(keys, want) {
		t.Errorf("ProviderOrder = %v, want %v", keys, want)
	}
}

func TestLegacyProviderOrderRanksLowPriorFirstAndUnmeasuredLast(t *testing.T) {
	t.Setenv("PROVIDER_SCORING", "legacy")
	db := migratedDB(t)

	for _, stmt := range []struct {
		key       string
		priorRank int
		attempts  int
		successes int
	}{
		{"1-gamma", 3, 1, 1},
		{"1-alpha", 1, 1, 1},
		{"1-beta", 2, 1, 1},
	} {
		if _, err := db.Exec(
			`INSERT INTO provider_stats (provider_key, media_type, prior_rank, attempts, successes)
			 VALUES (?, 'movie', ?, ?, ?)`,
			stmt.key, stmt.priorRank, stmt.attempts, stmt.successes,
		); err != nil {
			t.Fatalf("seed %s: %v", stmt.key, err)
		}
	}
	if _, err := db.Exec(
		`INSERT INTO provider_stats (provider_key, media_type) VALUES ('99-unmeasured', 'movie')`,
	); err != nil {
		t.Fatalf("insert unmeasured provider: %v", err)
	}

	keys, err := providerOrderRows(db, "movie")
	if err != nil {
		t.Fatalf("legacy ProviderOrder: %v", err)
	}
	want := []string{"1-alpha", "1-beta", "1-gamma", "99-unmeasured"}
	if !slices.Equal(keys, want) {
		t.Errorf("legacy ProviderOrder = %v, want %v", keys, want)
	}
}
