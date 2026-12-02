// Package bad multiplies two durations.
package bad

import "time"

// Wait scales a duration by a duration.
func Wait(d time.Duration) time.Duration {
	return d * time.Second
}
