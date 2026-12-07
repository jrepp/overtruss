// Package tooling is a test helper: it may import the server.
package tooling

import "example.test/layers/server"

// Fixed returns the server name for tests.
func Fixed() string { return server.Name() }
