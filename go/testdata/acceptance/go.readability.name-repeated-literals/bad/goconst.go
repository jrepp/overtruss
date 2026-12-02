// Package bad repeats literals and uses unnamed numbers.
package bad

// Kind repeats one string where a constant belongs.
func Kind(n int) string {
	if n == 0 {
		return "pending"
	}
	if n < 0 {
		return "pending"
	}
	if n%2 == 0 {
		return "pending"
	}
	return "active"
}
