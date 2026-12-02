// Package roots accepts the context its caller owns.
package roots

import "context"

type factory struct{}

// Background is a method of a local type, not the context package's.
func (factory) Background() context.Context { return nil }

// FetchContext derives from the caller's context.
func FetchContext(ctx context.Context) (context.Context, context.CancelFunc) {
	_ = factory{}.Background()
	return context.WithCancel(ctx)
}

// Fetch keeps the legacy API by forwarding to its context-aware form.
func Fetch() (context.Context, context.CancelFunc) {
	return FetchContext(context.Background())
}
