// Package testguard runs integration tests in an isolated home and Git environment.
package testguard

import (
	"context"
	"fmt"
	"os"

	"testing"
)

// activeEnv marks a process whose environment RunMain already isolated.
const activeEnv = "TESTGUARD_ROOT"

// RunMain isolates HOME and git configuration while retaining the installed
// toolchain. A child test process that already has TESTGUARD_ROOT inherits its
// parent's isolation unchanged. base is the environment captured by TestMain.
func RunMain(ctx context.Context, m *testing.M, base []string) int {
	if envValue(base, envName(activeEnv)) != "" {
		return m.Run()
	}
	pins := pinToolchain(ctx, base)

	root, err := os.MkdirTemp("", "overtruss-test-")
	if err != nil {
		fmt.Fprintln(os.Stderr, "testguard: create temporary root:", err)
		return 1
	}
	defer func() { _ = os.RemoveAll(root) }()
	if err := ensureDirs(root); err != nil {
		fmt.Fprintln(os.Stderr, "testguard:", err)
		return 1
	}
	if err := apply(Environ(base, root, pins)); err != nil {
		fmt.Fprintln(os.Stderr, "testguard:", err)
		return 1
	}

	return m.Run()
}
