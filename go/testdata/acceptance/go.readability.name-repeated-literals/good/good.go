// Package good names its literals.
package good

const (
	pending = "pending"
	factor  = 37
)

// Kind reports whether n is pending.
func Kind(n int) string {
	if n <= 0 {
		return pending
	}
	return "active"
}

// Scale multiplies by the named factor.
func Scale(n int) int {
	return n * factor
}
