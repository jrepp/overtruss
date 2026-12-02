// Package good returns the error it saw.
package good

import (
	"fmt"
	"os"
)

// Both reports whichever stat failed.
func Both(a, b string) error {
	if _, err := os.Stat(a); err != nil {
		return fmt.Errorf("stat %s: %w", a, err)
	}
	if _, err := os.Stat(b); err != nil {
		return fmt.Errorf("stat %s: %w", b, err)
	}
	return nil
}
