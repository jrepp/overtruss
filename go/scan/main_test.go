package scan

import (
	"context"
	"os"
	"testing"

	"github.com/jrepp/overtruss/internal/testguard"
)

// TestMain isolates the tests from the user’s home and Git configuration.
func TestMain(m *testing.M) {
	os.Exit(testguard.RunMain(context.Background(), m, os.Environ()))
}
