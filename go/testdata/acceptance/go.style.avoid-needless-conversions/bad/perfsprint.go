package bad

import "fmt"

// Text formats an int through the reflection path.
func Text(n int) string {
	return fmt.Sprintf("%d", n)
}
