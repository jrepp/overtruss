// Package clamp limits a number to a range.
package clamp

// Clamp returns n held within lo and hi.
func Clamp(n, lo, hi int) int {
	return min(max(n, lo), hi)
}
