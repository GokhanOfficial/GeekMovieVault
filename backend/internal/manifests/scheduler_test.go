package manifests

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"geekmovievault/internal/config"
)

// schedulerHarness is a fixture sidecar plus the store and clock a Scheduler needs.
//
// The fixture answers both roles the real sidecar plays: the manifest fetches the
// syncer makes, and the POST /registry/sync the pass posts. One server for both keeps
// a test's assertions in one place — "the push saw what the fetch produced" is the
// whole point of the pass.
type schedulerHarness struct {
	t   *testing.T
	srv *httptest.Server

	store    *Store
	syncer   *Syncer
	sched    *Scheduler
	manifest func(w http.ResponseWriter, r *http.Request)

	mu     sync.Mutex
	pushes []registrySyncRequest
	fetchN atomic.Int32

	// block, when set, holds every manifest fetch until it is closed. It is how a test
	// keeps a pass in flight.
	block chan struct{}

	health     atomic.Value // what the fixture sidecar answers on /healthz
	allowLists atomic.Int32 // POST /registry/allow-hosts received
}

func newSchedulerHarness(t *testing.T, now time.Time) *schedulerHarness {
	t.Helper()
	h := &schedulerHarness{t: t}

	h.manifest = func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"scrapers":[{"id":"provider-a","name":"Provider A","supportedTypes":["movie"],"filename":"providers/provider-a.js"}]}`)
	}

	h.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/registry/sync" {
			var body registrySyncRequest
			dec := json.NewDecoder(r.Body)
			if err := dec.Decode(&body); err != nil {
				http.Error(w, "bad body", http.StatusBadRequest)
				return
			}
			h.mu.Lock()
			h.pushes = append(h.pushes, body)
			h.mu.Unlock()

			// An answer shaped like the sidecar's, reporting every provider in the body
			// as loaded with a digest. A test that wants a failure edits it.
			answer := registrySyncAnswer{}
			if health, ok := h.health.Load().(string); ok {
				_ = json.Unmarshal([]byte(health), &answer)
			}
			for _, m := range body.Manifests {
				for _, p := range m.Providers {
					answer.Loaded = append(answer.Loaded, loadedProvider{
						ID: m.ID + "-" + p.ID, ManifestID: m.ID, ProviderID: p.ID,
						Name: p.Name, Hooks: []string{"getStreams"},
						Categories: p.Categories, Formats: p.Formats,
						SHA256: "sha-of-" + m.ID + "-" + p.ID,
					})
				}
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(answer)
			return
		}

		switch r.URL.Path {
		case "/healthz":
			fmt.Fprint(w, h.health.Load())
			return
		case "/registry/allow-hosts":
			h.allowLists.Add(1)
			return
		}

		h.fetchN.Add(1)
		if h.block != nil {
			<-h.block
		}
		h.manifest(w, r)
	}))
	t.Cleanup(h.srv.Close)

	h.store = openSeededTestStore(t, WithClock(func() time.Time { return now }))
	h.syncer = NewSyncer(allowLoopbackConfig(t, h.srv), h.store)
	h.sched = NewScheduler(allowLoopbackConfig(t, h.srv), h.store, h.syncer,
		WithProviderBaseURL(h.srv.URL))

	h.store.DB.MustExec(`UPDATE manifests SET next_check_at = '2099-01-01 00:00:00.000000000'`)
	return h
}

func (h *schedulerHarness) seedManifest(id, label string, enabled bool) {
	h.t.Helper()
	h.store.DB.MustExec(`INSERT OR REPLACE INTO manifests (id, url, label, enabled, sort_order, next_check_at)
		VALUES (?, ?, ?, ?, COALESCE((SELECT sort_order FROM manifests WHERE id = ?), 10), NULL)`,
		id, h.srv.URL+"/manifest-"+id+".json", label, enabled, id)
}

func (h *schedulerHarness) pushCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.pushes)
}

func (h *schedulerHarness) lastPush() (registrySyncRequest, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.pushes) == 0 {
		return registrySyncRequest{}, false
	}
	return h.pushes[len(h.pushes)-1], true
}

// manifestByID finds one entry in a pushed body.
func manifestByID(t *testing.T, body registrySyncRequest, id string) registryManifest {
	t.Helper()
	for _, m := range body.Manifests {
		if m.ID == id {
			return m
		}
	}
	t.Fatalf("manifest %s is not in the pushed body: %+v", id, body.Manifests)
	return registryManifest{}
}

// TestPassSyncsEveryDueManifestAndSkipsDisabledOnes is Part F's first case.
//
// `Due` already filters on enabled, so this could look like a restatement of that
// query. It is not: the pass is what turns a Due result into fetches, and a pass that
// walked List instead would fetch the disabled manifest too — paying a third-party
// request for a manifest the operator switched off.
func TestPassSyncsEveryDueManifestAndSkipsDisabledOnes(t *testing.T) {
	now := time.Date(2026, 10, 28, 9, 0, 0, 0, time.UTC)
	h := newSchedulerHarness(t, now)
	h.seedManifest("3", "addon-a", true)
	h.seedManifest("4", "bundle-addon", true)
	h.seedManifest("1", "catalog-addon", false)

	h.sched.pass(context.Background())

	if got := h.fetchN.Load(); got != 2 {
		t.Errorf("%d manifest fetches, want 2 (the two enabled rows)", got)
	}
	// The disabled manifest is still PUSHED, with enabled:false, because the sidecar is
	// what decides to leave it out of the pool — and a body that omitted it would be
	// indistinguishable from "the API has nothing to say".
	body, ok := h.lastPush()
	if !ok {
		t.Fatal("the pass pushed nothing")
	}
	if m := manifestByID(t, body, "1"); m.Enabled {
		t.Error("the disabled manifest was pushed as enabled")
	}
	if m := manifestByID(t, body, "3"); !m.Enabled {
		t.Error("an enabled manifest was pushed as disabled")
	}
	if body.Source != "panel" {
		t.Errorf("source = %q, want panel", body.Source)
	}
}

// TestAFailingManifestDoesNotStopThePass pins rule 6. The first manifest's host
// answers 500; the second must still be fetched. A pass that aborted on the first
// error would leave every later manifest permanently due, because Due would hand it
// back on the next tick and it would fail the same way.
func TestAFailingManifestDoesNotStopThePass(t *testing.T) {
	now := time.Date(2026, 10, 28, 9, 0, 0, 0, time.UTC)
	h := newSchedulerHarness(t, now)

	h.manifest = func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "upstream is down", http.StatusInternalServerError)
	}
	h.seedManifest("3", "broken", true)
	h.seedManifest("4", "healthy", true)

	// Only the "broken" row fails: the fixture decides by the manifest's label, which
	// the URL does not carry, so route on the request count instead.
	var served atomic.Int32
	h.manifest = func(w http.ResponseWriter, r *http.Request) {
		if served.Add(1) == 1 {
			http.Error(w, "upstream is down", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"scrapers":[{"id":"provider-a","supportedTypes":["movie"],"filename":"providers/provider-a.js"}]}`)
	}

	h.sched.pass(context.Background())

	if served.Load() != 2 {
		t.Fatalf("%d manifest fetches, want 2: a failing manifest must not stop the pass", served.Load())
	}
	rows, err := h.store.ListProviders(context.Background(), "4")
	if err != nil {
		t.Fatalf("ListProviders: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("the second manifest wrote %d provider rows, want 1", len(rows))
	}
}

// TestAnExpiringPassDeadlineRecordsNoFailure is the bug rule 3 exists for, and the
// single most important test in this file.
//
// A scheduler that hands the expired pass context to every remaining SyncOne passes
// every other test here while corrupting the backoff of healthy manifests: each skipped
// manifest would take SyncOne's fail path, get consecutive_failures = 1, and be pushed
// out by an hour. Three expiring passes push it to a day, and the panel says "2
// consecutive failures" about a host that answered fine.
func TestAnExpiringPassDeadlineRecordsNoFailure(t *testing.T) {
	now := time.Date(2026, 10, 28, 9, 0, 0, 0, time.UTC)
	h := newSchedulerHarness(t, now)

	// Three due manifests. The first blocks past the pass deadline, which for three due
	// manifests is 3 × perManifestBudget capped at maxPassTimeout — so the budget is
	// shortened here rather than waited out, by making the first fetch block on a
	// context the test cancels.
	h.seedManifest("1", "first", true)
	h.seedManifest("2", "second", true)
	h.seedManifest("3", "third", true)

	blocked := make(chan struct{})
	release := make(chan struct{})
	var calls atomic.Int32
	h.manifest = func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			close(blocked)
			<-release
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"scrapers":[{"id":"provider-a","supportedTypes":["movie"],"filename":"providers/provider-a.js"}]}`)
	}

	// Cancel the parent context while the first fetch is in flight. The pass's own
	// deadline is derived from it, so every later iteration sees an expired passCtx and
	// must stop BEFORE calling SyncOne.
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		h.sched.pass(ctx)
	}()

	<-blocked
	cancel()
	close(release)
	<-done

	// The manifest that was in flight got the full per-manifest budget, which is
	// cancelled with the parent — so its outcome is its OWN fetch's outcome. What
	// matters is the two that were never started.
	for _, id := range []string{"2", "3"} {
		entry, ok, err := h.store.Get(context.Background(), id)
		if err != nil || !ok {
			t.Fatalf("Get(%s): %v (found=%v)", id, err, ok)
		}
		if entry.LastCheckedAt != nil {
			// MarkResult is the only writer of last_checked_at. A stamp here means the
			// scheduler reached SyncOne with an expired context and the fail path ran.
			t.Errorf("manifest %s was stamped as checked at %v after a cancelled pass; it was never started", id, entry.LastCheckedAt)
		}
		if entry.ConsecutiveFailures != 0 {
			t.Errorf("manifest %s has consecutive_failures = %d after being skipped, want 0 — "+
				"the expired pass context was handed to SyncOne and the backoff ladder ran",
				id, entry.ConsecutiveFailures)
		}
	}
}

// TestTriggerRunsOneMorePassAndDoesNotQueueASecond is the doorbell's contract.
//
// The panel can ring while a pass is fetching, and while a pass is pending. Queueing
// would mean a burst of edits replays as N passes, each re-fetching every due manifest;
// the size-1 channel makes every ring after the first a drop, which is correct because a
// pass is already pending.
//
// The observable is the PUSH count, not the fetch count: after the boot pass every
// manifest is scheduled a day out, so the second pass has nothing due and fetches
// nothing — it pushes the same body. Two rings during the boot pass must produce exactly
// two pushes in total (boot + one), not three.
func TestTriggerRunsOneMorePassAndDoesNotQueueASecond(t *testing.T) {
	now := time.Date(2026, 10, 28, 9, 0, 0, 0, time.UTC)
	h := newSchedulerHarness(t, now)
	h.seedManifest("3", "addon-a", true)

	blocked := make(chan struct{})
	release := make(chan struct{})
	var calls atomic.Int32
	h.manifest = func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			close(blocked)
			<-release
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"scrapers":[{"id":"provider-a","supportedTypes":["movie"],"filename":"providers/provider-a.js"}]}`)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		h.sched.Run(ctx)
	}()

	<-blocked
	// Three rings during the boot pass: the first fills the channel, the other two are
	// dropped.
	h.sched.Trigger()
	h.sched.Trigger()
	h.sched.Trigger()

	close(release)
	waitFor(t, func() bool { return h.pushCount() >= 2 })
	// A brief settle so a queued third pass would have had time to run, rather than the
	// assertion racing it.
	time.Sleep(200 * time.Millisecond)
	cancel()
	<-done

	if got := calls.Load(); got != 1 {
		t.Errorf("%d manifest fetches, want 1: the manifest is scheduled 24 h out after the first sync, "+
			"so the second pass has nothing due", got)
	}
	if got := h.pushCount(); got != 2 {
		t.Errorf("%d pushes, want exactly 2 (boot + one ring); a burst of rings queued passes", got)
	}
}

// TestPushCarriesTheStoredDigest is Part F's expected_sha256 case, and it is the gate's
// whole Go half: empty on the first push, the recorded digest on the second.
func TestPushCarriesTheStoredDigest(t *testing.T) {
	now := time.Date(2026, 10, 28, 9, 0, 0, 0, time.UTC)
	h := newSchedulerHarness(t, now)
	h.seedManifest("3", "addon-a", true)

	// First pass: the manifest parses, the push goes out with an empty digest, and the
	// fixture's answer records one.
	h.sched.pass(context.Background())
	first, ok := h.lastPush()
	if !ok {
		t.Fatal("no push")
	}
	provider := manifestByID(t, first, "3").Providers
	if len(provider) != 1 {
		t.Fatalf("%d providers pushed, want 1", len(provider))
	}
	if provider[0].ExpectedSHA256 != "" {
		t.Errorf("first push carried expected_sha256 = %q, want empty: nothing has measured this bundle yet",
			provider[0].ExpectedSHA256)
	}

	// The pass recorded the fixture's answer, so the row now has the digest.
	rows, err := h.store.ListProviders(context.Background(), "3")
	if err != nil {
		t.Fatalf("ListProviders: %v", err)
	}
	if len(rows) != 1 || rows[0].SHA256 != "sha-of-3-provider-a" {
		t.Fatalf("stored rows = %+v, want sha-of-3-provider-a recorded from the load report", rows)
	}
	if !rows[0].Loaded {
		t.Error("loaded = false after a load report said it loaded")
	}

	// Second pass: the digest travels.
	h.sched.pass(context.Background())
	second, _ := h.lastPush()
	provider = manifestByID(t, second, "3").Providers
	if provider[0].ExpectedSHA256 != "sha-of-3-provider-a" {
		t.Errorf("second push carried expected_sha256 = %q, want the recorded digest", provider[0].ExpectedSHA256)
	}
}

// TestRecordLoadsUpdatesOnlyTheRowsItNames covers the three-way case: one loaded, one
// failed, one absent from both lists.
func TestRecordLoadsUpdatesOnlyTheRowsItNames(t *testing.T) {
	ctx := context.Background()
	store := openSeededTestStore(t)

	if err := store.ReplaceProviders(ctx, "3", []ProviderRow{
		{ProviderID: "loaded_one", Filename: "a.js", SHA256: "", Loaded: false},
		{ProviderID: "failed_one", Filename: "b.js", SHA256: "keep-me", Loaded: true, LoadError: ""},
		{ProviderID: "untouched", Filename: "c.js", SHA256: "keep-me-too", Loaded: true},
	}); err != nil {
		t.Fatalf("ReplaceProviders: %v", err)
	}

	if err := store.RecordLoads(ctx, []ProviderLoad{
		{ManifestID: "3", ProviderID: "loaded_one", Loaded: true, SHA256: "abc123", Hooks: []string{"getStreams", "getCatalog"}},
		{ManifestID: "3", ProviderID: "failed_one", Loaded: false, Error: "download failed"},
	}); err != nil {
		t.Fatalf("RecordLoads: %v", err)
	}

	rows, err := store.ListProviders(ctx, "3")
	if err != nil {
		t.Fatalf("ListProviders: %v", err)
	}
	byID := make(map[string]ProviderRow, len(rows))
	for _, row := range rows {
		byID[row.ProviderID] = row
	}

	if got := byID["loaded_one"]; got.SHA256 != "abc123" || !got.Loaded || got.LoadError != "" {
		t.Errorf("loaded_one = %+v, want sha abc123, loaded, no error", got)
	}
	if got := byID["loaded_one"]; len(got.Hooks) != 2 {
		t.Errorf("loaded_one hooks = %v, want the two the report named", got.Hooks)
	}
	// The failed row keeps its digest. Blanking it would re-arm the gate: the next push
	// would send an empty expected_sha256 and accept whatever arrived.
	if got := byID["failed_one"]; got.Loaded || got.LoadError != "download failed" || got.SHA256 != "keep-me" {
		t.Errorf("failed_one = %+v, want load_error set, loaded false, digest kept", got)
	}
	if got := byID["untouched"]; !got.Loaded || got.SHA256 != "keep-me-too" {
		t.Errorf("untouched = %+v, want it exactly as it was", got)
	}
}

// TestRecordLoadsKeepsAStoredSizeWhenTheReportDoesNotCarryOne covers the column that
// has no producer yet.
//
// Task 3's answer does not include size_bytes, so every report today arrives with 0.
// Writing that through would erase a measurement the previous sidecar took — and "this
// bundle is 0 bytes" is a specific wrong number, not an absence. A positive report still
// wins, so the guard is a floor rather than a refusal to ever write the column.
func TestRecordLoadsKeepsAStoredSizeWhenTheReportDoesNotCarryOne(t *testing.T) {
	ctx := context.Background()
	store := openSeededTestStore(t)

	if err := store.ReplaceProviders(ctx, "3", []ProviderRow{
		{ProviderID: "sized", Filename: "a.js", Loaded: true, SizeBytes: 8192},
		{ProviderID: "unsized", Filename: "b.js"},
	}); err != nil {
		t.Fatalf("ReplaceProviders: %v", err)
	}

	if err := store.RecordLoads(ctx, []ProviderLoad{
		{ManifestID: "3", ProviderID: "sized", Loaded: true, SHA256: "a", SizeBytes: 0},
		{ManifestID: "3", ProviderID: "unsized", Loaded: true, SHA256: "b", SizeBytes: 4096},
	}); err != nil {
		t.Fatalf("RecordLoads: %v", err)
	}

	rows, err := store.ListProviders(ctx, "3")
	if err != nil {
		t.Fatalf("ListProviders: %v", err)
	}
	byID := make(map[string]ProviderRow, len(rows))
	for _, row := range rows {
		byID[row.ProviderID] = row
	}
	if got := byID["sized"].SizeBytes; got != 8192 {
		t.Errorf("size_bytes = %d for a row whose report carried none, want the stored 8192", got)
	}
	if got := byID["unsized"].SizeBytes; got != 4096 {
		t.Errorf("size_bytes = %d for a row whose report carried 4096, want 4096", got)
	}
}

// TestRecordLoadsIgnoresARowThatIsGone is the re-synced-away case. It must not fail the
// batch: one racing edit would otherwise discard the measurement of every other
// provider in the answer.
func TestRecordLoadsIgnoresARowThatIsGone(t *testing.T) {
	ctx := context.Background()
	store := openSeededTestStore(t)
	if err := store.ReplaceProviders(ctx, "3", []ProviderRow{
		{ProviderID: "still_here", Filename: "a.js"},
	}); err != nil {
		t.Fatalf("ReplaceProviders: %v", err)
	}

	if err := store.RecordLoads(ctx, []ProviderLoad{
		{ManifestID: "3", ProviderID: "vanished", Loaded: true, SHA256: "nope"},
		{ManifestID: "3", ProviderID: "still_here", Loaded: true, SHA256: "yes"},
		{ManifestID: "not-a-number", ProviderID: "weird", Loaded: true, SHA256: "also-nope"},
	}); err != nil {
		t.Fatalf("RecordLoads: %v — a row that does not exist must be skipped, not an error", err)
	}

	rows, err := store.ListProviders(ctx, "3")
	if err != nil {
		t.Fatalf("ListProviders: %v", err)
	}
	if len(rows) != 1 || rows[0].SHA256 != "yes" {
		t.Fatalf("rows = %+v, want the one surviving row updated and no row invented", rows)
	}
}

// TestAllowHostsMatchesTheManifestPolicy is the drift guard Part F asks for: the host
// list this push sends must be the same set ManifestHostException recognises, or the
// API admits a manifest URL the sidecar then refuses to download a bundle from.
func TestAllowHostsMatchesTheManifestPolicy(t *testing.T) {
	for _, entry := range []string{
		"HTTPS://Nas.Example:8443",
		"nas.example",
		"[::1]:8080",
		"::1",
		"http://192.168.1.10:11470/",
	} {
		cfg := &config.Config{ManifestHosts: entry}
		allow := cfg.ManifestHostAllowlist()
		if len(allow) != 1 {
			t.Errorf("%q → %v, want exactly one host", entry, allow)
			continue
		}
		// Whatever spelling went in, the policy must accept the host the push produced.
		if !cfg.ManifestHostException(allow[0]) {
			t.Errorf("%q → %q, but ManifestHostException rejects %q: the push and the policy disagree",
				entry, allow[0], allow[0])
		}
		// And the bracketed and bare spellings of one address must produce ONE string, so
		// the sidecar's exact-host comparison cannot see two.
		if strings.ContainsAny(allow[0], "[]") {
			t.Errorf("%q → %q, want brackets stripped: the sidecar compares against a URL's bare host",
				entry, allow[0])
		}
	}

	// An empty list is nil, not []: the wire omits it, and the sidecar treats the two
	// the same.
	if got := (&config.Config{}).ManifestHostAllowlist(); got != nil {
		t.Errorf("empty allow-list → %#v, want nil", got)
	}
}

// TestAnExpiredPassStillDeliversTheRegistry is the second half of rule 3, and it is
// about the push rather than the fetches.
//
// The pass deadline and the push timeout are both two minutes in every reachable case,
// so a pass whose fetches spend the whole budget leaves nothing for the push. If the
// push inherited passCtx, the sidecar would get nothing at exactly the boot where
// delivery matters most — a restarted sidecar with an empty registry, waiting on the
// one push that says what the pool is. So the push derives from the pass's PARENT, and
// this test shortens the pass deadline to nothing while leaving the push its own.
//
// The manifests here are all skipped, which also re-checks rule 3's first half from the
// other direction: a pass that starts nothing must still push.
func TestAnExpiredPassStillDeliversTheRegistry(t *testing.T) {
	now := time.Date(2026, 10, 28, 9, 0, 0, 0, time.UTC)
	h := newSchedulerHarness(t, now)
	h.seedManifest("3", "addon-a", true)
	h.seedManifest("4", "bundle-addon", true)

	// A deadline of one nanosecond, and a fetch that would block past it.
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	h.sched.passTimeout = time.Nanosecond
	h.manifest = func(w http.ResponseWriter, r *http.Request) {
		<-release
	}

	h.sched.pass(context.Background())

	if got := h.fetchN.Load(); got != 0 {
		t.Errorf("%d manifest fetches with an already-expired pass, want 0 — "+
			"rule 3 checks the deadline BEFORE each SyncOne", got)
	}
	if got := h.pushCount(); got != 1 {
		t.Fatalf("%d pushes after an expired pass, want 1: the sidecar never learns the pool", got)
	}
	if body, ok := h.lastPush(); !ok || len(body.Manifests) != 4 {
		t.Errorf("pushed body carries %d manifests, want all 4 regardless of what was fetched", len(body.Manifests))
	}
}

// TestRunReturnsWhenItsContextIsCancelledWhileAFetchIsInFlight is Part F's shutdown
// case, and the one main's bounded wait depends on.
//
// main cancels the scheduler's context and then waits 30 seconds for Run to return. If
// Run instead waited for its pass to finish, a fetch wedged against a host that stopped
// answering would hold the process open past the wait — and the restart an operator
// asked for would look like a hang. The fixture's handler stays blocked on `release`
// throughout, so the only thing that can end Run is the cancellation: the HTTP client
// gives up on its request, SyncOne returns, the loop sees ctx.Done().
func TestRunReturnsWhenItsContextIsCancelledWhileAFetchIsInFlight(t *testing.T) {
	now := time.Date(2026, 10, 28, 9, 0, 0, 0, time.UTC)
	h := newSchedulerHarness(t, now)
	h.seedManifest("3", "addon-a", true)

	blocked := make(chan struct{})
	release := make(chan struct{})
	// Released in cleanup, AFTER Run has been joined: httptest.Server.Close waits for
	// outstanding requests, so a handler left blocked would hang the whole test binary.
	t.Cleanup(func() { close(release) })
	var calls atomic.Int32
	h.manifest = func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			close(blocked)
			<-release
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"scrapers":[{"id":"provider-a","supportedTypes":["movie"],"filename":"providers/provider-a.js"}]}`)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		h.sched.Run(ctx)
	}()

	<-blocked
	cancel()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return within 5 s of its context being cancelled; a fetch in flight is holding the loop open")
	}
}

// waitFor polls cond until it holds or a short deadline passes. Polling rather than
// sleeping a fixed interval: the pass is fast when it works and the test should not
// pay a fixed second for it.
func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("condition not met within 5 s")
}

// A restarted sidecar has its bundles and lacks only the host allow-list. A push would
// download everything again, and during an outage replace the pool with less.
func TestARestartedSidecarGetsOnlyTheAllowList(t *testing.T) {
	h := newSchedulerHarness(t, time.Now())
	var afterPush int
	h.sched.AfterPush = func() { afterPush++ }
	check := func(what string, pushes, lists int) {
		t.Helper()
		h.sched.checkSidecar(t.Context())
		if gotPushes, gotLists := h.pushCount(), int(h.allowLists.Load()); gotPushes != pushes || gotLists != lists {
			t.Fatalf("%s: %d pushes and %d allow-lists so far, want %d and %d", what, gotPushes, gotLists, pushes, lists)
		}
	}

	h.health.Store(`{"boot_id":"first","generation":1}`)
	h.sched.pass(t.Context())
	check("still running", 1, 0)
	h.health.Store(`{"boot_id":"second","generation":1}`)
	check("restarted", 1, 1)
	check("known by now", 1, 1)
	h.health.Store(`{"boot_id":"third","generation":null}`)
	check("restarted without a snapshot", 2, 1)

	h.sched.pushMissed = true // an edit was made while it was down
	h.health.Store(`{"boot_id":"third","generation":1}`)
	check("missed a push", 3, 1)
	h.health.Store(`{"ok":true}`)
	check("older than boot_id", 3, 1)
	h.srv.Close()
	check("not running", 3, 1)
	if afterPush != 3 {
		t.Errorf("AfterPush ran %d times, want once per push", afterPush)
	}

	h.sched.pushRetryOverride = time.Millisecond
	if _, err := h.sched.PushNow(t.Context()); err == nil || !h.sched.pushMissed {
		t.Errorf("err=%v pushMissed=%v after a push into a closed port", err, h.sched.pushMissed)
	}

}
