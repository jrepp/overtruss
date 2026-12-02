// Package worker registers its loop with an owner that cancels and joins it.
package worker

import "context"

// Group owns the lifetime of registered workers.
type Group interface {
	Go(string, func(context.Context) error)
}

// Start registers the loop with the lifecycle owner.
func Start(g Group, loop func(context.Context) error) {
	g.Go("worker", loop)
}
