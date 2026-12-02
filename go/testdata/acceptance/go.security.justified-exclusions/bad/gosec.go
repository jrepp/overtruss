// Package bad hashes with a broken algorithm.
package bad

import "crypto/md5"

// Sum fingerprints data with MD5.
func Sum(data []byte) [16]byte {
	return md5.Sum(data)
}
