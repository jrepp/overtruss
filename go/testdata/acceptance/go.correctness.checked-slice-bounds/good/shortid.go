// Package shortid bounds string prefix slicing and allows fixed-size arrays.
package shortid

import "crypto/sha256"

// Prefix returns at most 8 bytes of id combined with a digest prefix.
func Prefix(id string) string {
	sum := sha256.Sum256([]byte(id))
	if len(id) > 8 {
		id = id[:8]
	}
	return id + string(sum[:4])
}
