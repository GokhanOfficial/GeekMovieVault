// scheduler.go is the 24-hour loop: fetch what is due, then tell the sidecar what
// the pool now is.
//
// WHY THE LOOP LIVES HERE AND NOT IN cmd/server
//
// The pass is one call to Store.Due followed by one SyncOne per entry, and both of
// those already exist and are already tested individually. What this file adds is
// the part that is easy to get wrong: the pass deadline, and the push that makes a
// panel edit reach the sidecar. Both are statements about the manifests package's
// own invariants, so they belong beside the code that holds them.
//
// THE PASS DEADLINE DECIDES HOW MANY MANIFESTS THIS PASS ATTEMPTS; ONLY A FETCH'S
// OWN OUTCOME MAY TOUCH A MANIFEST'S STATE.
//
// That sentence is the whole of rule 3 in this task, and it is the one line that,
// if inverted, corrupts a healthy manifest's backoff. SyncOne's failure path calls
// MarkResult, which increments consecutive_failures and climbs the 1h → 6h → 24h
// ladder. Handing an ALREADY EXPIRED context to SyncOne therefore records a failure
// for a manifest that was never asked: three expiring passes in a row push a
// perfectly good manifest to a 24-hour delay and show the operator "2 consecutive
// failures" for a host that answered fine. So the loop checks passCtx.Err() before
// each entry and stops, and each SyncOne it does start gets its own
// context.WithTimeout(passCtx, perManifestBudget) — a pass running long can shorten
// how many manifests it reaches, never how long the one in flight may take.
//
// ONE GOROUTINE. Run blocks until its context is done, main starts it with that
// context and waits for it, and no part of this file uses context.Background().
// A pass that outlives the interval cannot stack a second one: the select is a
// single `case <-ticker.C`, which drops every tick it was not waiting for, and a
// pass is sequential, so no pass can overlap itself. Both are intended.
package manifests

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"geekmovievault/internal/config"
)

const (
	// schedulerInterval is the product requirement: a manifest is re-checked once a
	// day. It is also the ticker's period, so a due manifest is normally picked up by
	// the next tick.
	schedulerInterval = 24 * time.Hour

	// perManifestBudget bounds one manifest's fetch as seen by the scheduler. It is
	// larger than the fetcher's own fetchTimeout (15 s) on purpose: this is the
	// outer bound that also covers the parse, the row replace and the bookkeeping
	// writes, and it must not be the thing that cuts a 15-second fetch off
	// mid-body. A SyncOne that hits the fetcher's own bound records a timeout; one
	// that hits this bound is wedged somewhere else, which is a bug worth a log line
	// rather than a stored manifest failure.
	perManifestBudget = 30 * time.Second

	// maxPassTimeout caps a whole pass. A pass is a loop of perManifestBudget
	// operations, so its own deadline has to grow with the number of due manifests —
	// but unbounded, twenty wedged manifests would hold the loop for ten minutes
	// while the panel's "sync now" button is waiting behind the same Store. Two
	// minutes is several manifests' worth and still short enough that a stuck pass
	// is visible in the next tick rather than in an hour.
	maxPassTimeout = 2 * time.Minute

	// pushTimeout bounds one POST /registry/sync. The sidecar downloads and requires
	// every bundle the body names, capped at 128 bundles of 2 MiB; on a compose
	// network the transfer is not the cost, the per-bundle downloads are. Two minutes
	// is the same order as the sidecar's own work and short enough that a wedged push
	// does not hold a pass open past maxPassTimeout's reach.
	pushTimeout = 2 * time.Minute

	// pushRetryBudget bounds how long the push keeps retrying a sidecar that is not
	// accepting connections yet, and pushRetryInterval is the pause between attempts.
	//
	// The window has to cover the sidecar's own boot while it initializes and
	// binds its port. Ninety seconds is comfortably past cold startup and still
	// short enough that a genuinely absent sidecar fails the boot pass promptly.
	//
	// The interval is deliberately coarse: each attempt is a TCP dial, so a tighter poll
	// buys nothing but log noise.
	pushRetryBudget   = 90 * time.Second
	pushRetryInterval = 3 * time.Second

	// sidecarCheckInterval is how soon a restarted sidecar is noticed; see checkSidecar.
	sidecarCheckInterval = time.Minute
	sidecarCheckTimeout  = 5 * time.Second

	// maxPushResponseBytes caps the push's answer. The answer carries one entry per
	// provider in the pool — 81 today — and each is a few hundred bytes; 4 MiB is
	// twenty times the largest answer the contract permits and exists so a service
	// that is not the sidecar cannot make this process buffer without limit.
	maxPushResponseBytes = 4 << 20
)

// Scheduler runs Due → SyncOne on a fixed cadence and pushes the surviving pool to
// the sidecar after each pass.
//
// It owns no state that outlives a pass: the Store is the record, and the trigger
// channel is a doorbell rather than a queue. That is what makes a restart safe — the
// next boot's pass reads the same tables and pushes the same body.
type Scheduler struct {
	cfg     *config.Config
	store   *Store
	syncer  *Syncer
	client  *http.Client
	baseURL string

	// trigger is a size-1 doorbell. A send into a full channel is dropped rather than
	// queued: the meaning of the signal is "a pass should happen soon", and a pass
	// already pending or running is already that. Queueing would mean a burst of
	// panel edits replay as N passes, each re-fetching every manifest that is due.
	trigger chan struct{}

	// passTimeout, when positive, replaces the pass deadline computed in pass(). It is
	// set at construction only — see WithPassTimeout — and production leaves it zero.
	passTimeout time.Duration

	// pushRetryOverride, when positive, replaces pushRetryBudget. Same reason as
	// passTimeout: a test has to be able to exhaust the budget in a fraction of a
	// second, and waiting ninety seconds to prove a loop terminates is a test nobody
	// runs. Named differently from the constant so the bare identifier inside push()
	// cannot be misread as the field.
	pushRetryOverride time.Duration

	// now is the clock. It is the Store's own — NewScheduler adopts it, exactly as
	// NewSyncer does — so "is this manifest due" and "when did we last check it" are
	// answered by one source of time.
	now func() time.Time

	// passes counts completed passes. Exported for tests and for a log line that
	// distinguishes "the loop never ran" from "the loop ran and found nothing".
	passes atomic.Int64

	// passMu serializes pass() and PushNow() so a synchronous operator push and a
	// background scheduler pass never overlap on the sidecar or RecordLoads.
	passMu sync.Mutex

	// sidecarBoot is the boot_id of the sidecar process that is up to date, and
	// pushMissed is true after a push that found it down. Guarded by passMu.
	sidecarBoot string
	pushMissed  bool

	// AfterPush, when set before Run, is called after each push the sidecar answered:
	// from then on it no longer asks the providers the panel removed.
	AfterPush func()
}

// SchedulerOption configures a Scheduler. The set is deliberately tiny: a clock,
// because tests need to drive 24-hour arithmetic in microseconds, and an HTTP
// client, because a test needs to point the push at a fixture server.
type SchedulerOption func(*schedulerOptions)

type schedulerOptions struct {
	now               func() time.Time
	client            *http.Client
	baseURL           string
	passTimeout       time.Duration
	pushRetryOverride time.Duration
}

// WithSchedulerClock fixes the scheduler's notion of now. It is installed on the
// Store as well, following NewSyncer's invariant: one instant drives both the
// schedule this loop computes and the stamps the store writes, or the panel shows a
// next check that is not 24 hours after the last one.
func WithSchedulerClock(now func() time.Time) SchedulerOption {
	return func(o *schedulerOptions) { o.now = now }
}

// WithSchedulerClient replaces the push's HTTP client. Tests use it to point at an
// httptest server; production uses the default built in NewScheduler.
func WithSchedulerClient(c *http.Client) SchedulerOption {
	return func(o *schedulerOptions) { o.client = c }
}

// WithPassTimeout replaces the pass's computed deadline. Tests use it to watch a pass
// expire in milliseconds; production has no use for it and does not set it.
//
// It exists because the alternative — a test that blocks a fetch until a two-minute
// deadline passes — is either a two-minute test or a test that cancels the parent
// context instead. Cancelling the parent exercises rule 3, but it cannot tell "the pass
// expired and stopped" apart from "the whole process is shutting down and everything
// stops", and those are different answers to the same assertion.
func WithPassTimeout(d time.Duration) SchedulerOption {
	return func(o *schedulerOptions) { o.passTimeout = d }
}

// WithPushRetryBudget shortens the window in which the push retries a sidecar that has not
// started listening. Tests use it; production takes pushRetryBudget.
func WithPushRetryBudget(d time.Duration) SchedulerOption {
	return func(o *schedulerOptions) { o.pushRetryOverride = d }
}

// WithProviderBaseURL overrides where the push is posted.
//
// Production does not use it — the base URL comes from cfg.ProviderBaseURL, the same
// variable the provider client reads, so one setting cannot point the fan-out and the
// push at two different services. It exists because a test's fixture server has no
// config entry, and the alternative (exporting the field) is a mutable knob on a value
// two goroutines read.
func WithProviderBaseURL(url string) SchedulerOption {
	return func(o *schedulerOptions) { o.baseURL = strings.TrimSuffix(strings.TrimSpace(url), "/") }
}

// NewScheduler builds the loop from the same objects the panel uses.
//
// One Store and one Syncer, shared with the admin API, and that is the point rather
// than an economy: the panel's "sync now" and the daily pass must schedule from the
// same clock and write the same rows, or a manifest synced by hand at 09:00 and by
// the loop at 09:01 would compute two different next-check times for one instant.
func NewScheduler(cfg *config.Config, store *Store, syncer *Syncer, opts ...SchedulerOption) *Scheduler {
	o := schedulerOptions{}
	for _, opt := range opts {
		opt(&o)
	}
	// Same both-directions wiring as NewSyncer: a clock supplied here is installed on
	// the store; no clock here means the store's clock is the instant in play.
	if store != nil {
		if o.now != nil {
			store.now = o.now
		} else {
			o.now = store.now
		}
	}

	s := &Scheduler{
		cfg:               cfg,
		store:             store,
		syncer:            syncer,
		client:            o.client,
		trigger:           make(chan struct{}, 1),
		now:               o.now,
		passTimeout:       o.passTimeout,
		pushRetryOverride: o.pushRetryOverride,
	}
	if s.client == nil {
		// The push gets its OWN client, not provider.Client's. That client's timeout is
		// requestDeadline()+margin — a fan-out budget of roughly 32 s — and a sync that
		// downloads 128 bundles takes minutes. Sharing it would make every slow sync
		// look like a dead sidecar.
		s.client = &http.Client{Timeout: pushTimeout}
	}
	if cfg != nil {
		s.baseURL = strings.TrimSuffix(strings.TrimSpace(cfg.ProviderBaseURL), "/")
	}
	if o.baseURL != "" {
		s.baseURL = o.baseURL
	}
	return s
}

// clock returns the scheduler's clock, defaulting to the wall clock.
func (s *Scheduler) clock() time.Time {
	if s.now == nil {
		return time.Now().UTC()
	}
	return s.now().UTC()
}

// Trigger asks for an off-cadence pass. It never blocks and never fails.
//
// The panel's writes call this: an operator who disables a manifest at 09:00 must
// not keep its providers serving until the next 24-hour tick. The signal is a
// doorbell, so a send into an already-full channel is the correct no-op — a pass is
// pending, which is what the caller wanted.
//
// It is safe on a nil scheduler so a Handler built without one (every handler test
// that predates this task) answers its writes normally.
func (s *Scheduler) Trigger() {
	if s == nil || s.trigger == nil {
		return
	}
	select {
	case s.trigger <- struct{}{}:
	default:
	}
}

// Run blocks until ctx is done, performing one pass immediately and then one per
// schedulerInterval.
//
// The boot pass is not an optimisation: the first push is what populates a sidecar
// that has just restarted with an empty registry, and without it a freshly started
// stack would serve an empty pool until the first tick a day later.
func (s *Scheduler) Run(ctx context.Context) {
	defer func() {
		// A panic in this goroutine would take the process down from code no request
		// triggered and no net/http recover covers. Recovering turns that into a
		// logged bug and a stopped loop, which is the smaller failure.
		if r := recover(); r != nil {
			slog.Error("manifest scheduler panicked; the loop has stopped", "panic", r)
		}
	}()

	s.pass(ctx)
	ticker := time.NewTicker(schedulerInterval)
	defer ticker.Stop()
	sidecar := time.NewTicker(sidecarCheckInterval)
	defer sidecar.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			// A tick that arrived while a pass was running is dropped, not queued: the
			// pass it would have started is the one already underway.
			s.pass(ctx)
		case <-s.trigger:
			s.pass(ctx)
		case <-sidecar.C:
			s.checkSidecar(ctx)
		}
	}
}

// checkSidecar brings a sidecar up to date that restarted or missed a push. An
// unreachable one is left for the next tick.
//
// A restarted sidecar has its bundles from the snapshot and lacks only the host
// allow-list. It gets just that: a push downloads every bundle again, and would replace
// a complete pool with what a failing bundle host still serves.
func (s *Scheduler) checkSidecar(ctx context.Context) {
	var health struct {
		BootID     string `json:"boot_id"`
		Generation *int   `json:"generation"`
	}
	if err := s.sidecarJSON(ctx, http.MethodGet, "/healthz", nil, &health); err != nil || health.BootID == "" {
		return // not running, or older than boot_id
	}
	s.passMu.Lock()
	known, missed := s.sidecarBoot, s.pushMissed
	s.passMu.Unlock()

	var err error
	switch {
	case missed || health.Generation == nil && health.BootID != known:
		_, err = s.PushNow(ctx)
	case health.BootID != known:
		body := map[string][]string{"allow_hosts": s.cfg.ManifestHostAllowlist()}
		if err = s.sidecarJSON(ctx, http.MethodPost, "/registry/allow-hosts", body, nil); err == nil {
			s.passMu.Lock()
			s.sidecarBoot = health.BootID
			s.passMu.Unlock()
		}
	default:
		return
	}
	if err != nil {
		slog.Warn("manifest scheduler: could not update the restarted sidecar", "err", err)
		return
	}
	slog.Info("manifest scheduler: the sidecar is up to date again", "full_push", missed || health.Generation == nil)
}

// sidecarJSON makes one small request to the sidecar.
func (s *Scheduler) sidecarJSON(ctx context.Context, method, path string, body, out any) error {
	ctx, cancel := context.WithTimeout(ctx, sidecarCheckTimeout)
	defer cancel()
	var payload bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&payload).Encode(body); err != nil {
			return err
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, s.baseURL+path, &payload)
	if err != nil {
		return err
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("sidecar answered %d to %s", resp.StatusCode, path)
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(io.LimitReader(resp.Body, maxPushResponseBytes)).Decode(out)
}

// passStats is what one pass did, for the log line and for tests.
type passStats struct {
	due       int
	attempted int
	synced    int
	failed    int
	skipped   int // due, but the pass deadline expired before they were started
	pushed    bool
	loads     int
}

// PushNow pushes the current store state to the sidecar synchronously and
// records the resulting load report in SQLite. It shares passMu with pass() so
// synchronous pushes and scheduled passes never overlap.
//
// Safe on a nil scheduler so tests that construct a Handler without a scheduler
// behave cleanly.
func (s *Scheduler) PushNow(ctx context.Context) (int, error) {
	if s == nil || s.store == nil {
		return 0, nil
	}
	s.passMu.Lock()
	defer s.passMu.Unlock()

	loads, err := s.push(ctx)
	if err != nil {
		return 0, err
	}
	if err := s.store.RecordLoads(ctx, loads); err != nil {
		return len(loads), err
	}
	return len(loads), nil
}

// pass is one Due → SyncOne → push round trip.
func (s *Scheduler) pass(ctx context.Context) {
	if s == nil || s.store == nil || s.syncer == nil {
		return
	}
	s.passMu.Lock()
	defer s.passMu.Unlock()
	// Bounded from the number of due manifests, so a pass cannot outlive its own work
	// by more than maxPassTimeout. The deadline governs whether the NEXT manifest is
	// started; see the file comment.
	due, err := s.store.Due(ctx, s.clock(), 0)
	if err != nil {
		slog.Error("manifest scheduler: read due manifests", "err", err)
		return
	}
	stats := passStats{due: len(due)}

	// The budget covers the FETCHES, and it must still leave room for the push, which
	// runs even when nothing was due — that is how a restarted sidecar gets its pool
	// back. `time.Duration(0) * perManifestBudget` is a zero budget, and a
	// context.WithTimeout with zero is already expired: an empty pass would push with a
	// dead context and every boot after the first would deliver nothing. pushTimeout is
	// the floor.
	//
	// Note what the arithmetic collapses to: the floor is pushTimeout (2 min) and the cap
	// is maxPassTimeout (also 2 min), so in every reachable case the pass deadline is two
	// minutes. perManifestBudget therefore only bites when the PARENT context supplies a
	// shorter deadline — which is why the cap and the floor are named separately rather
	// than folded into one constant: they mean different things and one of them is
	// expected to move.
	budget := time.Duration(len(due)) * perManifestBudget
	if budget < pushTimeout {
		budget = pushTimeout
	}
	if budget > maxPassTimeout {
		budget = maxPassTimeout
	}
	if s.passTimeout > 0 {
		budget = s.passTimeout
	}
	passCtx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()

	for _, entry := range due {
		// Before the call, never after: an expired context handed to SyncOne takes its
		// fail path and climbs the backoff of a manifest that was simply not reached.
		if passCtx.Err() != nil {
			stats.skipped = len(due) - stats.attempted
			slog.Warn("manifest scheduler: pass deadline expired; some manifests were not checked",
				"checked", stats.attempted, "unchecked", stats.skipped)
			break
		}
		stats.attempted++

		// The in-flight manifest gets the full per-manifest budget, not what is left of
		// the pass. The pass bound is about starting the next one.
		oneCtx, oneCancel := context.WithTimeout(passCtx, perManifestBudget)
		_, syncErr := s.syncer.SyncOne(oneCtx, entry)
		oneCancel()

		if syncErr != nil {
			// The text is already truncated and query-redacted by the fetch layer. The
			// manifest's URL is deliberately not logged, even though it is not the
			// secret here: a query string can carry a token, and a log line is one
			// place it would outlive its request.
			stats.failed++
			slog.Warn("manifest scheduler: sync failed", "manifest_id", entry.ID, "err", syncErr)
			continue
		}
		stats.synced++
	}

	// The push runs even when every sync failed. The pool the sidecar has is built
	// from the ROWS, not from this pass's results — a failed fetch leaves the previous
	// rows exactly as they were (SyncOne's comment: a bad minute upstream must not
	// empty the pool) — so a pass with zero successful fetches can still be the first
	// one to deliver a registry after a restart.
	//
	// It gets its OWN timeout, derived from the pass's PARENT rather than from passCtx.
	// passCtx is a fetch budget, and the two budgets are the same size: a pass that
	// spends it all on slow hosts would leave an expired context for the push, and the
	// sidecar would get nothing at exactly the boot where delivering the registry
	// matters most. pushTimeout bounds it, and ctx still cancels it on shutdown.
	pushCtx, pushCancel := context.WithTimeout(ctx, pushTimeout)
	defer pushCancel()
	loads, pushErr := s.push(pushCtx)
	if pushErr != nil {
		// Logged, recorded in the pass summary, and NOT written into any manifest's
		// last_error: the manifest fetched fine, and last_error is what the panel shows
		// as "this manifest is broken". The next pass retries; the sidecar keeps its
		// previous registry meanwhile.
		slog.Warn("manifest scheduler: registry push failed; the sidecar keeps its previous pool", "err", pushErr)
	} else {
		stats.pushed = true
		stats.loads = len(loads)
		if err := s.store.RecordLoads(ctx, loads); err != nil {
			// Also not fatal, and also not a manifest failure: the push happened, so the
			// sidecar is serving a correct pool, and only the panel's display of the
			// measured columns is stale. A short context is the usual cause.
			slog.Warn("manifest scheduler: could not record the sidecar's load report", "err", err)
		}
	}

	s.passes.Add(1)
	slog.Info("manifest scheduler: pass complete",
		"due", stats.due, "attempted", stats.attempted, "synced", stats.synced,
		"failed", stats.failed, "skipped", stats.skipped,
		"pushed", stats.pushed, "loads", stats.loads)
}

// registrySyncRequest is the POST /registry/sync body, in the shape
// sidecar/CONTRACT.md documents. Field names are the wire's, not Go's.
type registrySyncRequest struct {
	Source     string             `json:"source"`
	AllowHosts []string           `json:"allow_hosts,omitempty"`
	Manifests  []registryManifest `json:"manifests"`
}

type registryManifest struct {
	ID      string `json:"id"`
	BaseURL string `json:"base_url"`
	Label   string `json:"label,omitempty"`
	Enabled bool   `json:"enabled"`
	// HasHTTPStreams tells the sidecar to add its synthetic `<id>-stream` adapter
	// entry. It is a property of the manifest, not of any provider row, so it cannot
	// be inferred from Providers.
	HasHTTPStreams bool               `json:"has_http_streams"`
	Providers      []registryProvider `json:"providers"`
	Catalogs       []registryCatalog  `json:"catalogs"`
}

type registryProvider struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Filename   string   `json:"filename"`
	Categories []string `json:"categories"`
	Formats    []string `json:"formats"`
	// ExpectedSHA256 is the stored digest, empty on the first push. That emptiness is
	// the design: the sidecar records whatever arrives for a bundle it has never
	// seen, and refuses a later download whose bytes differ. Filling it in here from
	// anything other than a recorded load would invent the one value the gate
	// compares.
	ExpectedSHA256 string `json:"expected_sha256"`
}

type registryCatalog struct {
	ID    string          `json:"id"`
	Type  string          `json:"type"`
	Name  string          `json:"name"`
	Via   string          `json:"via"`
	Extra json.RawMessage `json:"extra,omitempty"`
	Owner string          `json:"owner,omitempty"`
}

// registrySyncAnswer is the subset of the sidecar's answer this package reads.
//
// Only loaded[] and failed[] are decoded. `swap` is deliberately absent: whether the
// sidecar swapped or kept its registry is the sidecar's decision, and the rows still
// describe what it measured either way. A "kept" answer's loaded[] is empty, so
// RecordLoads has nothing to write and the panel keeps showing the previous
// measurement — which is also true.
type registrySyncAnswer struct {
	BootID string           `json:"boot_id"`
	Loaded []loadedProvider `json:"loaded"`
	Failed []failedProvider `json:"failed"`
}

type loadedProvider struct {
	ID         string   `json:"id"`
	ManifestID string   `json:"manifest_id"`
	ProviderID string   `json:"provider_id"`
	Name       string   `json:"name"`
	Hooks      []string `json:"hooks"`
	Categories []string `json:"categories"`
	Formats    []string `json:"formats"`
	SHA256     string   `json:"sha256"`
	// SizeBytes is not in the contract today; see ProviderLoad's comment.
	SizeBytes int64 `json:"size_bytes"`
}

type failedProvider struct {
	ManifestID string `json:"manifest_id"`
	ProviderID string `json:"provider_id"`
	Error      string `json:"error"`
}

// push builds the body from the store and posts it, retrying while the sidecar has not
// started listening yet. It returns the load report for RecordLoads, which is a
// separate call so a caller that cannot write still gets the sidecar updated.
//
// # WHY THE RETRY IS NOT OPTIONAL
//
// compose starts this process on `provider: service_started`, not on the sidecar's
// health, and that is deliberate: a sidecar that must have providers to start could
// never receive the push that would give it any. The sidecar may still be starting
// up when this process begins its boot pass.
//
// Without a retry the boot pass POSTs into a closed port, fails once, logs, and is not
// tried again until the 24-hour tick. A freshly started stack then serves an empty pool
// for a day — the exact failure the boot pass exists to prevent, and the one thing an
// operator would never think to look for, because "it started" and "it knows the pool"
// are different facts.
//
// The retry is bounded by pushRetryBudget and covers only CONNECTION failures. A sidecar
// that answered with a 4xx or a bad body is up and has made a decision; retrying it would
// turn one deterministic refusal (a malformed body this process built, a rejected
// allow-list) into a stall that delays every later manifest and looks like slowness
// rather than a bug.
func (s *Scheduler) push(ctx context.Context) ([]ProviderLoad, error) {
	if s.baseURL == "" {
		return nil, fmt.Errorf("manifests: registry push: no provider base URL configured")
	}

	entries, err := s.store.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("manifests: registry push: read manifests: %w", err)
	}

	body := registrySyncRequest{
		Source:     "panel",
		AllowHosts: s.cfg.ManifestHostAllowlist(),
		Manifests:  make([]registryManifest, 0, len(entries)),
	}
	for _, entry := range entries {
		// Every manifest is sent, enabled or not. The sidecar skips enabled:false
		// itself, and sending only the enabled ones would make "the operator disabled
		// everything" indistinguishable from "the API has nothing to say" — the latter
		// must not swap the pool.
		baseURL, err := BaseURL(entry.URL)
		if err != nil {
			// A manifest whose URL cannot be reduced to a base is one the sidecar
			// could not fetch anything from. It is sent with an empty base_url so the
			// sidecar reports its bundles as failed rather than the whole push being
			// abandoned for one unusable row.
			slog.Warn("manifest scheduler: manifest URL yields no base URL", "manifest_id", entry.ID)
			baseURL = ""
		}

		providers, err := s.store.ListProviders(ctx, entry.ID)
		if err != nil {
			return nil, fmt.Errorf("manifests: registry push: read providers of %s: %w", entry.ID, err)
		}
		catalogs, err := s.store.ListCatalogs(ctx, entry.ID)
		if err != nil {
			return nil, fmt.Errorf("manifests: registry push: read catalogs of %s: %w", entry.ID, err)
		}

		item := registryManifest{
			ID:             entry.ID,
			BaseURL:        baseURL,
			Label:          entry.Label,
			Enabled:        entry.Enabled,
			HasHTTPStreams: entry.HasHTTPStreams,
			Providers:      make([]registryProvider, 0, len(providers)),
			Catalogs:       make([]registryCatalog, 0, len(catalogs)),
		}
		for _, row := range providers {
			if row.Disabled {
				continue
			}
			expectedSHA := row.SHA256
			if entry.AutoApproveHashes {
				// Rolling-branch opt-in: omit expected_sha256 so upstream bundle updates
				// load without manual hash approval. The sidecar's freshly measured
				// sha256 is still persisted via RecordLoads for audit visibility.
				expectedSHA = ""
			}
			item.Providers = append(item.Providers, registryProvider{
				ID:             row.ProviderID,
				Name:           row.Name,
				Filename:       row.Filename,
				Categories:     nonNil(row.Categories),
				Formats:        nonNil(row.Formats),
				ExpectedSHA256: expectedSHA,
			})
		}
		for _, row := range catalogs {
			item.Catalogs = append(item.Catalogs, registryCatalog{
				ID:    row.CatalogID,
				Type:  row.Type,
				Name:  row.Name,
				Via:   row.Via,
				Extra: json.RawMessage(row.Extra),
				Owner: row.Owner,
			})
		}
		body.Manifests = append(body.Manifests, item)
	}

	payload, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("manifests: registry push: encode body: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.baseURL+"/registry/sync", bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("manifests: registry push: build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	// The body is rebuilt per attempt rather than reused: an http.Request's Body is a
	// one-shot reader, and re-sending a consumed one fails with an empty payload that
	// the sidecar would reject as malformed.
	//
	// The retry budget is measured on the WALL clock, not on s.clock(). s.clock() is the
	// schedule's own instant — frozen in tests, and shared with the store so "is this due"
	// and "when did we check it" agree. A frozen clock here would make the budget check
	// below never expire, and the boot pass would spin forever against an absent sidecar.
	retryBudget := s.pushRetryOverride
	if retryBudget <= 0 {
		retryBudget = pushRetryBudget
	}
	started := time.Now()

	// A SIDECAR THAT ANSWERED IS NOT A SIDECAR THAT IS STARTING.
	//
	// The retry above covers a port with no listener. It does NOT cover a sidecar that
	// accepted the POST and then failed the whole build — and the most likely such
	// failure is the one this task's own write-back creates, which is worth spelling out
	// because it is not obvious:
	//
	//   1. This process pushes, the sidecar reports a bundle as loaded with digest D, and
	//      RecordLoads stores D.
	//   2. The bundle's publisher legitimately ships new bytes. The next push carries
	//      expected_sha256=D, the sidecar sees D' and refuses to run it ("bundle hash
	//      changed"). Swap stays "kept", so the last generation — the one built from
	//      bytes this process never verified — keeps serving.
	//
	// Recovery is an explicit operator action (resetting digests in the panel or
	// enabling auto-approve), not an automatic second push. Sending the body again
	// with the digest cleared would accept whatever bytes arrive now, which would
	// make the integrity gate advisory. What an operator gets instead is the row in
	// the panel saying the hash changed.
	//
	// The push itself is left as it was: it reports what the sidecar measured, and the
	// caller records it. Anything else here would be inventing a policy.
	var lastErr error
	for attempt := 0; ; attempt++ {
		resp, err := s.client.Do(req)
		if err != nil {
			// Not after a timeout: that push was too slow, and repeating it every minute
			// would keep the sidecar rebuilding.
			s.pushMissed = !os.IsTimeout(err) && !errors.Is(err, context.Canceled)
			// Only a failure to reach the sidecar is retried; see this function's comment.
			if !isDialFailure(err) {
				return nil, fmt.Errorf("manifests: registry push: %w", err)
			}
			lastErr = err
			remaining := retryBudget - time.Since(started)
			if remaining <= 0 {
				return nil, fmt.Errorf("manifests: registry push: sidecar did not start listening within %s: %w",
					retryBudget, lastErr)
			}
			// The last pause is clamped to what is left, so a budget shorter than the
			// interval still buys at least one more attempt — otherwise a 200 ms budget
			// against a 3 s interval retries zero times and the loop looks unbounded in
			// a different way.
			pause := pushRetryInterval
			if pause > remaining {
				pause = remaining
			}
			slog.Info("manifest scheduler: sidecar is not listening yet; retrying the registry push",
				"attempt", attempt+1, "in", pause)
			// A fresh request per attempt, and a fresh reader over the same bytes.
			req, err = http.NewRequestWithContext(ctx, http.MethodPost, s.baseURL+"/registry/sync", bytes.NewReader(payload))
			if err != nil {
				return nil, fmt.Errorf("manifests: registry push: build request: %w", err)
			}
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Accept", "application/json")
			if waitErr := sleepCtx(ctx, pause); waitErr != nil {
				return nil, fmt.Errorf("manifests: registry push: %w", waitErr)
			}
			continue
		}

		// A bounded read even on the error path: a service that is not the sidecar could
		// otherwise answer with a stream of bytes.
		raw, readErr := io.ReadAll(io.LimitReader(resp.Body, maxPushResponseBytes))
		_ = resp.Body.Close()
		if readErr != nil {
			return nil, fmt.Errorf("manifests: registry push: read answer: %w", readErr)
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return nil, fmt.Errorf("manifests: registry push: sidecar answered %d", resp.StatusCode)
		}

		var answer registrySyncAnswer
		if err := json.Unmarshal(raw, &answer); err != nil {
			return nil, fmt.Errorf("manifests: registry push: decode answer: %w", err)
		}
		s.sidecarBoot, s.pushMissed = answer.BootID, false
		if s.AfterPush != nil {
			s.AfterPush()
		}
		return answer.loads(), nil
	}
}

// isDialFailure reports whether err is "the sidecar is not accepting connections",
// which is the only class the push retries.
//
// The check is on the net error's own shape rather than on the message: a *net.OpError
// from a dial, or the plain connection-refused error it wraps. A ctx cancellation and a
// TLS or DNS failure are NOT retried — the first means shutdown and the second is a
// configuration mistake that waiting cannot fix.
func isDialFailure(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	var opErr *net.OpError
	if errors.As(err, &opErr) {
		return opErr.Op == "dial"
	}
	return errors.Is(err, syscall.ECONNREFUSED)
}

// sleepCtx sleeps for d, or returns early with the context's error.
func sleepCtx(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// loads flattens the answer into the updates RecordLoads applies: one per loaded
// provider, one per failed one.
func (a registrySyncAnswer) loads() []ProviderLoad {
	out := make([]ProviderLoad, 0, len(a.Loaded)+len(a.Failed))
	for _, p := range a.Loaded {
		out = append(out, ProviderLoad{
			ManifestID: p.ManifestID,
			ProviderID: p.ProviderID,
			Name:       p.Name,
			Hooks:      p.Hooks,
			Categories: p.Categories,
			Formats:    p.Formats,
			SHA256:     p.SHA256,
			SizeBytes:  p.SizeBytes,
			Loaded:     true,
		})
	}
	for _, p := range a.Failed {
		out = append(out, ProviderLoad{
			ManifestID: p.ManifestID,
			ProviderID: p.ProviderID,
			Error:      p.Error,
		})
	}
	return out
}

// nonNil returns list, or an empty non-nil slice. The wire carries arrays; a null
// would make the sidecar's own loops do `Array.isArray(null)` checks for a case this
// process can simply not produce.
func nonNil(list []string) []string {
	if list == nil {
		return []string{}
	}
	return list
}
