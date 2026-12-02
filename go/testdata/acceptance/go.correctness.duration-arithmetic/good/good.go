// Package good scales a duration by a count.
package good

import "time"

// Wait returns n seconds.
func Wait(n int) time.Duration {
	return time.Duration(n) * time.Second
}
