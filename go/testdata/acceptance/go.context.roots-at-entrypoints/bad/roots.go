// Package roots starts contexts where no lifetime begins.
package roots

import stdctx "context"

// Fetch starts a root under an aliased import; only the type-check sees
// that it is still context.Background.
func Fetch() stdctx.Context {
	return stdctx.Background()
}

// Later promises a context that never arrives.
func Later() stdctx.Context {
	return stdctx.TODO()
}

func WorkContext(stdctx.Context, string) error { return nil }

// Work is not a transparent adapter: it replaces its caller's name.
func Work(name string) error {
	return WorkContext(stdctx.Background(), "different")
}
