// Package cache delegates TTL cleaner lifetime to the composition root's owner.
package cache

import (
	"context"
	"time"
)

// Owner's implementation must cancel and join registered workers at shutdown.
// This scan fixture proves registration rather than a bare go statement; it
// does not prove that an arbitrary Owner implementation honors its contract.
type Owner interface {
	Go(string, func(context.Context) error)
}

type Cache struct{}

// New registers cleanup work with the caller's lifecycle owner.
func New(owner Owner, ttl time.Duration, evict func()) *Cache {
	cache := &Cache{}
	owner.Go("cache-expiration", func(ctx context.Context) error {
		return cache.clean(ctx, ttl, evict)
	})
	return cache
}

func (cache *Cache) clean(ctx context.Context, ttl time.Duration, evict func()) error {
	ticker := time.NewTicker(ttl)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			evict()
		}
	}
}
