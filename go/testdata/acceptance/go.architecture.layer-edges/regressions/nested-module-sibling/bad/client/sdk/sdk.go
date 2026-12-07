// Package sdk lives in a nested module and still may not import the server.
package sdk

import "example.test/layers/server"

// Name borrows the server's name across the divide.
func Name() string { return server.Name() }
