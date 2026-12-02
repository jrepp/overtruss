// Package bad keeps mutable state at package level.
package bad

var requests int

// Count bumps a counter every caller shares.
func Count() int {
	requests++
	return requests
}
