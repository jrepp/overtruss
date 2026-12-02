// Package good keeps its state in a value the caller owns.
package good

// Counter counts requests for one owner.
type Counter struct{ requests int }

// Count bumps this counter.
func (c *Counter) Count() int {
	c.requests++
	return c.requests
}
