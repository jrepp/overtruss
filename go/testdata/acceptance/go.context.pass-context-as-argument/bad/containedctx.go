// Package bad stores a context.
package bad

import "context"

// Worker keeps the context it was built with.
type Worker struct {
	ctx context.Context
}

// Err reports the stored context's error.
func (w Worker) Err() error { return w.ctx.Err() }
