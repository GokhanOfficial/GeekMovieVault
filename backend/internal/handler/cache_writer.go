package handler

import (
	"context"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"geekmovievault/internal/catalog"
	"geekmovievault/internal/models"
)

// cacheWriter is the single background goroutine that persists media_cache rows.
//
// Why this exists: the writes were synchronous and on the request's critical
// path. enrichFavorites calls upsert once per favourite from inside its
// errgroup, so one favourites page could perform up to favoritesListLimit (100)
// serialised SQLite writes before the response was even assembled. SQLite has one
// writer, so those writes queue behind each other and behind every other writer
// in the process, hit SQLITE_BUSY, and — because the error was logged at Debug
// level — disappear. The visible symptom was a favourites grid full of "Media
// #12345" placeholders that nobody could diagnose.
//
// The write itself is a cache fill for a *later* request, so nothing in the
// current response depends on it. That is what makes moving it off the critical
// path free rather than a trade-off.
//
// The design is a bounded channel with a drop policy, not an unbounded queue or a
// goroutine per batch: an unbounded queue is just a slower memory leak, and a
// goroutine per batch is exactly the unbounded goroutine growth this is meant to
// prevent. When the queue is full the batch is dropped, because the next request
// for those items repopulates it and a stale cache row is not a correctness
// problem — a missing one is not either.
const (
	// cacheWriterQueueLen is how many pending batches may wait. At the observed
	// write rate (a handful of pages per second) it is drained in milliseconds;
	// it only fills if SQLite itself is blocked, in which case dropping is the
	// right answer anyway.
	cacheWriterQueueLen = 64

	// cacheWriterBatchTimeout is the ceiling for coalescing. Without it, a burst
	// of one-item batches (every favourite toggle) would each pay their own
	// transaction, and the queue would serialise them one by one.
	cacheWriterBatchTimeout = 50 * time.Millisecond
)

// Rows from different requests can be coalesced in the same transaction.
type cacheRow struct {
	catalog.MediaItem
	language string
}

type cacheWriter struct {
	// store is the synchronous writer this goroutine drives. It is kept as a
	// field rather than captured from the Handler so the writer has no
	// dependency on the Handler being alive.
	store *mediaCacheStore

	queue chan []cacheRow

	// wg tracks the single worker so Close can wait for it instead of assuming.
	wg sync.WaitGroup

	// mu guards stopped, and it is held across the send into queue.
	//
	// The obvious alternative — close(queue) to stop the worker — is a crash:
	// a request goroutine can be inside the send at the moment Close runs, and
	// "send on closed channel" is a panic that takes the process down. The
	// pairing that is actually safe is a mutex around "am I still accepting?"
	// and the send itself, so a send is either fully accepted (and therefore
	// guaranteed to be visible to the worker's final drain) or refused.
	mu      sync.Mutex
	stopped bool

	// closed is closed exactly once, after stopped is set, to wake the worker.
	closed    chan struct{}
	closeOnce sync.Once

	// dropped counts batches refused because the writer was full or stopping, and
	// written counts committed batches. Both are observability: a queue that is
	// permanently full means SQLite is wedged, which is a real incident and not
	// something to hide.
	dropped atomic.Int64
	written atomic.Int64
}

// newCacheWriter starts the worker goroutine. The caller must Close it.
func newCacheWriter(store *mediaCacheStore) *cacheWriter {
	cw := &cacheWriter{
		store:  store,
		queue:  make(chan []cacheRow, cacheWriterQueueLen),
		closed: make(chan struct{}),
	}
	cw.wg.Add(1)
	go cw.run()
	return cw
}

// enqueue hands a batch to the worker. It never blocks and never fails the
// caller: the batch is dropped if the queue is full or the writer is closing.
func (cw *cacheWriter) enqueue(ctx context.Context, items ...catalog.MediaItem) {
	if cw == nil || len(items) == 0 {
		return
	}
	// Copy: the caller owns its slice and may reuse it. A shared backing array
	// here would be a data race on a slice the request goroutine is still reading.
	lang := catalog.LanguageOf(ctx)
	batch := make([]cacheRow, len(items))
	for i, item := range items {
		batch[i] = cacheRow{secureArtwork(item), lang}
	}

	cw.mu.Lock()
	defer cw.mu.Unlock()
	if cw.stopped {
		// The writer is gone. Handlers legitimately outlive a shutdown (the
		// favourite toggle warms the cache from a detached goroutine), and a cache
		// write is the one thing that is safe to lose.
		slog.Debug("media_cache write dropped: writer is shut down", "items", len(batch))
		return
	}
	select {
	case cw.queue <- batch:
	default:
		cw.dropped.Add(1)
		slog.Warn("media_cache write dropped: writer queue is full",
			"items", len(batch), "queue_len", len(cw.queue), "dropped_total", cw.dropped.Load())
	}
}

// run is the single writer goroutine.
//
// The coalescing window is what keeps this from becoming a bottleneck of its own:
// batches that arrive within cacheWriterBatchTimeout of each other are merged
// into one transaction, so a burst of N favourites costs one write, not N.
func (cw *cacheWriter) run() {
	defer cw.wg.Done()

	for {
		select {
		case batch := <-cw.queue:
			drainInto(&batch, cw.queue, cacheWriterBatchTimeout)
			cw.write(batch)
		case <-cw.closed:
			// Final drain. Because enqueue holds cw.mu across its send and Close
			// takes cw.mu before closing cw.closed, every batch that was accepted
			// is already in the queue here — nothing accepted can be missed.
			for {
				select {
				case batch := <-cw.queue:
					cw.write(batch)
				default:
					return
				}
			}
		}
	}
}

func (cw *cacheWriter) write(batch []cacheRow) {
	cw.store.upsert(batch...)
	cw.written.Add(1)
}

// drainInto merges further queued batches into dst within the window.
func drainInto(dst *[]cacheRow, queue <-chan []cacheRow, window time.Duration) {
	timer := time.NewTimer(window)
	defer timer.Stop()
	for {
		select {
		case next := <-queue:
			*dst = append(*dst, next...)
		case <-timer.C:
			return
		}
	}
}

// Close stops the worker after the batches already queued have been written.
//
// The drain is deliberate: dropping pending cache writes on shutdown would leave
// the favourites grid full of placeholders for exactly as long as the process
// stays down, which is the symptom this whole mechanism exists to remove. ctx
// bounds the wait so a wedged database cannot hold shutdown open forever — after
// it expires the remaining batches are lost, which is a cache, not data.
func (cw *cacheWriter) Close(ctx context.Context) error {
	if cw == nil {
		return nil
	}
	cw.closeOnce.Do(func() {
		cw.mu.Lock()
		cw.stopped = true
		cw.mu.Unlock()
		close(cw.closed)
	})

	done := make(chan struct{})
	go func() {
		cw.wg.Wait()
		close(done)
	}()

	select {
	case <-done:
		return nil
	case <-ctx.Done():
		slog.Warn("media_cache writer did not drain before shutdown", "err", ctx.Err())
		return ctx.Err()
	}
}

// cacheWriter returns the process-wide background writer, starting it on first
// use. It is created lazily rather than in a struct literal because cmd/server
// builds the Handler with a composite literal and a zero-value channel cannot be
// used.
func (h *Handler) cacheWriter() *cacheWriter {
	h.mediaCacheWritesOnce.Do(func() {
		h.mediaCacheWrites = newCacheWriter(h.mediaCache())
	})
	return h.mediaCacheWrites
}

// cacheMedia persists items in the background.
//
// This is the entry point every handler must use instead of calling
// mediaCache().upsert directly, and that is not a style preference: a
// synchronous upsert on a request path is the defect being fixed here. The
// direct call remains available (and is what the tests use to set up a warm
// cache) for code that genuinely needs the row to be there when it returns.
func (h *Handler) cacheMedia(ctx context.Context, items ...catalog.MediaItem) {
	if len(items) == 0 {
		return
	}
	h.cacheWriter().enqueue(ctx, items...)
}

// cachedMedia is mediaCache().get with its artwork fit to be served: whatever the
// row holds, an insecure TMDB URL must not reach an https page.
func (h *Handler) cachedMedia(ctx context.Context, mediaID, mediaType string) (catalog.MediaItem, bool) {
	item, ok := h.mediaCache().get(ctx, mediaID, mediaType)
	return secureArtwork(item), ok
}

func secureArtwork(item catalog.MediaItem) catalog.MediaItem {
	item.Poster = models.SecureImageURL(item.Poster)
	item.Backdrop = models.SecureImageURL(item.Backdrop)
	return item
}

// Close releases the Handler's background resources. cmd/server calls it as part
// of graceful shutdown, after http.Server.Shutdown has returned: at that point no
// request is running any more, so no new batch can arrive and the writer's queue
// can be drained without racing a request.
//
// Calling it twice is safe; calling it on a Handler that never served a request is
// also safe, because nothing was ever started.
func (h *Handler) Close(ctx context.Context) error {
	if h == nil {
		return nil
	}
	h.mediaCacheWritesOnce.Do(func() {
		// Nothing was ever started, so there is nothing to close. The Once must
		// still be consumed, otherwise a later cacheMedia() call would start a
		// writer that nobody can ever close.
		h.mediaCacheWrites = nil
	})
	h.backgroundOnce.Do(func() {
		// Same reasoning as above, and it matters more here: the Once guards
		// goroutine creation, so a request that slips through after Close would
		// otherwise start a pool of workers that no shutdown path can ever stop.
		h.backgroundJobs = nil
	})

	// The deferred-job pool is closed first: its workers write page_visits rows,
	// which are analytics rather than cache, and the cache writer's own drain
	// should not be competing with them for the single SQLite write lock.
	//
	// Both drains share one budget, so a wedged database delays shutdown once, not
	// once per component.
	var firstErr error
	if h.backgroundJobs != nil {
		if err := h.backgroundJobs.Close(ctx); err != nil {
			firstErr = err
		}
	}
	if h.mediaCacheWrites == nil {
		return firstErr
	}
	if err := h.mediaCacheWrites.Close(ctx); err != nil && firstErr == nil {
		firstErr = err
	}
	return firstErr
}
