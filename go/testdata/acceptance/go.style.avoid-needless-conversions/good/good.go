// Package good converts only when the type changes.
package good

import "strconv"

// Same returns n.
func Same(n int) int {
	return n
}

// Text formats an int directly.
func Text(n int) string {
	return strconv.Itoa(n)
}
