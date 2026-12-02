// Package bad formats a string as a number.
package bad

import "fmt"

// Label uses a verb that does not match its argument.
func Label(name string) string {
	return fmt.Sprintf("%d", name)
}
