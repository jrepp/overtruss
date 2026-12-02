// Package bad builds slices and addresses the easy wrong way.
package bad

// Squares appends after five zero values it did not mean to keep.
func Squares() []int {
	out := make([]int, 5)
	for i := range 5 {
		out = append(out, i*i)
	}
	return out
}
