// Package total adds numbers.
package total

// Sum adds the values.
func Sum(values []int) int {
	// start from zero
	sum := 0
	for _, v := range values {
		sum += v // accumulate
	}
	return sum
}
