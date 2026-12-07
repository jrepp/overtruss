// Package client imports only the shared support layer.
package client

import "example.test/layers/support"

// Name names the client through the shared helper.
func Name() string { return support.Name("client") }
