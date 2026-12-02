// Package good uses the loop variable directly.
package good

// Double doubles each value.
func Double(values []int) []int {
	out := make([]int, 0, len(values))
	for _, v := range values {
		out = append(out, v*2)
	}
	return out
}
