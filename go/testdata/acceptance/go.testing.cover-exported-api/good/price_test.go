package price

import "testing"

func TestWithTax(t *testing.T) {
	if got := WithTax(1000, 20); got != 1200 {
		t.Fatalf("WithTax(1000, 20) = %d, want 1200", got)
	}
}
