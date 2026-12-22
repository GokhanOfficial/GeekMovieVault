package handler

import (
	"context"
	"errors"
	"net/http"
	"runtime"
	"sync"
	"testing"
	"time"

	"geekmovievault/internal/catalog"
)

// TestRecordPageVisitSurvivesANilDatabase is the process-killing half of ORTA-4.
//
// The insert used to run in a bare `go func(){ h.DB.Exec(...) }()` with nothing
// between the goroutine and the field. A nil *sqlx.DB is not a nil-checked value
// inside database/sql: calling Exec on it panics, and — unlike a panic in a handler
// — a panic in a goroutine that net/http is no longer unwinding is NOT caught by
// its per-request recover. The whole process dies, from a request that already
// produced its response.
//
// The test cannot observe the crash it is preventing (the process would be gone),
// so it asserts the contract that prevents it: the call is safe with no database at
// all, and it returns.
func TestRecordPageVisitSurvivesANilDatabase(t *testing.T) {
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("recordPageVisit panicked with a nil database: %v — an unrecovered "+
				"panic in a background goroutine takes the process down", r)
		}
	}()

	h := &Handler{}
	h.recordPageVisit(1, "tmdb:movie:42", "movie")

	// Also with the pool already started, which is the state a real request is in.
	h2 := &Handler{}
	h2.background() // start the workers first
	h2.recordPageVisit(1, "tmdb:movie:42", "movie")

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := h2.Close(ctx); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

// TestRecordPageVisitIgnoresNonsenseInput keeps the guard honest: a job that would
// violate a foreign key is not worth a worker, and an empty media id is the sign of
// a caller that has already gone wrong.
func TestRecordPageVisitIgnoresNonsenseInput(t *testing.T) {
	h, _ := newTestHandler(t)
	pool := h.background()

	h.recordPageVisit(0, "tmdb:movie:1", "movie")
	h.recordPageVisit(-1, "tmdb:movie:1", "movie")
	h.recordPageVisit(1, "", "movie")
	h.recordPageVisit(1, "", "movie")
	h.recordPageVisit(1, "tmdb:movie:1", "")

	waitForPool(t, pool)
	if got := pool.accepted.Load(); got != 0 {
		t.Errorf("%d jobs were accepted for input that cannot produce a row", got)
	}
}

// TestBackgroundPoolDropsWhenSaturatedAndCountsIt is the "bounded, and not
// silently" requirement.
//
// The workers are occupied by jobs that block, so the queue is guaranteed to fill.
// The excess must be refused rather than queued (that is the bound) and counted
// (that is the reporting), and the callers must not have been blocked.
func TestBackgroundPoolDropsWhenSaturatedAndCountsIt(t *testing.T) {
	pool := newBackgroundPool()
	t.Cleanup(func() { closePool(t, pool) })

	release := make(chan struct{})
	block := func(ctx context.Context) error {
		select {
		case <-release:
		case <-ctx.Done():
			return ctx.Err()
		}
		return nil
	}

	// Occupy every worker.
	for i := 0; i < backgroundWorkers; i++ {
		pool.Submit("blocker", block)
	}
	waitFor(t, func() bool { return pool.running.Load() == int64(backgroundWorkers) })

	// Fill the queue, then overflow it.
	overflow := 25
	for i := 0; i < backgroundQueueLen+overflow; i++ {
		pool.Submit("filler", func(ctx context.Context) error { return nil })
	}

	if got := pool.dropped.Load(); got != int64(overflow) {
		t.Errorf("dropped = %d, want exactly the %d jobs that did not fit", got, overflow)
	}
	if got := len(pool.jobs); got > backgroundQueueLen {
		t.Errorf("queue holds %d jobs, over its capacity of %d: the bound is not a bound", got, backgroundQueueLen)
	}

	close(release)
}

// TestBackgroundPoolReportsFailuresAtARealLogLevel is the slog.Debug -> real level
// requirement, asserted through the counter the log line carries. Debug is why a
// table that "silently never filled" was indistinguishable from "nobody visits
// pages".
func TestBackgroundPoolReportsFailuresAtARealLogLevel(t *testing.T) {
	pool := newBackgroundPool()
	t.Cleanup(func() { closePool(t, pool) })

	want := errors.New("database is gone")
	for i := 0; i < 5; i++ {
		pool.Submit("page_visit", func(ctx context.Context) error { return want })
	}
	waitForPool(t, pool)

	if got := pool.failed.Load(); got != 5 {
		t.Errorf("failed = %d, want 5: a failing background write must be counted", got)
	}
}

// TestBackgroundPoolCountsSuccessSeparately keeps the two failure modes from being
// conflated: "we refused to try" and "we tried and it broke" need different fixes.
func TestBackgroundPoolCountsSuccessSeparately(t *testing.T) {
	pool := newBackgroundPool()
	t.Cleanup(func() { closePool(t, pool) })

	for i := 0; i < 3; i++ {
		pool.Submit("ok", func(ctx context.Context) error { return nil })
	}
	waitForPool(t, pool)

	if got := pool.accepted.Load(); got != 3 {
		t.Errorf("accepted = %d, want 3", got)
	}
	if got := pool.failed.Load(); got != 0 {
		t.Errorf("failed = %d, want 0", got)
	}
	if got := pool.dropped.Load(); got != 0 {
		t.Errorf("dropped = %d, want 0 on an idle pool", got)
	}
}

// TestBackgroundPoolCloseDrainsAndStopsTheWorkers is the "no goroutine leak, and
// tie it to the Handler's lifetime" requirement.
//
// Two things are asserted: everything accepted before Close is executed (so a
// restart does not lose the analytics rows it already took), and every worker is
// gone afterwards (so the pool cannot outlive shutdown).
func TestBackgroundPoolCloseDrainsAndStopsTheWorkers(t *testing.T) {
	pool := newBackgroundPool()

	var mu sync.Mutex
	ran := 0
	// Exactly the queue's capacity, so nothing is refused and the count below is a
	// statement about the drain rather than about the drop policy.
	const jobs = backgroundQueueLen
	for i := 0; i < jobs; i++ {
		pool.Submit("counted", func(ctx context.Context) error {
			mu.Lock()
			ran++
			mu.Unlock()
			return nil
		})
	}
	if got := pool.dropped.Load(); got != 0 {
		t.Fatalf("dropped = %d for %d jobs into a %d-slot queue; the fixture is wrong",
			got, jobs, backgroundQueueLen)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := pool.Close(ctx); err != nil {
		t.Fatalf("Close: %v", err)
	}

	mu.Lock()
	got := ran
	mu.Unlock()
	if got != jobs {
		t.Errorf("%d of %d accepted jobs ran; Close must drain the queue", got, jobs)
	}

	// Submitting after Close and calling Close repeatedly must not panic.
	pool.Submit("late", func(ctx context.Context) error { return nil })
	if err := pool.Close(ctx); err != nil {
		t.Fatalf("second Close: %v", err)
	}

	if n := pool.running.Load(); n != 0 {
		t.Errorf("%d workers still running after Close", n)
	}
}

// TestBackgroundPoolCloseABandonsAStuckJobRatherThanHanging pins the shutdown
// budget: a job that will not finish must not hold the process open forever, and it
// must say so rather than exiting quietly.
func TestBackgroundPoolCloseABandonsAStuckJobRatherThanHanging(t *testing.T) {
	pool := newBackgroundPool()

	release := make(chan struct{})
	var releaseOnce sync.Once
	openTheGate := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(openTheGate)

	pool.Submit("stuck", func(ctx context.Context) error {
		select {
		case <-release:
		case <-ctx.Done():
			return ctx.Err()
		}
		return nil
	})
	waitFor(t, func() bool { return pool.running.Load() == 1 })

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := pool.Close(ctx); err == nil {
		t.Fatal("Close returned nil; a job that ignores nothing and never ends must not " +
			"be reported as a clean drain")
	}

	openTheGate()
	// A second Close waits for the worker to finish, so the test leaks no goroutine.
	waitCtx, waitCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer waitCancel()
	_ = pool.Close(waitCtx)
}

// TestMediaDetailDoesNotLeakAGoroutinePerRequest is the headline property of the
// whole change, measured rather than reasoned about: N detail views must not produce
// N goroutines alive at once.
//
// The measurement only means something if the writes are made to *pile up*, so the
// test first takes SQLite's single write lock. Every page_visits INSERT then parks
// on SQLITE_BUSY for the duration of the loop. Without that, every goroutine finishes
// in microseconds, a sample taken afterwards shows nothing, and the test would pass
// against the very code it is meant to catch.
func TestMediaDetailDoesNotLeakAGoroutinePerRequest(t *testing.T) {
	h, _ := newTestHandler(t)
	user := newUser(t, h.DB, "alice", false)
	pool := h.background()

	block := h.DB.MustBegin()
	if _, err := block.Exec("UPDATE users SET display_name = display_name WHERE id = ?", user.ID); err != nil {
		t.Fatalf("take the database write lock: %v", err)
	}
	t.Cleanup(func() { _ = block.Rollback() })

	view := func(tmdbID int) {
		id := catalog.ID{Type: catalog.TypeMovie, TMDBID: tmdbID}.String()
		statusIs(t, doGet(h.MediaDetail, "/api/media/"+id+"?type=movie",
			withPathValue("mediaID", id), withUser(&user)), http.StatusOK)
	}

	// Warm-up: this starts the cache writer and opens the pooled SQLite connections
	// the workers will use. Both are lazy, so a baseline taken before the first
	// request counts them as growth and the measurement is measuring the fixture.
	for i := 1; i <= 5; i++ {
		view(i)
	}
	waitFor(t, func() bool { return h.backgroundJobs.running.Load() == backgroundWorkers })
	settle()
	base := runtime.NumGoroutine()

	const requests = 100
	for i := 6; i <= requests+5; i++ {
		view(i)
	}

	// Every worker is now parked inside its INSERT, and the queue behind them is
	// full or nearly so: the worst case for goroutine growth.
	waitFor(t, func() bool {
		return pool.running.Load() == backgroundWorkers
	})
	settle()
	if grew := runtime.NumGoroutine() - base; grew > backgroundWorkers {
		t.Errorf("%d detail views left %d extra goroutines alive at once (bound is %d); "+
			"the page-visit write is still one goroutine per request",
			requests, grew, backgroundWorkers)
	}

	// Release the lock and prove the queue drains. The jobs that were still parked
	// when backgroundJobTimeout expired are abandoned and counted — that is the
	// bound doing its job, and how many of them there are depends on how slow the
	// machine is (four on a normal run, more under -race). So the assertion is an
	// accounting identity, not a row count: accepted == written + failed, with
	// nothing lost uncounted.
	if err := block.Rollback(); err != nil {
		t.Fatal(err)
	}
	waitForPool(t, pool)

	var rows int
	if err := h.DB.Get(&rows, "SELECT COUNT(*) FROM page_visits"); err != nil {
		t.Fatal(err)
	}
	if got, want := pool.accepted.Load(), int64(rows+int(pool.failed.Load())); got != want {
		t.Errorf("pool accepted %d jobs but the database holds %d rows and %d failures; "+
			"a job went missing without being counted", got, rows, pool.failed.Load())
	}
	t.Logf("%d rows written, %d abandoned at the job deadline, %d refused by the full queue",
		rows, pool.failed.Load(), pool.dropped.Load())

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := h.Close(ctx); err != nil {
		t.Fatalf("Close: %v", err)
	}
	waitFor(t, func() bool { return h.backgroundJobs.running.Load() == 0 })
}

// TestFavoriteTogglesDoNotLeakAGoroutinePerWrite is the favourites half of the same
// property, driven through the real endpoint rather than through the helper — the
// call site is the thing that regresses.
//
// Every favourite write starts an upstream detail lookup, so the unbounded version
// was a way to make a script spend a third party's API quota from a single session.
// The upstream is made to stall, which is both the realistic case and the only one
// in which a bound is observable: a bound on work that finishes instantly shows
// nothing.
func TestFavoriteTogglesDoNotLeakAGoroutinePerWrite(t *testing.T) {
	h, fake := newTestHandler(t)
	user := newUser(t, h.DB, "alice", false)
	pool := h.background()

	gate := make(chan struct{})
	var gateOnce sync.Once
	openGate := func() { gateOnce.Do(func() { close(gate) }) }
	t.Cleanup(openGate)
	fake.detailFn = func(ctx context.Context, id catalog.ID) (catalog.Detail, error) {
		select {
		case <-gate:
		case <-ctx.Done():
			return catalog.Detail{}, ctx.Err()
		}
		return defaultDetail(id), nil
	}

	toggle := func(tmdbID int) {
		id := catalog.ID{Type: catalog.TypeMovie, TMDBID: tmdbID}.String()
		statusIs(t, doRequest(h.PutFavorite, http.MethodPut,
			"/api/favorites/"+id+"/movie", "",
			withPathValue("mediaID", id),
			withPathValue("mediaType", "movie"),
			withUser(&user)), http.StatusOK)
	}

	// Warm-up: starts the cache writer and the pooled connections, so they are in
	// the baseline rather than counted as growth.
	for i := 1; i <= 5; i++ {
		toggle(i)
	}
	waitFor(t, func() bool { return pool.running.Load() == backgroundWorkers })
	settle()
	base := runtime.NumGoroutine()

	const writes = 100
	for i := 6; i <= writes+5; i++ {
		toggle(i)
	}
	waitFor(t, func() bool { return pool.running.Load() == backgroundWorkers })
	settle()
	if grew := runtime.NumGoroutine() - base; grew > backgroundWorkers {
		t.Errorf("%d favourite writes left %d extra goroutines alive at once (bound is %d); "+
			"each write is still starting its own goroutine", writes, grew, backgroundWorkers)
	}

	openGate()
	waitForPool(t, pool)
}

// TestWarmFavoriteItemSurvivesAMissingUpstream is the nil guard on the other job.
func TestWarmFavoriteItemSurvivesAMissingUpstream(t *testing.T) {
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("warmFavoriteItem panicked without an upstream: %v", r)
		}
	}()
	h := &Handler{}
	h.warmFavoriteItem(t.Context(), "tmdb:movie:1", "movie")
	if err := h.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

// TestSubmittingAfterHandlerCloseIsANoOp covers the shutdown race directly, in both
// of its shapes.
//
// Handler.Close consumes the Once that guards worker creation. A Handler that never
// served a request must therefore end up with a nil pool rather than one that a
// later request could still start — workers created after shutdown are workers no
// shutdown path can ever stop, which is the goroutine leak this whole file is about.
// A Handler that *did* start a pool keeps it, but stopped: Submit must refuse.
func TestSubmittingAfterHandlerCloseIsANoOp(t *testing.T) {
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("a request that arrived during shutdown panicked: %v", r)
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Never started: Close consumes the Once and leaves a nil pool.
	fresh, _ := newTestHandler(t)
	if err := fresh.Close(ctx); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if got := fresh.background(); got != nil {
		t.Errorf("background() = %v after Close on a handler that never served a request; a "+
			"later request would start workers nothing can stop", got)
	}
	fresh.recordPageVisit(1, "tmdb:movie:1", "movie")
	fresh.warmFavoriteItem(t.Context(), "tmdb:movie:1", "movie")

	// Started: Close stops it, and Submit refuses without running the job.
	used, _ := newTestHandler(t)
	pool := used.background()
	before := runtime.NumGoroutine()
	if err := used.Close(ctx); err != nil {
		t.Fatalf("Close: %v", err)
	}

	var ran bool
	pool.Submit("after-close", func(context.Context) error {
		ran = true
		return nil
	})
	if ran {
		t.Error("a job submitted after Close was executed; the pool must be refusing")
	}
	settle()
	if grew := runtime.NumGoroutine() - before; grew > 0 {
		t.Errorf("%d extra goroutines after Close; the workers did not stop", grew)
	}

	// A second Close must stay quiet.
	if err := used.Close(ctx); err != nil {
		t.Errorf("second Close: %v", err)
	}
}

// waitForPool blocks until the pool has no queued and no running work. It uses the
// suite's own waitFor rather than a second, differently-tuned copy of it.
func waitForPool(t *testing.T, pool *backgroundPool) {
	t.Helper()
	waitFor(t, func() bool { return pool.running.Load() == 0 && len(pool.jobs) == 0 && len(pool.trackingJobs) == 0 })
}

// closePool is a t.Cleanup helper that gives the workers a chance to finish.
func closePool(t *testing.T, pool *backgroundPool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = pool.Close(ctx)
}

// settle gives the runtime a moment to retire goroutines that are already exiting.
func settle() {
	for i := 0; i < 5; i++ {
		runtime.Gosched()
		time.Sleep(10 * time.Millisecond)
	}
}

func TestTrackingJobsCannotStarveAnalytics(t *testing.T) {
	h := &Handler{}
	pool := h.background()
	defer h.Close(context.Background())
	for range 8 {
		pool.submit("tracking", time.Minute, func(ctx context.Context) error { <-ctx.Done(); return nil })
	}
	waitFor(t, func() bool { return pool.running.Load() >= 2 })
	ran := make(chan struct{})
	pool.Submit("analytics", func(context.Context) error { close(ran); return nil })
	select {
	case <-ran:
	case <-time.After(time.Second):
		t.Fatal("analytics starved")
	}
}
