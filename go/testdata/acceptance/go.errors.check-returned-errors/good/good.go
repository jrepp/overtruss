// Package good checks the error it is handed.
package good

import (
	"fmt"
	"os"
)

// Remove reports why the file could not be removed.
func Remove(name string) error {
	if err := os.Remove(name); err != nil {
		return fmt.Errorf("remove %s: %w", name, err)
	}
	return nil
}
