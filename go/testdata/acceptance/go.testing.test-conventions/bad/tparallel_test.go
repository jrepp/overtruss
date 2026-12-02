package bad

import "testing"

func TestGroup(t *testing.T) {
	t.Run("first", func(t *testing.T) {
		t.Parallel()
	})
	t.Run("second", func(t *testing.T) {
		t.Parallel()
	})
}
