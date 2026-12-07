// Package core is the inner layer and imports outward.
package core

import "example.test/layers/app"

// Name borrows the outer layer's name.
func Name() string { return app.Name() }
