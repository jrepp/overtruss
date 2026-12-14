// Package mutexpool separates locked entrypoints from unlocked helpers.
package mutexpool

import "sync"

// Pool tracks allocated items behind a single RWMutex.
type Pool struct {
	mu    sync.RWMutex
	count int
}

// Rotate holds a write lock and calls an unlocked helper.
func (p *Pool) Rotate() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.count++
	return p.countLocked()
}

// Count acquires a read lock and delegates to countLocked.
func (p *Pool) Count() int {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.countLocked()
}

func (p *Pool) countLocked() int {
	return p.count
}
