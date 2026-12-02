// Package bad silences everything at one site without saying why.
package bad

import "os"

// Remove hides whatever any linter would say about this line.
func Remove(name string) {
	os.Remove(name) //nolint
}
