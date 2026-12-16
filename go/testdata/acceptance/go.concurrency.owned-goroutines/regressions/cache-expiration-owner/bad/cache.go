// Package cache starts a TTL cleaner whose private stop channel is never closed.
package cache

import "time"

// Cache keeps a channel but exposes no cancellation or joining contract.
type Cache struct{ done chan struct{} }

// New starts work that survives every caller of this constructor.
func New(ttl time.Duration, evict func()) *Cache {
	cache := &Cache{done: make(chan struct{})}
	go cache.clean(ttl, evict)
	return cache
}

func (cache *Cache) clean(ttl time.Duration, evict func()) {
	ticker := time.NewTicker(ttl)
	defer ticker.Stop()
	for {
		select {
		case <-cache.done:
			return
		case <-ticker.C:
			evict()
		}
	}
}
