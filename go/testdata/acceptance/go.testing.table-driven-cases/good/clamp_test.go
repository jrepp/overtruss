package clamp

import "testing"

// The cases are data: adding one is adding a line.
func TestClamp(t *testing.T) {
	cases := []struct {
		name      string
		n, lo, hi int
		want      int
	}{
		{"inside", 5, 0, 10, 5},
		{"below", -3, 0, 10, 0},
		{"above", 42, 0, 10, 10},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := Clamp(tc.n, tc.lo, tc.hi); got != tc.want {
				t.Errorf("got %d, want %d", got, tc.want)
			}
		})
	}
}

func sample(n int) int { return n }

func TestClampFixture(t *testing.T) {
	inputs := []int{sample(1), sample(2), sample(3)}
	if got := Clamp(len(inputs), 0, 10); got != 3 {
		t.Fatalf("got %d, want 3", got)
	}
}
