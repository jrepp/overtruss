package bad

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestLength(t *testing.T) {
	values := []int{1, 2, 3}
	assert.Equal(t, 3, len(values))
}
