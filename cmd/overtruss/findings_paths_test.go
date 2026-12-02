package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

const findingsPathRegistry = `schema: truss-registry/v1
trusses:
  - code: go.t.case-009
    family: t
    title: Panic sites
    rule: Production code does not panic.
    fix: Return an error.
    mode: observe
    points: [ci]
    control: {tool: scan, check: panics}
    promote_when: the panic count is zero.
`

func findingsPathRoot(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, testRegistryFile), []byte(findingsPathRegistry), privateFileMode))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "pkg"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(root, "pkg", "file with space.go"), []byte("package pkg\nfunc f() { panic(\"bad\") }\n"), privateFileMode))
	require.NoError(t, os.WriteFile(filepath.Join(root, "pkg", "clean.go"), []byte("package pkg\nfunc clean() {}\n"), privateFileMode))
	return root
}

func runFindingsPaths(root string, stdout, stderr *bytes.Buffer, paths ...string) int {
	args := []string{flagRoot, root, flagRegistry, testRegistryFile, testTruss009}
	args = append(args, paths...)
	return findingsCmd(context.Background(), stdout, stderr, args)
}

func TestFindingsPathsNormalizeRelativeAbsoluteAndSpaces(t *testing.T) {
	root := findingsPathRoot(t)
	var stdout, stderr bytes.Buffer
	code := runFindingsPaths(root, &stdout, &stderr, "pkg/file with space.go")
	require.Zero(t, code, stderr.String())
	require.Equal(t, "pkg/file with space.go:2 panic\n", stdout.String())

	stdout.Reset()
	stderr.Reset()
	absolute := filepath.Join(root, "pkg", "file with space.go")
	code = runFindingsPaths(root, &stdout, &stderr, absolute)
	require.Zero(t, code, stderr.String())
	require.Equal(t, "pkg/file with space.go:2 panic\n", stdout.String())

	stdout.Reset()
	stderr.Reset()
	code = runFindingsPaths(root, &stdout, &stderr, "pkg/clean.go")
	require.Zero(t, code, stderr.String())
	require.Empty(t, stdout.String(), "an existing path with no findings is a successful empty result")
	require.Contains(t, stderr.String(), "0 finding line(s)")
}

// TestFindingsRejectMissingAndOutsidePathsBeforeScanning verifies path errors
// are reported before workers inspect source; malformed source makes
// accidental worker startup fail this ordering check.
func TestFindingsRejectMissingAndOutsidePathsBeforeScanning(t *testing.T) {
	root := findingsPathRoot(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, "broken.go"), []byte("package broken {{{\n"), privateFileMode))

	var stdout, stderr bytes.Buffer
	code := runFindingsPaths(root, &stdout, &stderr, ".", "pkg/missing.go")
	require.Equal(t, 2, code)
	require.Empty(t, stdout.String())
	require.Contains(t, stderr.String(), "findings path \"pkg/missing.go\" does not exist under --root")
	require.NotContains(t, stderr.String(), "parse broken.go")

	stdout.Reset()
	stderr.Reset()
	outside := filepath.Join(t.TempDir(), "outside.go")
	require.NoError(t, os.WriteFile(outside, []byte("package outside\n"), privateFileMode))
	code = runFindingsPaths(root, &stdout, &stderr, ".", outside)
	require.Equal(t, 2, code)
	require.Empty(t, stdout.String())
	require.Contains(t, stderr.String(), outside)
	require.Contains(t, stderr.String(), "is outside --root")
	require.NotContains(t, stderr.String(), "parse broken.go")

	stdout.Reset()
	stderr.Reset()
	code = runFindingsPaths(root, &stdout, &stderr, ".", "")
	require.Equal(t, 2, code)
	require.Empty(t, stdout.String())
	require.Contains(t, stderr.String(), "findings path cannot be empty")
}
