// Package mutexpool re-acquires an RWMutex along the same call chain.
package mutexpool

import "sync"

// Pool tracks allocated items behind a single RWMutex.
type Pool struct {
	mu    sync.RWMutex
	count int
}

// Rotate holds a write lock and calls Count, which acquires a read lock on the same mutex.
func (p *Pool) Rotate() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.count++
	return p.Count()
}

// Count acquires a read lock on mu.
func (p *Pool) Count() int {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.count
}
