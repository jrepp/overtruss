// Package bad assigns a value it never reads.
package bad

// Pick overwrites its first choice before using it.
func Pick(values []int) int {
	best := 0
	best = len(values)
	best = 7
	return best
}
