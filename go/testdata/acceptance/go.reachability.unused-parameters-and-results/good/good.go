// Package good passes only what is read.
package good

func scale(n int) int {
	return n * 2
}

// Twice doubles both values.
func Twice(a, b int) int {
	return scale(a) + scale(b)
}
