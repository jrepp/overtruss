package hidden

import "testing"

func TestProbed(t *testing.T) {
	if Probed() != 3 {
		t.Fatal("Probed")
	}
}
