// Package good threads its context through.
package good

import "context"

func fetch(ctx context.Context) error { return ctx.Err() }

func inner(ctx context.Context) error { return fetch(ctx) }

// Outer passes its context down.
func Outer(ctx context.Context) error { return inner(ctx) }
