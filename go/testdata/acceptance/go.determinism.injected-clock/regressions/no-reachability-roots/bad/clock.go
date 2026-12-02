// Package clock reads the wall clock from a package with no entry point.
package clock

import "time"

func timestamp() time.Time {
	return time.Now()
}
