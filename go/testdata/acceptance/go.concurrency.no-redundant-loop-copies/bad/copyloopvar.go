// Package bad copies a loop variable the compiler already scopes.
package bad

// Double doubles each value.
func Double(values []int) []int {
	out := make([]int, 0, len(values))
	for _, v := range values {
		v := v
		out = append(out, v*2)
	}
	return out
}
