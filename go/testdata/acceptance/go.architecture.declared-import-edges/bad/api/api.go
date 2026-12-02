// Package api reaches into the store: an import edge nobody declared.
package api

import "example.test/edges/store"

// Name names the store through the new edge.
func Name() string { return store.Name() }
