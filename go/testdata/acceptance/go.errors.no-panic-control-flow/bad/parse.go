// Package parse panics on input it should reject.
package parse

// Positive panics on a value the caller could have been told about.
func Positive(n int) int {
	if n < 0 {
		panic("negative")
	}
	return n
}
