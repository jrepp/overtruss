package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/jrepp/overtruss/internal/engine"
	"github.com/jrepp/overtruss/internal/testgit"
)

// Flags after a code still record real measured debt, while conflicted inputs,
// untracked source and unstaged deletions refuse both baseline spellings.
func TestBaselineTrailingFlagsKeepInputGuards(t *testing.T) {
	testgit.RequireGit(t)
	testgit.Isolate(t, os.Environ())
	for _, command := range []string{"baseline", "freeze"} {
		t.Run(command, func(t *testing.T) {
			root := t.TempDir()
			writeCoverageFile(t, root, moduleManifestFile, "module example.test/baseline\n\ngo 1.27.3\n")
			registry := strings.Replace(guardRegistry, "check: package-files}", "check: package-files, limits: {package_files: 1}}", 1)
			writeCoverageFile(t, root, registryDefault, registry)
			baseline := "truss/baselines/go.t.case-009.txt"
			writeCoverageFile(t, root, baseline, "1 pkg\n")
			writeCoverageFile(t, root, "pkg/a.go", "package pkg\n")
			writeCoverageFile(t, root, "pkg/b.go", "package pkg\n")
			for _, args := range [][]string{{"init", "-q"}, {"add", "-A"}, {"commit", "-qm", "baseline fixture"}} {
				testgit.Run(t, os.Environ(), root, args...)
			}
			record := func() int {
				args := []string{testTruss009, flagRoot, root, "--grow-reason", "owner approved this fixture"}
				if command == "freeze" {
					return freezeCmdWithConfig(t.Context(), args, testProcessConfig())
				}
				return baselineCmdWithConfig(t.Context(), args, testProcessConfig())
			}
			require.Zero(t, record())
			path := filepath.Join(root, baseline)
			written, err := os.ReadFile(path)
			require.NoError(t, err)
			counts, err := engine.ParseBaseline(strings.NewReader(string(written)))
			require.NoError(t, err)
			require.Equal(t, engine.Baseline{"pkg": 2}, counts)
			require.Contains(t, string(written), "owner approved this fixture")

			conflicted := "<<<<<<< HEAD\n1 pkg\n=======\n2 pkg\n>>>>>>> main\n"
			writeCoverageFile(t, root, baseline, conflicted)
			require.Equal(t, exitCommandError, record())
			unchanged, err := os.ReadFile(path)
			require.NoError(t, err)
			require.Equal(t, conflicted, string(unchanged))

			writeCoverageFile(t, root, baseline, string(written))
			writeCoverageFile(t, root, "pkg/new.go", "package pkg\n")
			require.Equal(t, exitCommandError, record())
			require.NoError(t, os.Remove(filepath.Join(root, "pkg/new.go")))
			require.NoError(t, os.Remove(filepath.Join(root, "pkg/b.go")))
			require.Equal(t, exitCommandError, record())
			unchanged, err = os.ReadFile(path)
			require.NoError(t, err)
			require.Equal(t, written, unchanged)
		})
	}
}
