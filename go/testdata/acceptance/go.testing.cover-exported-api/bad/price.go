// Package price is public API: other modules can import it.
package price

// WithTax returns an amount in cents with a percentage added.
func WithTax(cents, percent int) int {
	return cents + cents*percent/100
}
