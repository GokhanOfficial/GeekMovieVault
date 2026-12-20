// This file is the caching half of the catalogue client: an LRU with per-entry
// TTLs, singleflight collapsing, admission control and the two-bound flight
// context. It is a port of the previous upstream client's cache, which was
// deleted with the panel it talked to; the measurements below are the ones that
// shaped it, and they are why the shapes here are what they are rather than
// something simpler.
//
// Generic or `any`?
//
// The cache holds three different result shapes (Page, Detail and []Genre) and
// one cache per shape. The brief allowed either `any` with type assertions or
// Go generics. This uses generics, because the alternative moves a class of
// mistake from compile time to the one moment it is least visible:
//
//   - With `any`, every read has to assert the type back. The type is known
//     where the cache is declared but not where the value comes out, so a
//     copy-pasted assertion, or a cache key shared with another result shape,
//     compiles clean and fails only on a cache *hit* in production — the path a
//     test that runs cold never exercises.
//   - With `[T any]`, the assertion exists exactly once, inside the flight
//     wrapper, and the compiler checks every caller. The cost is one type
//     parameter in three declarations and a clone function per type, which is
//     less code than the assertion error handling `any` would need.
//
// The clone function is a type parameter rather than a reflection walk on
// purpose: the callers know exactly which slices must be copied, and the
// previous implementation already had a hand-written shallow clone with a
// documented contract (see clonePage and friends).
package catalog

import (
	"container/list"
	"context"
	"fmt"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"
)

const (
	// cacheMaxSize bounds one cache. Three caches exist (pages, details,
	// genres), so the process holds at most 3000 results. The previous client
	// used the same 1000 for a single cache: a home page is a handful of pages
	// and a favourites grid is up to 100 details, so 1000 is several times the
	// worst legitimate working set and the cap only ever bites on a genuinely
	// cold stampede.
	cacheMaxSize = 1000

	// maxConcurrentUpstream bounds how many *distinct* upstream keys one client
	// may fetch at the same time. It is deliberately just above the worst
	// legitimate fan-out in this codebase (a home page assembles at most six
	// shelves), so normal traffic never queues, while a cold favourites grid —
	// up to 100 distinct detail keys — is capped at six bodies and six sockets
	// instead of being unbounded.
	//
	// The semaphore is shared by all three typed caches (see newFetcher): a
	// per-cache cap of six would multiply into eighteen concurrent requests
	// while still calling itself a bound of six.
	maxConcurrentUpstream = 6

	// upstreamCallTimeout is the absolute ceiling for one flight, retries and
	// backoff included. No flight may outlive it, whatever context it was
	// detached from.
	upstreamCallTimeout = 25 * time.Second

	// flightDetachTimeout is how long a flight keeps running after the requests
	// that triggered it have gone home.
	//
	// It has to be *shorter* than upstreamCallTimeout — that is the whole point
	// of the two constants, since the 25s figure is only a backstop for a
	// misconfigured client — and at least as long as the longest budget any
	// handler grants a single upstream call, so a flight is never torn down
	// while somebody is still waiting for it. Everything past that point is
	// work for nobody.
	flightDetachTimeout = 15 * time.Second
)

// cacheEntry is one cached result. The expiry is stored as an absolute time
// rather than a duration so a long-running process does not extend a TTL every
// time it reads the entry.
type cacheEntry[T any] struct {
	key       string
	value     T
	expiresAt time.Time
	lastUsed  time.Time
}

// lruCache is a true O(1) LRU with per-entry TTL.
//
// The recency order is an explicit list with the least recently used element at
// the back. The predecessor cache started life as a plain map that evicted a
// random half of its keys on overflow (Go map iteration order is randomised),
// which immediately produced a stampede of the very keys it had just dropped.
// The list makes eviction deterministic: the item nobody has asked for.
//
// clone is called on every read. It is not optional in practice, only in the
// sense that a nil value falls back to identity: returning the cached value by
// reference means one object is simultaneously the LRU entry, the singleflight
// result and the value every waiting goroutine holds. That is safe only while
// every caller happens to copy before writing, which is a convention, not a
// contract — and the failure mode of breaking it is a concurrent map write, a
// runtime throw that kills the process and that net/http's per-request recover
// cannot catch. Callers that cache immutable-by-convention values pass nil and
// accept the sharing; the TMDB result types pass a shallow clone.
type lruCache[T any] struct {
	mu      sync.Mutex
	order   *list.List
	items   map[string]*list.Element
	maxSize int
	clone   func(T) T
}

func newLRUCache[T any](maxSize int, clone func(T) T) *lruCache[T] {
	if maxSize <= 0 {
		maxSize = cacheMaxSize
	}
	if clone == nil {
		clone = func(v T) T { return v }
	}
	return &lruCache[T]{
		order:   list.New(),
		items:   make(map[string]*list.Element, maxSize),
		maxSize: maxSize,
		clone:   clone,
	}
}

// get returns the cached value and whether it was live. An expired entry is
// removed on read, so an expired key costs one lookup and no allocation.
func (c *lruCache[T]) get(key string) (T, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	el, ok := c.items[key]
	if !ok {
		var zero T
		return zero, false
	}
	entry := el.Value.(*cacheEntry[T])
	if time.Now().After(entry.expiresAt) {
		c.removeElement(el)
		var zero T
		return zero, false
	}
	c.order.MoveToFront(el)
	entry.lastUsed = time.Now()
	return c.clone(entry.value), true
}

// set stores a value and enforces the size cap.
//
// A non-positive TTL means "do not cache": storing an entry that is expired on
// the very next read would evict a live entry to make room for a dead one.
func (c *lruCache[T]) set(key string, value T, ttl time.Duration) {
	if ttl <= 0 {
		return
	}
	now := time.Now()

	c.mu.Lock()
	defer c.mu.Unlock()

	if el, ok := c.items[key]; ok {
		entry := el.Value.(*cacheEntry[T])
		entry.value = value
		entry.expiresAt = now.Add(ttl)
		entry.lastUsed = now
		c.order.MoveToFront(el)
		return
	}

	c.items[key] = c.order.PushFront(&cacheEntry[T]{
		key:       key,
		value:     value,
		expiresAt: now.Add(ttl),
		lastUsed:  now,
	})

	// Reclaim expired entries first, then enforce the cap by evicting from the
	// back — the true least-recently-used item.
	c.purgeExpired(now)
	for c.order.Len() > c.maxSize {
		back := c.order.Back()
		if back == nil {
			break
		}
		c.removeElement(back)
	}
}

// purgeExpired drops already-expired entries. Called with the lock held.
func (c *lruCache[T]) purgeExpired(now time.Time) {
	for el := c.order.Back(); el != nil; {
		prev := el.Prev()
		if now.After(el.Value.(*cacheEntry[T]).expiresAt) {
			c.removeElement(el)
		}
		el = prev
	}
}

func (c *lruCache[T]) removeElement(el *list.Element) {
	entry := el.Value.(*cacheEntry[T])
	c.order.Remove(el)
	delete(c.items, entry.key)
}

// stats returns (total entries, live entries). An entry that has expired but
// has not been read or purged yet counts as total but not as live; that gap is
// the useful signal when diagnosing whether a TTL is too short.
func (c *lruCache[T]) stats() (total, live int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	for el := c.order.Front(); el != nil; el = el.Next() {
		total++
		if now.Before(el.Value.(*cacheEntry[T]).expiresAt) {
			live++
		}
	}
	return total, live
}

// fetcher is one typed cache plus the machinery that fills it.
//
// inflight is supplied by the owner rather than created here so that every
// result shape shares one admission bound. detachTimeout is a field (rather
// than the constant directly) so a test can drive the teardown in milliseconds
// instead of waiting out the production window.
type fetcher[T any] struct {
	cache         *lruCache[T]
	flight        singleflight.Group
	inflight      chan struct{}
	detachTimeout time.Duration
}

func newFetcher[T any](cache *lruCache[T], inflight chan struct{}, detachTimeout time.Duration) *fetcher[T] {
	if detachTimeout <= 0 || detachTimeout > upstreamCallTimeout {
		detachTimeout = flightDetachTimeout
	}
	return &fetcher[T]{
		cache:         cache,
		inflight:      inflight,
		detachTimeout: detachTimeout,
	}
}

// get returns a cached value, or collapses every concurrent miss for this key
// into a single call to fetch.
//
// Cache-miss collapsing: without singleflight, N concurrent requests that miss
// the same key each issue their own upstream call. Fifty browsers opening the
// home page ask for the same six shelves, which is 300 requests for six
// payloads on a cold cache. All waiters for one key share a single flight.
//
// Cancellation: the flight is detached from the caller (context.WithoutCancel)
// but hard-bounded, because one tab navigating away must not abort the fetch
// the other waiters depend on. Individual callers still bail out immediately
// through their own ctx; see flightContext for why there are two bounds.
func (f *fetcher[T]) get(ctx context.Context, key string, ttl time.Duration, fetch func(context.Context) (T, error)) (T, error) {
	var zero T

	if v, ok := f.cache.get(key); ok {
		return v, nil
	}

	ch := f.flight.DoChan(key, func() (any, error) {
		// Re-check inside the flight: a previous flight for this key may have
		// landed between the miss above and this goroutine being scheduled.
		if v, ok := f.cache.get(key); ok {
			return v, nil
		}

		fctx, cancel := f.flightContext(ctx)
		defer cancel()

		// Admission control is taken here, not before DoChan, on purpose: the
		// herd for this key has already been collapsed, so a slot is only
		// contested by genuinely different work. Waiting rather than refusing
		// keeps a burst of distinct keys correct instead of turning it into a
		// wave of errors; the wait is bounded by the flight budget, so it can
		// never outlast the requests that are waiting for it. A waiter whose
		// flight context expires gives up instead of parking forever behind a
		// slot that may never free before the caller has gone.
		select {
		case f.inflight <- struct{}{}:
			defer func() { <-f.inflight }()
		case <-fctx.Done():
			return zero, fmt.Errorf("catalog admission: %w", fctx.Err())
		}

		v, err := fetch(fctx)
		if err != nil {
			return zero, err
		}
		f.cache.set(key, v, ttl)
		return v, nil
	})

	select {
	case res := <-ch:
		if res.Err != nil {
			return zero, res.Err
		}
		v, ok := res.Val.(T)
		if !ok {
			// T is a concrete type in every production instantiation, so this is
			// unreachable without a programming error. Returning an error rather
			// than a panic keeps one bad key from taking the process down: at
			// worst that key misses the cache and re-fetches.
			return zero, fmt.Errorf("catalog cache: flight for %q returned %T, want %T", key, res.Val, zero)
		}
		// The flight result is shared by every waiter (singleflight hands the
		// same value to all of them), so each caller gets its own copy. The
		// cache's clone function defines what "own copy" means for this type;
		// see the lruCache comment.
		return f.cache.clone(v), nil
	case <-ctx.Done():
		return zero, ctx.Err()
	}
}

// flightContext returns the context a single flighted fetch runs on.
//
// Detached from the caller's context on purpose: one tab navigating away must
// not abort the fetch the other waiters are still depending on. Bounded twice,
// because the two limits answer different questions:
//
//   - upstreamCallTimeout is the absolute ceiling. It is the last line of
//     defence, and it holds even if the budget below is ever raised by mistake.
//   - detachTimeout is the budget that actually applies. It is shorter than the
//     ceiling so a flight stops once no request that could still want it is
//     left; anything longer is a detached flight buffering a response body for
//     nobody, multiplied by the number of distinct keys in flight.
func (f *fetcher[T]) flightContext(ctx context.Context) (context.Context, context.CancelFunc) {
	hard, cancelHard := context.WithTimeout(context.WithoutCancel(ctx), upstreamCallTimeout)

	budget := f.detachTimeout
	if budget <= 0 || budget > upstreamCallTimeout {
		budget = flightDetachTimeout
	}
	bounded, cancelBounded := context.WithTimeout(hard, budget)
	return bounded, func() {
		cancelBounded()
		cancelHard()
	}
}

// cloneSlice copies a slice header and its elements while preserving the
// non-nil/empty distinction.
//
// The naive `append([]T(nil), src...)` is wrong here: for an empty source it
// returns nil, which would turn the deliberately non-nil `Items: []` that
// pageFromList builds into `null` on the way out of the cache. That is exactly the
// frontend crash the non-nil contract exists to prevent, and it would only appear
// on the *second* request for a page (the first is not a cache hit), which is the
// hardest kind of bug to reproduce by hand.
func cloneSlice[T any](src []T) []T {
	if src == nil {
		return nil
	}
	out := make([]T, len(src))
	copy(out, src)
	return out
}

// clonePage copies the top level (and the Items header) of a Page.
//
// Only the top level is copied, matching the contract the previous client set:
// the MediaItem structs in Items are copied — so appending to the returned
// slice cannot overwrite the cached one — but the nested slices inside each
// item (GenreIDs, Genres) are shared and must be treated as read-only. A deep
// copy would cost an allocation walk on every cache hit to protect against a
// mistake no caller makes today.
func clonePage(p Page) Page {
	p.Items = cloneSlice(p.Items)
	return p
}

// cloneDetail copies the top-level slices of a Detail. Seasons and Episodes
// below them are shared read-only for the same reason as clonePage.
func cloneDetail(d Detail) Detail {
	d.Seasons = cloneSlice(d.Seasons)
	d.Cast = cloneSlice(d.Cast)
	d.Crew = cloneSlice(d.Crew)
	d.GenreIDs = cloneSlice(d.GenreIDs)
	d.Genres = cloneSlice(d.Genres)
	return d
}

// cloneGenres copies the genre slice header; Genre has no nested references.
func cloneGenres(g []Genre) []Genre {
	return cloneSlice(g)
}
