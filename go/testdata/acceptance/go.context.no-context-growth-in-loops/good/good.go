// Package good derives each iteration's context from the parent.
package good

import "context"

type key struct{}

// Each calls visit with a context derived from the parent, not from the last iteration.
func Each(ctx context.Context, n int, visit func(context.Context)) {
	for i := range n {
		visit(context.WithValue(ctx, key{}, i))
	}
}
