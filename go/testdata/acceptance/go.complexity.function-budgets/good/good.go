// Package good keeps its functions small.
package good

// Total sums the integers up to n.
func Total(n int) int {
	total := 0
	for i := 1; i <= n; i++ {
		total += i
	}
	return total
}
