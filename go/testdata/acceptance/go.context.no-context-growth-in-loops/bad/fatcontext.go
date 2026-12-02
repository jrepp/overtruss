// Package bad grows a context on every iteration.
package bad

import "context"

type key struct{}

// Tag wraps ctx in itself n times.
func Tag(ctx context.Context, n int) context.Context {
	for i := range n {
		ctx = context.WithValue(ctx, key{}, i)
	}
	return ctx
}
