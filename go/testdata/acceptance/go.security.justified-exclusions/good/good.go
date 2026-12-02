// Package good hashes with SHA-256.
package good

import "crypto/sha256"

// Sum fingerprints data.
func Sum(data []byte) [32]byte {
	return sha256.Sum256(data)
}
