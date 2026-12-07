// Package client reaches into its sibling, the server: a refused layer edge.
package client

import "example.test/layers/server"

// Name borrows the server's name across the divide.
func Name() string { return "client of " + server.Name() }
