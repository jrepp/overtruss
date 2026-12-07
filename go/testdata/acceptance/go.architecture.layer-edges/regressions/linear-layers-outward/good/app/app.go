// Package app is the outer layer and imports inward.
package app

import "example.test/layers/core"

// Name names the app through the core.
func Name() string { return core.Name() }
