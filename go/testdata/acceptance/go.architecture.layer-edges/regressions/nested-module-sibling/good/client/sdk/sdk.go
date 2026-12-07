// Package sdk lives in a nested module and imports only support.
package sdk

import "example.test/layers/support"

// Name names the client.
func Name() string { return support.Name("sdk") }
