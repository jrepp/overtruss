// Package pct formats numeric utilization explicitly as decimal text.
package pct

import "fmt"

// FormatUtilization renders pct with one decimal place.
func FormatUtilization(pct float64) string {
	return fmt.Sprintf("%.1f", pct)
}
