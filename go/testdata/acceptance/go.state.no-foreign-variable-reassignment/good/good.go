// Package good defines its own sentinel.
package good

import "errors"

// ErrDone is this package's own end marker.
var ErrDone = errors.New("done")
