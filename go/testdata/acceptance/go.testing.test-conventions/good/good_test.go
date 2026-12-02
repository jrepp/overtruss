package good

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func checkPositive(t *testing.T, n int) {
	t.Helper()
	if n <= 0 {
		t.Fatalf("got %d", n)
	}
}

func TestGroup(t *testing.T) {
	t.Parallel()
	t.Run("length", func(t *testing.T) {
		t.Parallel()
		assert.Len(t, []int{1, 2, 3}, 3)
	})
	t.Run("positive", func(t *testing.T) {
		t.Parallel()
		checkPositive(t, 1)
		assert.NotEmpty(t, t.TempDir())
	})
}
