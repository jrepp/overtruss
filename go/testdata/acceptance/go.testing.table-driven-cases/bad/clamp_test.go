package clamp

import "testing"

// Each case is written out by hand, so adding one means copying four lines.
func TestClamp(t *testing.T) {
	if got := Clamp(5, 0, 10); got != 5 {
		t.Errorf("inside: got %d", got)
	}
	if got := Clamp(-3, 0, 10); got != 0 {
		t.Errorf("below: got %d", got)
	}
	if got := Clamp(42, 0, 10); got != 10 {
		t.Errorf("above: got %d", got)
	}
}
