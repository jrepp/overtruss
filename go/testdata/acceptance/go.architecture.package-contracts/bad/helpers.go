package helpers

import "strings"

// Truncate shortens s to n runes.
func Truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

// SplitCSV splits a comma-separated list.
func SplitCSV(s string) []string { return strings.Split(s, ",") }
