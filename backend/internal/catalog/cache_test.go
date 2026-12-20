package catalog

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestLRUEvictsTheLeastRecentlyUsedEntryNotARandomOne pins the O(1) LRU's
// defining property.
//
// The implementation this replaces evicted a *random* half of its map when full,
// because Go randomises map iteration order. That dropped hot entries and
// immediately produced a stampede of the keys it had just dropped — a cache
// that made load worse the more it was used. The order here must be the order of
// use: touching a key has to save it from eviction.
func TestLRUEvictsTheLeastRecentlyUsedEntryNotARandomOne(t *testing.T) {
	c := newLRUCache[int](3, nil)
	c.set("a", 1, time.Hour)
	c.set("b", 2, time.Hour)
	c.set("c", 3, time.Hour)

	// "a" is now the most recently used and "b" the least.
	if _, ok := c.get("a"); !ok {
		t.Fatal("a should be present")
	}

	c.set("d", 4, time.Hour)

	if _, ok := c.get("b"); ok {
		t.Error("b was the least recently used key and should have been evicted")
	}
	if _, ok := c.get("a"); !ok {
		t.Error("a was used most recently and must survive eviction")
	}
	if _, ok := c.get("d"); !ok {
		t.Error("the newly inserted key must be present")
	}
	if total, live := c.stats(); total != 3 || live != 3 {
		t.Errorf("stats() = (%d, %d), want (3, 3)", total, live)
	}
}

// TestLRUExpiredEntryIsRemovedOnRead covers the TTL path: an expired value must
// look like a miss AND stop occupying a slot. A cache that only checked
// freshness on write would hand back stale data forever if nothing ever wrote to
// the key again.
func TestLRUExpiredEntryIsRemovedOnRead(t *testing.T) {
	c := newLRUCache[string](10, nil)
	c.set("k", "v", time.Nanosecond)
	time.Sleep(time.Millisecond) // the expiry is absolute, so this is enough

	if v, ok := c.get("k"); ok {
		t.Fatalf("get() returned %q from an expired entry", v)
	}
	if total, _ := c.stats(); total != 0 {
		t.Errorf("an expired entry was read but not removed: total = %d", total)
	}
}

// TestLRUSetWithNonPositiveTTLDoesNotStore is the "dead entry evicts a live one"
// guard: storing something already expired would push a useful entry out of a
// full cache and then miss on the next read anyway.
func TestLRUSetWithNonPositiveTTLDoesNotStore(t *testing.T) {
	c := newLRUCache[int](1, nil)
	c.set("live", 1, time.Hour)
	c.set("dead", 2, 0)

	if _, ok := c.get("dead"); ok {
		t.Error("a zero-TTL value was stored")
	}
	if _, ok := c.get("live"); !ok {
		t.Error("storing a zero-TTL value evicted a live entry")
	}
}

// TestLRUHandsOutACopyNotTheStoredReference is the concurrent-map-write guard.
//
// The cached value is simultaneously the LRU entry and the singleflight result
// shared by every waiter. If get returned that slice header, a caller appending
// to it would write into the cache's own backing array; the runtime answers a
// concurrent map/slice write that races with a reallocation by throwing, which
// kills the process and cannot be recovered by net/http.
func TestLRUHandsOutACopyNotTheStoredReference(t *testing.T) {
	c := newLRUCache[Page](4, clonePage)
	stored := Page{Items: []MediaItem{{ID: "tmdb:movie:1"}}}
	c.set("p", stored, time.Hour)

	first, ok := c.get("p")
	if !ok {
		t.Fatal("expected a hit")
	}
	first.Items[0].ID = "mutated"

	second, ok := c.get("p")
	if !ok {
		t.Fatal("expected a hit")
	}
	if second.Items[0].ID != "tmdb:movie:1" {
		t.Errorf("mutating a returned Page changed the cached one: got %q", second.Items[0].ID)
	}
}

// TestFetcherCollapsesConcurrentMisses is singleflight's whole reason to exist.
//
// Without it, fifty browsers opening the home page on a cold cache issue 50
// calls per shelf. The fake upstream counts calls, so this asserts the actual
// number of upstream requests — the only measure that matters — rather than
// timing.
func TestFetcherCollapsesConcurrentMisses(t *testing.T) {
	const callers = 40
	var calls atomic.Int32

	// The fetch blocks briefly, so callers that arrive after the flight has
	// started are guaranteed to find it in the air and join it rather than race
	// it. Without the delay the test could pass merely because the goroutines
	// ran in sequence.
	f := newFetcher(newLRUCache[int](16, nil), make(chan struct{}, maxConcurrentUpstream), time.Second)

	var wg sync.WaitGroup
	results := make([]int, callers)
	errs := make([]error, callers)
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			results[i], errs[i] = f.get(context.Background(), "same-key", time.Hour, func(ctx context.Context) (int, error) {
				calls.Add(1)
				time.Sleep(50 * time.Millisecond)
				return 7, nil
			})
		}(i)
	}
	wg.Wait()

	if got := calls.Load(); got != 1 {
		t.Errorf("upstream was called %d times for one key, want exactly 1", got)
	}
	for i := range results {
		if errs[i] != nil {
			t.Fatalf("caller %d failed: %v", i, errs[i])
		}
		if results[i] != 7 {
			t.Errorf("caller %d got %d, want 7", i, results[i])
		}
	}
}

// TestFetcherAdmissionCapsDistinctKeys is the stampede bound.
//
// singleflight only collapses callers that want the SAME key, so it puts no
// limit on how many different keys run at once. A cold favourites grid is up to
// 100 distinct detail keys; unbounded, that is 100 responses and 100 sockets.
// The assertion is on peak concurrency observed inside the fetch, not on wall
// time, so it does not depend on machine speed.
func TestFetcherAdmissionCapsDistinctKeys(t *testing.T) {
	const cap = 2
	const keys = 8

	var inFlight, peak atomic.Int32

	f := newFetcher(newLRUCache[int](32, nil), make(chan struct{}, cap), time.Second)

	var wg sync.WaitGroup
	for i := 0; i < keys; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, err := f.get(context.Background(), keyFor(i), time.Hour, func(ctx context.Context) (int, error) {
				n := inFlight.Add(1)
				if n > peak.Load() {
					peak.Store(n)
				}
				// Hold the slot long enough for the others to pile up behind the
				// semaphore; the exact duration is irrelevant to the assertion.
				time.Sleep(20 * time.Millisecond)
				inFlight.Add(-1)
				return i, nil
			})
			if err != nil {
				t.Errorf("key %d failed: %v", i, err)
			}
		}(i)
	}
	wg.Wait()

	if got := peak.Load(); got > cap {
		t.Errorf("peak concurrent fetches = %d, want at most %d", got, cap)
	}
	if got := peak.Load(); got < 2 {
		t.Logf("note: peak concurrency was %d; the cap was not exercised", got)
	}
}

// TestFetcherCachesTheResultAndSkipsTheFetch is the ordinary hit path: the
// second call must not reach upstream at all.
func TestFetcherCachesTheResultAndSkipsTheFetch(t *testing.T) {
	var calls atomic.Int32
	f := newFetcher(newLRUCache[int](8, nil), make(chan struct{}, 1), time.Second)
	fetch := func(ctx context.Context) (int, error) {
		return int(calls.Add(1)), nil
	}

	first, err := f.get(context.Background(), "k", time.Hour, fetch)
	if err != nil {
		t.Fatalf("first get: %v", err)
	}
	second, err := f.get(context.Background(), "k", time.Hour, fetch)
	if err != nil {
		t.Fatalf("second get: %v", err)
	}
	if first != 1 || second != 1 {
		t.Errorf("got %d then %d, want 1 then 1 from cache", first, second)
	}
	if n := calls.Load(); n != 1 {
		t.Errorf("upstream called %d times, want 1", n)
	}
}

// TestFetcherPropagatesTheFetchErrorAndDoesNotCacheIt: a failed fetch must not
// be remembered, or a single transient outage would keep the key empty for the
// whole TTL.
func TestFetcherPropagatesTheFetchErrorAndDoesNotCacheIt(t *testing.T) {
	want := errors.New("upstream exploded")
	var calls atomic.Int32
	f := newFetcher(newLRUCache[int](8, nil), make(chan struct{}, 1), time.Second)

	_, err := f.get(context.Background(), "k", time.Hour, func(ctx context.Context) (int, error) {
		calls.Add(1)
		return 0, want
	})
	if !errors.Is(err, want) {
		t.Fatalf("get() error = %v, want %v", err, want)
	}

	if _, err := f.get(context.Background(), "k", time.Hour, func(ctx context.Context) (int, error) {
		calls.Add(1)
		return 42, nil
	}); err != nil {
		t.Fatalf("retry after a failed fetch: %v", err)
	}
	if n := calls.Load(); n != 2 {
		t.Errorf("upstream called %d times, want 2: an error must not be cached", n)
	}
}

// TestFetcherHonoursTheCallerContext: a caller that goes away must return
// promptly with its own context error rather than waiting for the flight. The
// flight itself is detached, so another waiter is unaffected — that behaviour is
// covered by the collapsing test.
func TestFetcherHonoursTheCallerContext(t *testing.T) {
	f := newFetcher(newLRUCache[int](8, nil), make(chan struct{}, 1), time.Second)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := f.get(ctx, "k", time.Hour, func(inner context.Context) (int, error) {
		<-inner.Done()
		return 0, inner.Err()
	})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("get() error = %v, want context.Canceled", err)
	}
}

// TestLRUClonePreservesTheNonNilEmptySlice is a regression test for a bug this
// implementation actually had.
//
// The clone used `append([]T(nil), src...)`, which returns nil for an empty source.
// A cached Page with zero items therefore came back from the *second* request with
// `Items: null` while the first returned `[]` — and the frontend reads
// `.items.length`, so an empty shelf turned into a TypeError only on the cache hit.
// The non-nil contract has to survive cloning, not only construction.
func TestLRUClonePreservesTheNonNilEmptySlice(t *testing.T) {
	c := newLRUCache[Page](4, clonePage)
	c.set("empty", Page{Items: []MediaItem{}}, time.Hour)

	got, ok := c.get("empty")
	if !ok {
		t.Fatal("expected a hit")
	}
	if got.Items == nil {
		t.Error("cloning an empty Page turned [] into nil; the JSON would be null and the UI would crash on .items.length")
	}

	d := newLRUCache[Detail](4, cloneDetail)
	d.set("empty", Detail{Seasons: []Season{}, Cast: []Person{}, Crew: []Person{}}, time.Hour)
	if detail, ok := d.get("empty"); !ok {
		t.Fatal("expected a hit")
	} else if detail.Seasons == nil || detail.Cast == nil || detail.Crew == nil {
		t.Errorf("cloning an empty Detail turned a slice into nil: %+v", detail)
	}
}

func keyFor(i int) string {
	return "key-" + string(rune('a'+i))
}
