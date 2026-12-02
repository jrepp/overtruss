// Package bad names its errors like ordinary values.
package bad

import "errors"

// NotFound is a sentinel without the Err prefix.
var NotFound = errors.New("not found")

// ParseFailure is an error type without the Error suffix.
type ParseFailure struct{ Line int }

func (ParseFailure) Error() string { return "parse failure" }
