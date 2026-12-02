// Package bad writes a switch that is really an if.
package bad

// Label has one case.
func Label(n int) string {
	switch n {
	case 0:
		return "zero"
	}
	return "other"
}
