// Package clock reads the wall clock directly.
package clock

import wall "time"

// Age reads the clock twice, under an aliased import.
func Age(start wall.Time) wall.Duration {
	if wall.Now().Before(start) {
		return 0
	}
	return wall.Since(start)
}
