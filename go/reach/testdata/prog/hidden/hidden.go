// Package hidden stands for an internal package: nothing outside the
// module can import it, so its exported names are not API.
package hidden

// Used is called by the program.
func Used() int { return 1 }

// Stale is exported and nothing calls it.
func Stale() int { return 2 } // want unreachable

// Probed is called only by a test.
func Probed() int { return 3 } // want unreachable-tested
