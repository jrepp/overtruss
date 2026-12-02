// Package good takes a context per call.
package good

import "context"

// Worker holds no context.
type Worker struct{ name string }

// Err reports the error of the context the caller passes.
func (w Worker) Err(ctx context.Context) error {
	_ = w.name
	return ctx.Err()
}
