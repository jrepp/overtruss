// Package bad drops an error on the floor.
package bad

import "os"

// Remove ignores the error os.Remove returns.
func Remove(name string) {
	os.Remove(name)
}
