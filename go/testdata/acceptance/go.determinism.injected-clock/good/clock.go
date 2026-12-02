// Package clock is handed the time.
package clock

import "time"

// Clock is the injected source of time.
type Clock interface{ Now() time.Time }

// Age compares two times it was given; Now here is the injected clock's.
func Age(clock Clock, start time.Time) time.Duration {
	return clock.Now().Sub(start)
}
