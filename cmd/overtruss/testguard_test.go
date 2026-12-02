package main

import (
	"context"
	"os"
	"testing"

	"github.com/jrepp/overtruss/internal/testguard"
)

// The tests run git and read the user's configuration paths, so they run
// with the machine's state replaced.
func TestMain(m *testing.M) { os.Exit(testguard.RunMain(context.Background(), m, os.Environ())) }
