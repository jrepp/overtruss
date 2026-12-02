// Package bad drops the context it was given.
package bad

import "context"

func fetch(ctx context.Context) error { return ctx.Err() }

func inner() error { return fetch(context.Background()) }

// Outer has a context and calls a helper that starts a fresh one.
func Outer(ctx context.Context) error {
	_ = ctx
	return inner()
}
