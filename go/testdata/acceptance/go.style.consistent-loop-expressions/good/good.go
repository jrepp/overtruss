// Package good uses the short loop form and the named constants.
package good

import "net/http"

// Count counts to n.
func Count(n int) int {
	total := 0
	for range n {
		total++
	}
	return total
}

// OK writes a named status.
func OK(w http.ResponseWriter) {
	w.WriteHeader(http.StatusOK)
}
