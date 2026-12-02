// Package good matches errors through their chain.
package good

import (
	"errors"
	"io"
)

// Done reports end of input, wrapped or not.
func Done(err error) bool {
	return errors.Is(err, io.EOF)
}
