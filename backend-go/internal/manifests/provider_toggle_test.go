package manifests

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"
	"time"
)

func TestProviderSetEnabledAndBulkToggle(t *testing.T) {
	ctx := context.Background()
	store := openSeededTestStore(t)

	if err := store.ReplaceProviders(ctx, "3", []ProviderRow{
		{ProviderID: "provider-a", Name: "Provider A", Filename: "providers/provider-a.js", Categories: []string{"movie"}},
		{ProviderID: "provider-series", Name: "ProviderSeries", Filename: "providers/provider-series.js", Categories: []string{"series"}},
	}); err != nil {
		t.Fatalf("ReplaceProviders: %v", err)
	}

	// Default zero-value ProviderRow must be enabled (Disabled == false).
	rows, err := store.ListProviders(ctx, "3")
	if err != nil {
		t.Fatalf("ListProviders: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("got %d providers, want 2", len(rows))
	}
	for _, r := range rows {
		if r.Disabled {
			t.Errorf("provider %s started disabled, want enabled by default", r.ProviderID)
		}
	}

	// Disable one provider; the sibling stays enabled.
	if err := store.SetProviderEnabled(ctx, "3", "provider-a", false); err != nil {
		t.Fatalf("SetProviderEnabled(false): %v", err)
	}
	rows, err = store.ListProviders(ctx, "3")
	if err != nil {
		t.Fatalf("ListProviders: %v", err)
	}
	byID := map[string]ProviderRow{}
	for _, r := range rows {
		byID[r.ProviderID] = r
	}
	if !byID["provider-a"].Disabled {
		t.Error("imu is still enabled after SetProviderEnabled(false)")
	}
	if byID["provider-series"].Disabled {
		t.Error("provider-series was disabled when only imu was toggled")
	}

	// Re-enabling (and idempotent re-enabling) succeeds.
	if err := store.SetProviderEnabled(ctx, "3", "provider-a", true); err != nil {
		t.Fatalf("SetProviderEnabled(true): %v", err)
	}
	if err := store.SetProviderEnabled(ctx, "3", "provider-a", true); err != nil {
		t.Fatalf("idempotent SetProviderEnabled(true): %v", err)
	}
	rows, err = store.ListProviders(ctx, "3")
	if err != nil {
		t.Fatalf("ListProviders: %v", err)
	}
	for _, r := range rows {
		if r.Disabled {
			t.Errorf("provider %s is disabled after re-enable", r.ProviderID)
		}
	}

	// Unknown provider returns ErrProviderNotFound.
	if err := store.SetProviderEnabled(ctx, "3", "missing", false); !errors.Is(err, ErrProviderNotFound) {
		t.Errorf("SetProviderEnabled(missing) = %v, want ErrProviderNotFound", err)
	}

	// Bulk toggle flips all providers of the manifest.
	if err := store.SetManifestProvidersEnabled(ctx, "3", false); err != nil {
		t.Fatalf("SetManifestProvidersEnabled(false): %v", err)
	}
	rows, err = store.ListProviders(ctx, "3")
	if err != nil {
		t.Fatalf("ListProviders: %v", err)
	}
	for _, r := range rows {
		if !r.Disabled {
			t.Errorf("provider %s remained enabled after SetManifestProvidersEnabled(false)", r.ProviderID)
		}
	}
}

func TestProviderTogglePreservedAcrossSync(t *testing.T) {
	ctx := context.Background()
	store := openSeededTestStore(t)

	if err := store.ReplaceProviders(ctx, "4", []ProviderRow{
		{ProviderID: "provider-a", Filename: "providers/provider-a.js", Categories: []string{"movie"}, Disabled: true},
	}); err != nil {
		t.Fatalf("ReplaceProviders: %v", err)
	}

	entry, syncer := newTestSyncer(t, store, "4", time.Now().UTC(), func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, bundleFixture)
	})
	if _, err := syncer.SyncOne(ctx, entry); err != nil {
		t.Fatalf("SyncOne: %v", err)
	}

	rows, err := store.ListProviders(ctx, "4")
	if err != nil {
		t.Fatalf("ListProviders: %v", err)
	}
	byID := map[string]ProviderRow{}
	for _, r := range rows {
		byID[r.ProviderID] = r
	}
	imu, ok := byID["provider-a"]
	if !ok {
		t.Fatal("imu missing after sync")
	}
	if !imu.Disabled {
		t.Error("operator-disabled provider imu came back enabled after SyncOne")
	}
	other, ok := byID["m3u.bundle.addon"]
	if !ok {
		t.Fatal("newly discovered provider m3u.bundle.addon missing after sync")
	}
	if other.Disabled {
		t.Error("newly discovered provider m3u.bundle.addon arrived disabled, want enabled by default")
	}
}

func TestSchedulerPushSkipsDisabledProviders(t *testing.T) {
	now := time.Date(2026, 10, 28, 9, 0, 0, 0, time.UTC)
	h := newSchedulerHarness(t, now)
	h.manifest = func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"scrapers":[
			{"id":"provider-a","name":"Provider A","supportedTypes":["movie"],"filename":"providers/provider-a.js"},
			{"id":"provider-series","name":"ProviderSeries","supportedTypes":["tv"],"filename":"providers/provider-series.js"}
		]}`)
	}
	h.seedManifest("3", "addon-a", true)

	// First pass syncs both providers and pushes both.
	h.sched.pass(context.Background())
	body, ok := h.lastPush()
	if !ok {
		t.Fatal("expected initial push")
	}
	m := manifestByID(t, body, "3")
	if len(m.Providers) != 2 {
		t.Fatalf("initial push has %d providers, want 2", len(m.Providers))
	}

	// Disable imu; the next push must omit imu and keep provider-series.
	if err := h.store.SetProviderEnabled(context.Background(), "3", "provider-a", false); err != nil {
		t.Fatalf("SetProviderEnabled: %v", err)
	}
	h.sched.pass(context.Background())
	body, ok = h.lastPush()
	if !ok {
		t.Fatal("expected second push")
	}
	m = manifestByID(t, body, "3")
	if len(m.Providers) != 1 || m.Providers[0].ID != "provider-series" {
		t.Fatalf("pushed providers after disabling imu = %+v, want only [provider-series]", m.Providers)
	}

	// Re-enable imu; the next push includes both again.
	if err := h.store.SetProviderEnabled(context.Background(), "3", "provider-a", true); err != nil {
		t.Fatalf("SetProviderEnabled(true): %v", err)
	}
	h.sched.pass(context.Background())
	body, ok = h.lastPush()
	if !ok {
		t.Fatal("expected third push")
	}
	m = manifestByID(t, body, "3")
	if len(m.Providers) != 2 {
		t.Fatalf("pushed providers after re-enabling imu = %+v, want 2", m.Providers)
	}
}

func TestAutoApproveHashesPersistenceAndUpdatePreservation(t *testing.T) {
	ctx := context.Background()
	store := openSeededTestStore(t)

	// Default is false across Get, List, and Due.
	entry, ok, err := store.Get(ctx, "4")
	if err != nil || !ok {
		t.Fatalf("Get(4): err=%v ok=%v", err, ok)
	}
	if entry.AutoApproveHashes {
		t.Fatal("AutoApproveHashes started true, want false by default")
	}

	if err := store.SetAutoApproveHashes(ctx, "4", true); err != nil {
		t.Fatalf("SetAutoApproveHashes(true): %v", err)
	}

	entry, ok, err = store.Get(ctx, "4")
	if err != nil || !ok {
		t.Fatalf("Get(4) after enable: err=%v ok=%v", err, ok)
	}
	if !entry.AutoApproveHashes {
		t.Fatal("AutoApproveHashes = false after SetAutoApproveHashes(true)")
	}

	// Store.Update must NOT clobber auto_approve_hashes when toggling label/enabled/sort_order.
	updated, err := store.Update(ctx, "4", Entry{
		Label:     "Bundle Rolling",
		Enabled:   true,
		SortOrder: 40,
	})
	if err != nil {
		t.Fatalf("Update(4): %v", err)
	}
	if !updated.AutoApproveHashes {
		t.Fatal("Store.Update reset AutoApproveHashes to false")
	}

	// List and Due also return the persisted flag.
	list, err := store.List(ctx)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	var foundInList bool
	for _, item := range list {
		if item.ID == "4" {
			foundInList = true
			if !item.AutoApproveHashes {
				t.Error("List returned AutoApproveHashes = false for manifest 4")
			}
		} else if item.AutoApproveHashes {
			t.Errorf("List returned AutoApproveHashes = true for untouched manifest %s", item.ID)
		}
	}
	if !foundInList {
		t.Fatal("manifest 4 missing from List")
	}

	due, err := store.Due(ctx, time.Now().UTC(), 0)
	if err != nil {
		t.Fatalf("Due: %v", err)
	}
	for _, item := range due {
		if item.ID == "4" && !item.AutoApproveHashes {
			t.Error("Due returned AutoApproveHashes = false for manifest 4")
		}
	}

	if err := store.SetAutoApproveHashes(ctx, "4", false); err != nil {
		t.Fatalf("SetAutoApproveHashes(false): %v", err)
	}
	entry, _, err = store.Get(ctx, "4")
	if err != nil {
		t.Fatalf("Get(4) after disable: %v", err)
	}
	if entry.AutoApproveHashes {
		t.Fatal("AutoApproveHashes = true after SetAutoApproveHashes(false)")
	}

	if err := store.SetAutoApproveHashes(ctx, "not-an-id", true); err == nil {
		t.Fatal("SetAutoApproveHashes(not-an-id) returned nil error, want error")
	}
}

func TestSchedulerPushRespectsAutoApproveHashesAndPushNow(t *testing.T) {
	// Nil receiver is safe.
	if n, err := (*Scheduler)(nil).PushNow(context.Background()); n != 0 || err != nil {
		t.Fatalf("nil Scheduler.PushNow = (%d, %v), want (0, nil)", n, err)
	}

	now := time.Date(2026, 10, 28, 9, 0, 0, 0, time.UTC)
	h := newSchedulerHarness(t, now)
	h.seedManifest("3", "addon-a", true)
	h.seedManifest("4", "bundle-addon", true)

	// Initial pass populates both manifests and records sha-of-3-provider-a / sha-of-4-provider-a.
	h.sched.pass(context.Background())

	// Enable auto_approve_hashes ONLY on manifest 4.
	if err := h.store.SetAutoApproveHashes(context.Background(), "4", true); err != nil {
		t.Fatalf("SetAutoApproveHashes: %v", err)
	}

	// PushNow pushes synchronously and records load results.
	n, err := h.sched.PushNow(context.Background())
	if err != nil {
		t.Fatalf("PushNow: %v", err)
	}
	if n != 2 {
		t.Fatalf("PushNow loads = %d, want 2", n)
	}

	body, ok := h.lastPush()
	if !ok {
		t.Fatal("expected push body")
	}
	m3 := manifestByID(t, body, "3")
	if len(m3.Providers) != 1 || m3.Providers[0].ExpectedSHA256 != "sha-of-3-provider-a" {
		t.Errorf("manifest 3 (strict TOFU) providers = %+v, want ExpectedSHA256=sha-of-3-provider-a", m3.Providers)
	}
	m4 := manifestByID(t, body, "4")
	if len(m4.Providers) != 1 || m4.Providers[0].ExpectedSHA256 != "" {
		t.Errorf("manifest 4 (auto_approve_hashes=true) providers = %+v, want ExpectedSHA256=\"\"", m4.Providers)
	}

	// The freshly measured digest for manifest 4 is still recorded in SQLite for audit visibility.
	rows, err := h.store.ListProviders(context.Background(), "4")
	if err != nil {
		t.Fatalf("ListProviders(4): %v", err)
	}
	if len(rows) != 1 || !rows[0].Loaded || rows[0].SHA256 != "sha-of-4-provider-a" || rows[0].LoadError != "" {
		t.Errorf("manifest 4 stored provider = %+v, want loaded=true sha=sha-of-4-provider-a load_error=\"\"", rows)
	}
}

func TestSchedulerPushNowRecoversAfterResetProviderHashes(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 10, 28, 9, 0, 0, 0, time.UTC)
	h := newSchedulerHarness(t, now)
	h.seedManifest("3", "addon-a", true)

	// Seed a provider with a stale digest and hash-mismatch error.
	if err := h.store.ReplaceProviders(ctx, "3", []ProviderRow{
		{
			ProviderID: "provider-a",
			Name:       "Provider A",
			Filename:   "providers/provider-a.js",
			Categories: []string{"movie"},
			SHA256:     "old-stale-sha",
			Loaded:     false,
			LoadError:  "bundle hash changed",
		},
	}); err != nil {
		t.Fatalf("ReplaceProviders: %v", err)
	}

	if err := h.store.ResetProviderHashes(ctx, "3"); err != nil {
		t.Fatalf("ResetProviderHashes: %v", err)
	}

	n, err := h.sched.PushNow(ctx)
	if err != nil {
		t.Fatalf("PushNow: %v", err)
	}
	if n != 1 {
		t.Fatalf("PushNow loads = %d, want 1", n)
	}

	body, ok := h.lastPush()
	if !ok {
		t.Fatal("expected push body")
	}
	m3 := manifestByID(t, body, "3")
	if len(m3.Providers) != 1 || m3.Providers[0].ExpectedSHA256 != "" {
		t.Fatalf("pushed provider after reset = %+v, want empty ExpectedSHA256", m3.Providers)
	}

	rows, err := h.store.ListProviders(ctx, "3")
	if err != nil {
		t.Fatalf("ListProviders: %v", err)
	}
	if len(rows) != 1 || !rows[0].Loaded || rows[0].SHA256 != "sha-of-3-provider-a" || rows[0].LoadError != "" {
		t.Fatalf("stored provider after PushNow = %+v, want loaded=true sha=sha-of-3-provider-a load_error=\"\"", rows)
	}
}
