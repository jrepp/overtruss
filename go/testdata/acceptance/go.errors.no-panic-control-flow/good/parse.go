// Package parse rejects bad input with an error.
package parse

import "errors"

// ErrNegative reports a value below zero.
var ErrNegative = errors.New("negative")

// Positive returns n, or ErrNegative.
func Positive(n int) (int, error) {
	if n < 0 {
		return 0, ErrNegative
	}
	return n, nil
}
