// Package pct converts numeric utilization through rune instead of formatting text.
package pct

// FormatUtilization encodes pct as a Unicode code point instead of decimal text.
func FormatUtilization(pct float64) string {
	return string(rune(int(pct)))
}
