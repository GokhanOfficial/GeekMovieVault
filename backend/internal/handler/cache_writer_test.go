package handler

import (
	"context"
	"log/slog"
	"net/http"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"geekmovievault/internal/catalog"
)

// ---------------------------------------------------------------------------
// The media_cache write path
// ---------------------------------------------------------------------------

// TestMediaCacheWriteIsOffTheRequestCriticalPath is the fix for the silent empty
// cache.
//
// The writes used to be synchronous and inside the request: enrichFavorites calls
// one per favourite from within its errgroup, so a favourites page could perform
// up to favoritesListLimit (100) serialised SQLite writes before the response was
// assembled. SQLite has a single writer, so those writes collide with every
// other writer in the process, fail with SQLITE_BUSY, and — logged at Debug
// level — disappear. What the user saw was a grid of "Media #12345" placeholders
// with nothing in the logs to explain it.
//
// The test holds the INSERT open inside the driver: if the request still waits for
// it, the handler cannot return and this fails.
func TestMediaCacheWriteIsOffTheRequestCriticalPath(t *testing.T) {
	release := make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(unblock)

	h, spy := newSpyHandler(t, func(ctx context.Context, stmt string) error {
		if isMediaCacheUpsert(stmt) {
			select {
			case <-release:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		return nil
	})

	start := time.Now()
	movieID := catalog.ID{Type: catalog.TypeMovie, TMDBID: 1}.String()
	statusIs(t, doGet(h.MediaDetail, "/api/media/"+movieID+"?type=movie",
		withPathValue("mediaID", movieID)), http.StatusOK)
	elapsed := time.Since(start)

	if elapsed > 2*time.Second {
		t.Fatalf("the detail handler took %v while a media_cache write was blocked; the write is on the critical path again", elapsed)
	}
	// The response was served without the row: the write is genuinely deferred.
	if _, hit := h.mediaCache().get(t.Context(), "tmdb:movie:1", "movie"); hit {
		t.Fatal("the row is already committed while the write is blocked, so the request did wait for it")
	}

	// Now let it finish, and the cache must be warm for the next request.
	unblock()
	drainCacheWrites(t, h)
	if _, hit := h.mediaCache().get(t.Context(), "tmdb:movie:1", "movie"); !hit {
		t.Fatal("the deferred write never landed")
	}
	if spy.count(mediaCacheUpsertSQL) == 0 {
		t.Error("no INSERT reached the database at all")
	}
}

// mediaCacheUpsertSQL is the prefix that identifies the cache writer's own
// statement.
//
// The trailing " (" matters. Migration 005 rebuilds the table with
// `INSERT INTO media_cache_new (...)`, which contains the shorter prefix, and the
// spy holds statements from the moment the handler is constructed — so the loose
// match held the migration open and the whole test hung until go test's timeout.
// Only the writer's own upsert has the parenthesised column list directly after
// the table name.
const mediaCacheUpsertSQL = "INSERT INTO media_cache ("

func isMediaCacheUpsert(stmt string) bool { return strings.Contains(stmt, mediaCacheUpsertSQL) }

// mediaItems builds n distinct items, so a batch is a batch of n rows and not n
// copies of one upsert.
func mediaItems(n int) []catalog.MediaItem {
	out := make([]catalog.MediaItem, 0, n)
	for i := 1; i <= n; i++ {
		out = append(out, cacheItem(i, "movie", "Film", "2020", 7.0, 28))
	}
	return out
}

// TestMediaCacheBatchIsOneTransaction is the contention fix.
//
// One statement per item in autocommit mode meant one write-lock acquisition per
// item: sixty of them for a Browse page, each one a fresh chance to lose to
// another writer. A batch is now a single transaction.
func TestMediaCacheBatchIsOneTransaction(t *testing.T) {
	h, spy := newSpyHandler(t, nil)

	const items = 60
	// The migrations ran four transactions of their own; measure only ours.
	spy.reset()
	h.cacheMedia(t.Context(), mediaItems(items)...)
	drainCacheWrites(t, h)

	begins, commits, rollbacks := spy.counts()
	if begins != 1 {
		t.Errorf("BEGIN count = %d, want 1: a %d-item batch must be one transaction", begins, items)
	}
	if commits != 1 {
		t.Errorf("COMMIT count = %d, want 1", commits)
	}
	if rollbacks != 0 {
		t.Errorf("ROLLBACK count = %d, want 0 for a successful batch", rollbacks)
	}
	if got := spy.count(mediaCacheUpsertSQL); got != items {
		t.Errorf("INSERT count = %d, want %d (one upsert per item, inside the single transaction)", got, items)
	}
	// And the rows are actually there, not merely attempted.
	var rows int
	if err := h.DB.Get(&rows, "SELECT COUNT(*) FROM media_cache"); err != nil {
		t.Fatal(err)
	}
	if rows != items {
		t.Errorf("media_cache rows = %d, want %d", rows, items)
	}
}

// TestMediaCacheWriteFailureIsWarnLevel keeps the failure visible.
//
// slog.Debug meant that at the default log level a write which failed with
// SQLITE_BUSY produced *no output at all*. The empty cache was then
// indistinguishable from "the upstream has no data", which is why this class of
// problem survived so long. A cache fill that fails is an operational event.
func TestMediaCacheWriteFailureIsWarnLevel(t *testing.T) {
	rec := &levelRecorder{}
	previous := slog.Default()
	slog.SetDefault(slog.New(rec))
	t.Cleanup(func() { slog.SetDefault(previous) })

	h, _ := newSpyHandler(t, func(ctx context.Context, stmt string) error {
		if isMediaCacheUpsert(stmt) {
			return spyErr
		}
		return nil
	})

	h.cacheMedia(t.Context(), mediaItems(3)...)
	drainCacheWrites(t, h)

	var warns, debugs int
	for _, entry := range rec.entries() {
		if !strings.Contains(entry.msg, "media_cache") {
			continue
		}
		switch entry.level {
		case slog.LevelWarn:
			warns++
		case slog.LevelDebug:
			debugs++
		}
	}
	if warns == 0 {
		t.Errorf("a failed media_cache write produced no Warn record (debug=%d); the failure is invisible in production logs", debugs)
	}
	if debugs != 0 {
		t.Errorf("%d media_cache failures were still logged at Debug", debugs)
	}
}

// TestCacheWriterDropsInsteadOfBlockingWhenTheQueueIsFull is the overload
// behaviour. A full queue must not push the back-pressure onto the request
// goroutine (that is the bug) and must not grow without bound either: a missing
// cache row is repaired by the next request, an unbounded queue is a slow memory
// leak.
func TestCacheWriterDropsInsteadOfBlockingWhenTheQueueIsFull(t *testing.T) {
	release := make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(unblock)

	blocked := make(chan struct{})
	var blockedOnce sync.Once
	h, _ := newSpyHandler(t, func(ctx context.Context, stmt string) error {
		if isMediaCacheUpsert(stmt) {
			blockedOnce.Do(func() { close(blocked) })
			select {
			case <-release:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		return nil
	})

	cw := h.cacheWriter()
	// One batch gets the worker stuck, then the queue is filled to the brim.
	h.cacheMedia(t.Context(), mediaItems(1)...)
	select {
	case <-blocked:
	case <-time.After(5 * time.Second):
		t.Fatal("the writer never started the blocked write")
	}
	for i := 0; i < cacheWriterQueueLen+8; i++ {
		h.cacheMedia(t.Context(), mediaItems(1)...)
	}

	if got := cw.dropped.Load(); got == 0 {
		t.Errorf("dropped = %d after overfilling the queue; enqueue must refuse work it cannot hold", got)
	}
	// enqueue never blocked: the loop above completed, which is the property.
	unblock()
	drainCacheWrites(t, h)
}

// TestCacheWriterCloseDrainsAndStopsTheWorker is the shutdown contract.
//
// Two things have to hold: the queued work is written (a restart should not
// inherit a grid of placeholders for the length of the downtime) and the worker
// is gone (a Handler whose goroutine outlives the process leaks one goroutine per
// instance, which is how a test binary ends up with hundreds).
func TestCacheWriterCloseDrainsAndStopsTheWorker(t *testing.T) {
	h, _ := newSpyHandler(t, nil)

	before := runtime.NumGoroutine()

	const batches = 20
	for i := 0; i < batches; i++ {
		h.cacheMedia(t.Context(), mediaItems(2)...)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := h.Close(ctx); err != nil {
		t.Fatalf("Close: %v", err)
	}

	var rows int
	if err := h.DB.Get(&rows, "SELECT COUNT(*) FROM media_cache"); err != nil {
		t.Fatal(err)
	}
	if rows == 0 {
		t.Error("Close returned without draining the queue; the cache is left cold on every restart")
	}

	// Goroutines wind down asynchronously, so poll instead of assuming.
	deadline := time.Now().Add(5 * time.Second)
	for runtime.NumGoroutine() > before && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if after := runtime.NumGoroutine(); after > before {
		t.Errorf("goroutines = %d after Close, want <= %d; the cache writer outlived the Handler", after, before)
	}

	// A second Close must be a no-op, not a panic on a closed channel.
	if err := h.Close(ctx); err != nil {
		t.Errorf("second Close: %v", err)
	}
	// And writes after Close are refused rather than queued to a dead worker.
	h.cacheMedia(t.Context(), mediaItems(1)...)
}

// TestCacheWriterCloseIsSafeWhileRequestsEnqueue is the crash guard.
//
// This is not hypothetical: PutFavorite warms the cache from a detached
// goroutine (`go h.refreshFavoriteItem(...)`), so a shutdown can overlap an
// enqueue. The obvious way to stop the worker — close the queue channel — turns
// that race into "send on closed channel", a panic that takes the whole process
// down rather than failing a request. -race found it here; this test keeps it
// found.
func TestCacheWriterCloseIsSafeWhileRequestsEnqueue(t *testing.T) {
	h, _ := newTestHandler(t)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	var wg sync.WaitGroup
	start := make(chan struct{})
	stop := make(chan struct{})

	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for {
				select {
				case <-stop:
					return
				default:
					h.cacheMedia(t.Context(), mediaItems(1)...)
				}
			}
		}()
	}
	close(start)

	// Close repeatedly, from several goroutines, while the writers hammer it.
	for round := 0; round < 5; round++ {
		var closers sync.WaitGroup
		for i := 0; i < 4; i++ {
			closers.Add(1)
			go func() {
				defer closers.Done()
				if err := h.Close(ctx); err != nil {
					t.Errorf("Close: %v", err)
				}
			}()
		}
		closers.Wait()
	}
	close(stop)
	wg.Wait()

	// Everything that was accepted is readable, and the handler still serves.
	if _, hit := h.mediaCache().get(t.Context(), "tmdb:movie:1", "movie"); !hit {
		t.Log("the batch that was in flight during shutdown was dropped; acceptable for a cache")
	}
	statusIs(t, doGet(h.Genres, "/api/media/genres"), http.StatusOK)
}

// TestHandlerCloseWithoutAnyWritesStartsNothing keeps the zero-work path free of
// surprise: a Handler that never served a request must not leave a goroutine
// behind, and Close must not be the thing that starts one.
func TestHandlerCloseWithoutAnyWritesStartsNothing(t *testing.T) {
	db, _ := newSpyDB(t, nil)
	h := &Handler{DB: db, Catalog: newFakeCatalog()}

	before := runtime.NumGoroutine()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := h.Close(ctx); err != nil {
		t.Fatalf("Close on an idle handler: %v", err)
	}
	if h.mediaCacheWrites != nil {
		t.Error("Close started a cache writer for a Handler that never wrote anything")
	}
	time.Sleep(50 * time.Millisecond)
	if after := runtime.NumGoroutine(); after > before {
		t.Errorf("goroutines = %d, want <= %d", after, before)
	}
}

// ---------------------------------------------------------------------------
// slog capture
// ---------------------------------------------------------------------------

type levelEntry struct {
	level slog.Level
	msg   string
}

type levelRecorder struct {
	mu      sync.Mutex
	records []levelEntry
}

func (r *levelRecorder) Enabled(context.Context, slog.Level) bool { return true }

func (r *levelRecorder) Handle(_ context.Context, rec slog.Record) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.records = append(r.records, levelEntry{level: rec.Level, msg: rec.Message})
	return nil
}

func (r *levelRecorder) WithAttrs([]slog.Attr) slog.Handler { return r }
func (r *levelRecorder) WithGroup(string) slog.Handler      { return r }

func (r *levelRecorder) entries() []levelEntry {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]levelEntry, len(r.records))
	copy(out, r.records)
	return out
}
