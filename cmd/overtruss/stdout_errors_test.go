package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

type refusingWriter struct{ err error }

func (w refusingWriter) Write([]byte) (int, error) { return 0, w.err }

type shortWriter struct{}

func (shortWriter) Write(p []byte) (int, error) { return len(p) - 1, nil }

func TestManualReportsStdoutWriteFailure(t *testing.T) {
	var stderr bytes.Buffer
	code := manualCmd(refusingWriter{err: errors.New("closed pipe")}, &stderr, nil)
	require.Equal(t, 2, code)
	require.Contains(t, stderr.String(), "write manual to stdout: closed pipe")

	stderr.Reset()
	code = manualCmd(shortWriter{}, &stderr, nil)
	require.Equal(t, 2, code)
	require.Contains(t, stderr.String(), "write manual to stdout: short write")
}

func TestFindingsReportsStdoutFailureButAllowsEmptyList(t *testing.T) {
	root := t.TempDir()
	registry := `schema: truss-registry/v1
trusses:
  - code: go.t.case-009
    family: t
    title: Bounded package size
    rule: A package has a bounded file count.
    fix: Split the package.
    mode: observe
    points: [ci]
    control: {tool: scan, check: package-files}
    promote_when: package is within the file-count limit.
`
	require.NoError(t, os.WriteFile(filepath.Join(root, testRegistryFile), []byte(registry), privateFileMode))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "pkg"), 0o700))
	for i := range 21 {
		path := filepath.Join(root, "pkg", fmt.Sprintf("file_%02d.go", i))
		require.NoError(t, os.WriteFile(path, []byte("package pkg\n"), privateFileMode))
	}

	var stderr bytes.Buffer
	code := findingsCmd(context.Background(), refusingWriter{err: errors.New("closed pipe")}, &stderr,
		[]string{flagRoot, root, flagRegistry, testRegistryFile, testTruss009})
	require.Equal(t, 2, code)
	require.Contains(t, stderr.String(), "write findings to stdout: closed pipe")
	require.NotContains(t, stderr.String(), "finding line(s)")

	stderr.Reset()
	code = findingsCmd(context.Background(), refusingWriter{err: errors.New("closed pipe")}, &stderr,
		[]string{flagRoot, t.TempDir(), testSuppressions})
	require.Zero(t, code, "an empty findings list writes no stdout and is a successful result")
	require.Contains(t, stderr.String(), "0 finding line(s)")
}
