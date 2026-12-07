// Package tooling is a test helper: it may import every layer.
package tooling

import (
	"example.test/layers/client"
	"example.test/layers/server"
)

// Names names both sides.
func Names() []string { return []string{client.Name(), server.Name()} }
