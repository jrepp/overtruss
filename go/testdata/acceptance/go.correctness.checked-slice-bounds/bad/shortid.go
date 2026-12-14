// Package shortid slices caller identifiers without checking length.
package shortid

// Prefix returns an 8-byte prefix and panics when id is shorter than 8 bytes.
func Prefix(id string) string {
	return id[:8]
}
