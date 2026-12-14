// Package poll clamps caller intervals before starting a ticker.
package poll

import "time"

// NewPoller defaults non-positive intervals to one second.
func NewPoller(interval time.Duration) *time.Ticker {
	if interval <= 0 {
		interval = time.Second
	}
	return time.NewTicker(interval)
}
