package segments

import (
	"sync"
	"time"
)

type cacheEntry[V any] struct {
	value   V
	expires time.Time
}

type ttlCache[K comparable, V any] struct {
	mu      sync.Mutex
	entries map[K]cacheEntry[V]
}

func (c *ttlCache[K, V]) get(key K) (V, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if entry, ok := c.entries[key]; ok {
		if time.Now().Before(entry.expires) {
			return entry.value, true
		}
		delete(c.entries, key)
	}
	var zero V
	return zero, false
}

func (c *ttlCache[K, V]) put(key K, value V, ttl time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()

	now := time.Now()
	if c.entries == nil {
		c.entries = make(map[K]cacheEntry[V])
	}
	if _, exists := c.entries[key]; !exists && len(c.entries) >= cacheLimit {
		var oldestKey K
		var oldestExpiry time.Time
		for k, entry := range c.entries {
			if oldestExpiry.IsZero() || entry.expires.Before(oldestExpiry) {
				oldestKey, oldestExpiry = k, entry.expires
			}
		}
		delete(c.entries, oldestKey)
	}
	c.entries[key] = cacheEntry[V]{value: value, expires: now.Add(ttl)}
}
