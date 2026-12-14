// Package poll starts a ticker on an unguarded caller interval.
package poll

import "time"

// NewPoller panics when interval is zero or negative.
func NewPoller(interval time.Duration) *time.Ticker {
	return time.NewTicker(interval)
}
