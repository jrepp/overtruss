package bad

import "testing"

func checkPositive(t *testing.T, n int) {
	if n <= 0 {
		t.Fatalf("got %d", n)
	}
}

func TestPositive(t *testing.T) {
	checkPositive(t, 1)
}
