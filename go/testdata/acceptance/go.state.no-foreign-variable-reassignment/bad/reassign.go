// Package bad rewrites another package's sentinel.
package bad

import (
	"errors"
	"io"
)

// Break replaces io.EOF for every other package in the process.
func Break() {
	io.EOF = errors.New("not the end")
}
