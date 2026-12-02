// Package bad writes loops and literals the long way.
package bad

// Count counts to n with a three-clause loop.
func Count(n int) int {
	total := 0
	for i := 0; i < n; i++ {
		total++
	}
	return total
}
