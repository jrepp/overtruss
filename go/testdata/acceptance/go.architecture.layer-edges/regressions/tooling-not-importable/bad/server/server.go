// Package server imports a test helper: tooling is listed by no layer.
package server

import "example.test/layers/tooling"

// Name names the server with the test helper.
func Name() string { return tooling.Fixed() }
