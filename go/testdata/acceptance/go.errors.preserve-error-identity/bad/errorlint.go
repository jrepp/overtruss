// Package bad compares errors by identity.
package bad

import "io"

// Done reports end of input, and misses a wrapped io.EOF.
func Done(err error) bool {
	return err == io.EOF
}
