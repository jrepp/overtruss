// Package server is the server side.
package server

import "example.test/layers/support"

// Name names the server.
func Name() string { return support.Name("server") }
