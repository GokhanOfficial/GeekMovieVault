// Package ttlcache is a small bounded in-memory cache with a lifetime per entry.
package ttlcache

import (
	"sync"
	"time"
)

type entry[V any] struct {
	value   V
	expires time.Time
}

// Cache is safe for concurrent use, and its zero value is ready. It hands out values as
// they were stored: the caller copies what it would change.
type Cache[K comparable, V any] struct {
	mu      sync.Mutex
	gen     uint64
	entries map[K]entry[V]
}

// Generation returns the current clear generation so callers can guard writes
// against concurrent Clear calls.
func (c *Cache[K, V]) Generation() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.gen
}

// Get returns the value stored under key while it is live.
func (c *Cache[K, V]) Get(key K) (V, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.entries[key]; ok {
		if time.Now().Before(e.expires) {
			return e.value, true
		}
		delete(c.entries, key)
	}
	var zero V
	return zero, false
}

// Put stores value until the given time. A new key in a cache that already holds limit
// entries first removes the expired ones, or else the one that would expire next.
func (c *Cache[K, V]) Put(key K, value V, until time.Time, limit int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.putLocked(key, value, until, limit)
}

// PutIfGeneration stores value only if Clear has not run since gen was read.
func (c *Cache[K, V]) PutIfGeneration(gen uint64, key K, value V, until time.Time, limit int) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.gen != gen {
		return false
	}
	c.putLocked(key, value, until, limit)
	return true
}

func (c *Cache[K, V]) putLocked(key K, value V, until time.Time, limit int) {
	if c.entries == nil {
		c.entries = make(map[K]entry[V])
	}
	if _, exists := c.entries[key]; !exists && len(c.entries) >= limit {
		c.evict(limit)
	}
	c.entries[key] = entry[V]{value, until}
}

func (c *Cache[K, V]) evict(limit int) {
	now := time.Now()
	var next K
	var soonest time.Time
	for key, e := range c.entries {
		if !now.Before(e.expires) {
			delete(c.entries, key)
		} else if soonest.IsZero() || e.expires.Before(soonest) {
			next, soonest = key, e.expires
		}
	}
	if len(c.entries) >= limit {
		delete(c.entries, next)
	}
}

// Clear removes every entry and advances the cache generation.
func (c *Cache[K, V]) Clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.gen++
	clear(c.entries)
}

// Len counts the entries, expired ones included.
func (c *Cache[K, V]) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.entries)
}
