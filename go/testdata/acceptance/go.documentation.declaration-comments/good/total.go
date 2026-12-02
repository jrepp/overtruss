// Package total adds numbers.
package total

// Limit is the largest sum Sum reports.
const Limit = 1000

// Pair holds two values.
type Pair struct {
	// A is the first value.
	A int
	B int // the second value
}

// Sum adds the values and stops reporting at Limit. The cap protects the
// caller's fixed-size display, so it is part of the contract.
//
//go:noinline
func Sum(values []int) int {
	sum := 0
	for _, v := range values {
		sum += v //nolint:gosec
	}
	return min(sum, Limit)
}
