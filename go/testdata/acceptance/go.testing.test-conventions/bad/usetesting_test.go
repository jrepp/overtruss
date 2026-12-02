package bad

import (
	"os"
	"testing"
)

func TestScratch(t *testing.T) {
	dir, err := os.MkdirTemp("", "scratch")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.RemoveAll(dir) }()
}
