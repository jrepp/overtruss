// Package good writes the loop once.
package good

// Collect prefixes the non-empty items.
func Collect(prefix string, items []string) []string {
	var out []string
	for _, item := range items {
		if item != "" {
			out = append(out, prefix+item)
		}
	}
	return out
}
