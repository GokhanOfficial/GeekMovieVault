package handler

import (
	"context"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"geekmovievault/internal/catalog"
)

// backgroundJobs runs the fire-and-forget work that a handler kicks off and then
// forgets about: the page-visit insert and the favourite cache warm-up.
//
// Why this exists: both used to be `go h.something(...)` straight from the
// request handler, which is an unbounded goroutine per request. That has three
// distinct failure modes and all three are reachable from outside:
//
//   - No nil check. The goroutine dereferenced h.DB after the handler had already
//     returned. A nil *sqlx.DB is not a nil-checked value inside database/sql —
//     calling Exec on it panics, and a panic in a goroutine that net/http is no
//     longer unwinding is NOT recovered by net/http's per-request recover. The
//     whole process dies, from a request that already produced a perfectly good
//     200. (media.go's page-visit insert is exactly that shape.)
//   - No bound. A loop over the catalogue is one goroutine per detail page, each
//     holding a pooled connection while it waits on a write that is queued behind
//     the others, so the requests that *read* starve too.
//   - No shutdown. Nothing waited for them, so the only thing keeping the
//     goroutines from outliving the process was luck.
//
// The design is a fixed worker pool with a bounded queue, not a semaphore around
// "go": a semaphore still lets every caller create a goroutine, and a goroutine
// parked on a channel is exactly the memory the bound is supposed to prevent. The
// pool creates backgroundJobs workers once, ever, and the queue is where a
// saturated caller is told "no": the job is dropped, counted, and reported.
const (
	// backgroundWorkers is how many jobs run at once. Four is above the number of
	// concurrent SQLite writers this process wants anyway (one writer at a time,
	// plus the cache writer), and low enough that the workers cannot be the reason
	// a request is slow.
	backgroundWorkers = 4

	// backgroundQueueLen is how many jobs may wait. At the observed write rate it
	// drains in milliseconds; it only fills when SQLite is blocked, and dropping
	// is the right answer then (see dropPolicy below).
	backgroundQueueLen = 128

	// backgroundJobTimeout bounds short jobs. Each is either a single-row
	// SQLite INSERT or one upstream detail lookup against a local file, so a job
	// that has not finished in this long is waiting on a lock that is not going to
	// be released. Without the bound, one blocked writer pins a worker forever and
	// the pool degrades to fewer and fewer workers.
	backgroundJobTimeout = 5 * time.Second
)

// backgroundJob is one unit of deferred work. A non-nil error is a real failure
// and is reported; the job's own side effects are best-effort by construction.
type backgroundJob func(ctx context.Context) error

type backgroundPool struct {
	// Tracking jobs have a longer budget than analytics. Cancel them on Close
	// while still draining queued page visits and other short writes.
	trackingCtx    context.Context
	cancelTracking context.CancelFunc
	lookups        chan struct{}
	jobs           chan namedJob
	trackingJobs   chan namedJob
	closed         chan struct{}

	// mu guards stopped and is held across the send into jobs, for the same reason
	// cacheWriter holds it: close(jobs) is a "send on closed channel" panic waiting
	// for a request that is inside the send at that exact moment, and a Handler
	// legitimately outlives its own shutdown (a request goroutine can still be
	// unwinding).
	mu      sync.Mutex
	stopped bool

	closeOnce sync.Once
	wg        sync.WaitGroup

	// Counters, all observability. dropped > 0 means the queue is saturated, which
	// is a real incident: analytics rows are being lost and the admin dashboard is
	// under-reporting. failed > 0 means the writes themselves are erroring, which
	// used to be invisible because the error was logged at Debug level.
	accepted atomic.Int64
	dropped  atomic.Int64
	failed   atomic.Int64
	running  atomic.Int64
	finished atomic.Int64
}

type namedJob struct {
	name           string
	run            backgroundJob
	trackingBudget time.Duration
}

func newBackgroundPool() *backgroundPool {
	return newBackgroundPoolWithBase(context.Background())
}

func newBackgroundPoolWithBase(base context.Context) *backgroundPool {
	if base == nil {
		base = context.Background()
	}
	ctx, cancel := context.WithCancel(base)
	p := &backgroundPool{
		trackingCtx:    ctx,
		cancelTracking: cancel,
		lookups:        make(chan struct{}, 4),
		jobs:           make(chan namedJob, backgroundQueueLen),
		trackingJobs:   make(chan namedJob, backgroundQueueLen),
		closed:         make(chan struct{}),
	}
	const trackingWorkers = 2
	p.wg.Add(backgroundWorkers + trackingWorkers)
	for range trackingWorkers {
		go p.run(p.trackingJobs)
	}
	for i := 0; i < backgroundWorkers; i++ {
		go p.run(p.jobs)
	}
	return p
}

// run is one worker. It exits when Close is called, after a final drain of the
// queue, so nothing that was accepted is silently lost on shutdown.
func (p *backgroundPool) run(jobs <-chan namedJob) {
	defer p.wg.Done()
	for {
		select {
		case job := <-jobs:
			p.execute(job)
		case <-p.closed:
			for {
				select {
				case job := <-jobs:
					p.execute(job)
				default:
					return
				}
			}
		}
	}
}

// unfinished counts the accepted jobs that have not ended. An empty queue and no running
// job do not say that: a worker that has just taken a job is in neither count.
func (p *backgroundPool) unfinished() int64 {
	return p.accepted.Load() - p.finished.Load()
}

func (p *backgroundPool) execute(job namedJob) {
	defer p.finished.Add(1)
	p.running.Add(1)
	defer p.running.Add(-1)

	// A detached, bounded context. Detached because a client navigating away must
	// not cancel an analytics row or a cache warm-up that other requests (and the
	// next page view) depend on; bounded because a job with no deadline is a
	// worker that never comes back.
	base, budget := context.Background(), backgroundJobTimeout
	if job.trackingBudget > 0 {
		base, budget = p.trackingCtx, job.trackingBudget
		if base.Err() != nil {
			return
		}
	}
	ctx, cancel := context.WithTimeout(base, budget)
	defer cancel()

	if err := job.run(ctx); err != nil {
		// Warn, not Debug, and throttled. Debug is why a table that "silently never
		// filled" was indistinguishable from "nobody visits pages" for months; an
		// unthrottled Warn would instead be one line per request under the very
		// load that is causing the failures, which is its own DoS on the log.
		if n := p.failed.Add(1); n == 1 || n%backgroundLogEvery == 0 {
			slog.Warn("background job failed",
				"job", job.name, "err", err, "failed_total", n)
		}
	}
}

// backgroundLogEvery is how often a repeating background failure is reported. The
// first occurrence always is, and then one in every backgroundLogEvery, each line
// carrying the running total so nothing is hidden.
const backgroundLogEvery = 64

// Submit queues a job. It never blocks and never fails the caller: if the queue is
// full the job is dropped and counted.
//
// Dropping is the right call for everything submitted here. A page-visit row and a
// warm cache row are both re-derivable: the visitor opens the page again, and the
// cache is refilled by the next request for that title. Holding the request (or
// the goroutine) to preserve them is how the previous unbounded version turned a
// slow database into a slow server.
func (p *backgroundPool) Submit(name string, job backgroundJob) {
	p.submit(name, 0, job)
}

func (p *backgroundPool) submit(name string, trackingBudget time.Duration, job backgroundJob) {
	if p == nil || job == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.stopped {
		// A Handler outliving its own shutdown is normal. A lost analytics row
		// during that window is not worth an error.
		slog.Debug("background job dropped: pool is shut down", "job", name)
		return
	}
	queue := p.jobs
	if trackingBudget > 0 {
		queue = p.trackingJobs
	}
	select {
	case queue <- namedJob{name: name, run: job, trackingBudget: trackingBudget}:
		// Counted here, at the moment the queue took it, not inside the worker:
		// between the send and the worker's own bookkeeping there is a window in
		// which the job is neither in the channel nor "running", and an observer
		// would conclude the pool had done nothing at all.
		p.accepted.Add(1)
	default:
		if n := p.dropped.Add(1); n == 1 || n%backgroundLogEvery == 0 {
			slog.Warn("background job dropped: queue is full",
				"job", name, "queue_len", len(queue), "dropped_total", n)
		}
	}
}

// Close stops the workers after the jobs already queued have run, and waits for
// the ones in flight.
//
// ctx bounds the wait. When it expires the remaining jobs are abandoned: they are
// analytics rows and cache fills, and holding shutdown open for them would trade a
// cosmetic loss for an unbounded one.
func (p *backgroundPool) Close(ctx context.Context) error {
	if p == nil {
		return nil
	}
	p.closeOnce.Do(func() {
		p.mu.Lock()
		p.stopped = true
		p.mu.Unlock()
		p.cancelTracking()
		close(p.closed)
	})

	done := make(chan struct{})
	go func() {
		p.wg.Wait()
		close(done)
	}()

	select {
	case <-done:
		return nil
	case <-ctx.Done():
		slog.Warn("background jobs did not drain before shutdown",
			"running", p.running.Load(), "unfinished", p.unfinished(), "err", ctx.Err())
		return ctx.Err()
	}
}

// background returns the process-wide pool, starting it on first use.
//
// Lazy for the same reason cacheWriter is: cmd/server builds the Handler with a
// composite literal, so a zero-value channel cannot be assigned in the literal.
func (h *Handler) background() *backgroundPool {
	h.backgroundOnce.Do(func() {
		h.backgroundJobs = newBackgroundPoolWithBase(h.SyncBase)
	})
	return h.backgroundJobs
}

// Limit TMDB calls across concurrent pulls and metadata jobs, including
// the four-way fan-out within each hydration pass.
func (p *backgroundPool) acquireLookup(ctx context.Context) bool {
	select {
	case <-ctx.Done():
		return false
	case p.lookups <- struct{}{}:
		return true
	}
}
func (p *backgroundPool) releaseLookup() { <-p.lookups }

// recordPageVisit appends one row to the analytics table, off the request path.
//
// The three guards are the fix, and each exists for a reason:
//
//   - h.DB == nil. The goroutine used to reach h.DB with nothing between it and a
//     nil pointer, on a code path that does not otherwise need a database at all.
//     A nil *sqlx.DB does not fail, it panics, and a panic in a goroutine outlives
//     net/http's recover and takes the process down.
//   - A bounded, detached context instead of context.Background(). A background
//     context has no deadline, so a queued-behind-everything write holds a pooled
//     connection for as long as the database is busy.
//   - The pool, so the number of live goroutines is backgroundWorkers and not one
//     per request.
func (h *Handler) recordPageVisit(userID int, mediaID, mediaType string) {
	if h == nil || h.DB == nil || userID <= 0 || mediaID == "" || mediaType == "" {
		return
	}
	h.background().Submit("page_visit", func(ctx context.Context) error {
		_, err := h.DB.ExecContext(ctx,
			"INSERT INTO page_visits (user_id, media_id, media_type) VALUES (?, ?, ?)",
			userID, mediaID, mediaType)
		return err
	})
}

// warmFavoriteItem resolves a favourite's display metadata in the background so
// the next favourites render needs no upstream call.
//
// It goes through the same pool: every favourite toggle used to start its own
// goroutine that then made an upstream request, so a script toggling favourites
// was an unbounded fan-out at a third party's API. The pool bounds it, and
// refreshFavoriteItem keeps its own contract (a failure is not an error worth
// propagating — the next request retries).
func (h *Handler) warmFavoriteItem(parent context.Context, mediaID, mediaType string) {
	if h == nil || h.Catalog == nil || mediaID == "" || mediaType == "" {
		return
	}
	lang := catalog.LanguageOf(parent)
	h.background().Submit("favorite_warm", func(ctx context.Context) error {
		h.refreshFavoriteItem(catalog.WithLanguage(ctx, lang), mediaID, mediaType)
		return nil
	})
}
