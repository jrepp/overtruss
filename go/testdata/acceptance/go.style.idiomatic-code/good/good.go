// Package good writes the if.
package good

// Label names zero.
func Label(n int) string {
	if n == 0 {
		return "zero"
	}
	return "other"
}
