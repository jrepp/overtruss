// Package good formats its arguments with matching verbs.
package good

import "fmt"

// Label quotes the name.
func Label(name string) string {
	return fmt.Sprintf("%q", name)
}
