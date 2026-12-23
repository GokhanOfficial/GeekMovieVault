package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/jmoiron/sqlx"
	_ "github.com/mattn/go-sqlite3"

	"geekmovievault/internal/config"
	"geekmovievault/internal/database"
	"geekmovievault/internal/integrations"
	"geekmovievault/internal/manifests"
)

// newAdminTestDB opens a migrated database in its own temp directory.
func newAdminTestDB(t *testing.T) *sqlx.DB {
	t.Helper()
	dir := t.TempDir()
	db, err := sqlx.Open("sqlite3", "file:"+filepath.Join(dir, "test.db")+"?_foreign_keys=ON")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	db.SetMaxOpenConns(1)
	if err := database.Migrate(db); err != nil {
		_ = db.Close()
		t.Fatalf("migrate: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// TestNewManifestServiceBuildsTheSyncerFromTheGivenConfig is the guard on this
// task's wiring requirement, and the rewritten version tests the behaviour rather
// than the source text.
//
// Before Task 2 nothing constructed manifests.NewStore or NewSyncer, so
// MANIFEST_HOST_ALLOWLIST had no effect at all: every sync refused a LAN addon. The
// syncer's fetcher takes its per-hop policy from the *config.Config it is built
// with, so a syncer built from a copied or empty Config would look wired and
// silently ignore the allow-list.
//
// The old version matched substrings of main.go and passed when the constructor
// calls were replaced by comments carrying the same strings and both variables were
// left nil — it did not defend its own stated invariant. This one calls the real
// constructor and syncs a manifest through it: the config names only 127.0.0.1, so
// the test server is unreachable unless the syncer was built from THIS config. Built
// from &config.Config{}, the fetch is refused by the address policy.
func TestNewManifestServiceBuildsTheSyncerFromTheGivenConfig(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"scrapers":[{"id":"imu","supportedTypes":["movie"],"filename":"providers/imu.js"}]}`))
	}))
	defer srv.Close()

	// The config's ONLY way to fetch that address is through the allow-list: an
	// empty Config refuses loopback outright (config.ValidateManifestURL).
	cfg := &config.Config{ManifestHosts: "127.0.0.1"}
	if err := (&config.Config{}).ValidateManifestURL(srv.URL + "/manifest.json"); err == nil {
		t.Fatal("an empty config admitted a loopback manifest URL; the test cannot distinguish a wired syncer from an empty-config one")
	}

	store, syncer, scheduler := newManifestService(newAdminTestDB(t), cfg)
	if store == nil || syncer == nil || scheduler == nil {
		t.Fatal("newManifestService returned a nil component")
	}

	entry, err := store.Upsert(context.Background(), manifests.Entry{
		URL:     srv.URL + "/manifest.json",
		Label:   "wired",
		Enabled: true,
	})
	if err != nil {
		t.Fatalf("Upsert: %v", err)
	}

	if _, err := syncer.SyncOne(context.Background(), entry); err != nil {
		t.Fatalf("SyncOne through newManifestService: %v\n"+
			"the syncer was not built from the config it was given: its fetcher ignores MANIFEST_HOST_ALLOWLIST",
			err)
	}
	rows, err := store.ListProviders(context.Background(), entry.ID)
	if err != nil {
		t.Fatalf("ListProviders: %v", err)
	}
	if len(rows) != 1 || rows[0].ProviderID != "imu" {
		t.Fatalf("providers after the sync = %+v, want the one the manifest declared", rows)
	}
}

// TestNewServerTimeouts ensures newServer configures header/read/idle bounds,
// preserves WriteTimeout == 0 for long-lived streams, and wires Addr + Handler.
func TestNewServerTimeouts(t *testing.T) {
	mux := http.NewServeMux()
	srv := newServer(mux, 8080)

	if srv.Handler != http.Handler(mux) {
		t.Fatal("Handler is not the mux passed to newServer")
	}
	if srv.Addr != ":8080" || newServer(nil, 9000).Addr != ":9000" {
		t.Errorf("unexpected Addr values: %q / %q", srv.Addr, newServer(nil, 9000).Addr)
	}
	if srv.ReadHeaderTimeout <= 0 || srv.ReadTimeout <= 0 || srv.IdleTimeout <= 0 {
		t.Errorf("timeouts must be positive: header=%v read=%v idle=%v", srv.ReadHeaderTimeout, srv.ReadTimeout, srv.IdleTimeout)
	}
	if srv.ReadHeaderTimeout > srv.ReadTimeout || srv.ReadHeaderTimeout >= 2*time.Minute {
		t.Errorf("ReadHeaderTimeout = %v (ReadTimeout = %v)", srv.ReadHeaderTimeout, srv.ReadTimeout)
	}
	if srv.WriteTimeout != 0 {
		t.Errorf("WriteTimeout = %v, want 0 so long streams are not cut off", srv.WriteTimeout)
	}
	if srv.MaxHeaderBytes < 4<<10 || srv.MaxHeaderBytes > 64<<10 {
		t.Errorf("MaxHeaderBytes = %d, want within [4 KiB, 64 KiB]", srv.MaxHeaderBytes)
	}
}

// TestSealIntegrationsStopsOnAForeignKey: starting with the wrong key would show every
// connected account as broken and let users overwrite what the right key still opens.
func TestSealIntegrationsStopsOnAForeignKey(t *testing.T) {
	db := newAdminTestDB(t)
	db.MustExec(`INSERT INTO users (id, username, password_hash) VALUES (1, 'alice', 'x');
		INSERT INTO user_integrations (user_id, provider, api_key, access_token) VALUES (1, 'trakt', 'client', 'token')`)
	start := func(key string) error {
		store := integrations.NewStore(db)
		store.SetEncryptionKey(key)
		return sealIntegrations(store, &config.Config{IntegrationsKey: key})
	}
	for _, step := range []struct {
		key string
		ok  bool
	}{{"", true}, {"first-key", true}, {"first-key", true}, {"second-key", false}, {"", false}} {
		if err := start(step.key); (err == nil) != step.ok || err != nil && !errors.Is(err, integrations.ErrSecretsKey) {
			t.Fatalf("start with key %q = %v, want success %v", step.key, err, step.ok)
		}
	}
}
