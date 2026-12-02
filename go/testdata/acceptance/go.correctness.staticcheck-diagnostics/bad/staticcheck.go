// Package bad compares a value with itself.
package bad

// Same is always true.
func Same(n int) bool {
	return n == n
}
