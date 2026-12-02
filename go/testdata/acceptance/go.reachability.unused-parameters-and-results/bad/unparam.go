// Package bad passes a parameter nothing reads.
package bad

func scale(n int, unused string) int {
	return n * 2
}

// Twice doubles both values.
func Twice(a, b int) int {
	return scale(a, "x") + scale(b, "y")
}
