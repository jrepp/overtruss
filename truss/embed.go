// Package truss carries the code truss registry as data, so a binary can
// audit a repository that has not adopted a registry of its own.
package truss

import _ "embed"

//go:embed registry.yml
var registry []byte

//go:embed manual.html
var manual []byte

// DefaultRegistry returns the registry this build was compiled with.
func DefaultRegistry() []byte {
	return append([]byte(nil), registry...)
}

// Manual returns the truss manual this build was compiled with: one HTML
// page with a section per truss, generated from the registry and the
// acceptance examples.
func Manual() []byte {
	return append([]byte(nil), manual...)
}

//go:embed llms.txt
var bootstrap string

// Bootstrap returns the agent guide bundled with this executable.
func Bootstrap() string { return bootstrap }
