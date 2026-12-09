package main

import (
	"bytes"
	"os"
	"path/filepath"
	"sort"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/jrepp/overtruss/internal/engine"
)

func TestGeneratedRegistryIsStableAndMergeFriendly(t *testing.T) {
	first, err := generatedRegistry()
	require.NoError(t, err)
	second, err := generatedRegistry()
	require.NoError(t, err)
	require.Equal(t, first, second)

	reg, err := engine.ParseRegistry(first)
	require.NoError(t, err)
	require.NotEmpty(t, reg.Trusses)
	codes := make([]string, len(reg.Trusses))
	for i, truss := range reg.Trusses {
		codes[i] = string(truss.ID)
		require.True(t, sort.StringsAreSorted(truss.Aliases), truss.ID)
		require.True(t, sort.SliceIsSorted(truss.Points, func(i, j int) bool { return truss.Points[i] < truss.Points[j] }), truss.ID)
		require.True(t, sort.StringsAreSorted(truss.Control.Linters), truss.ID)
		require.True(t, sort.SliceIsSorted(truss.Control.Limits.Paths, func(i, j int) bool {
			return truss.Control.Limits.Paths[i].Path < truss.Control.Limits.Paths[j].Path
		}), truss.ID)
		if truss.Mode == engine.ModeReview {
			continue
		}
		require.Equal(t, engine.ModeObserve, truss.Mode, truss.ID)
		require.Empty(t, truss.Baseline, truss.ID)
		require.Empty(t, truss.Control.Include, truss.ID)
	}
	require.True(t, sort.StringsAreSorted(codes))
	require.Contains(t, string(first), "package_files: 20")
}

func TestInitWritesOnceAndLeavesProjectRegistryUntouched(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.test/app\n\ngo 1.27.4\n"), 0o644))
	var stdout, stderr bytes.Buffer
	require.Equal(t, 0, initCmd(&stdout, &stderr, []string{"--root", root}))
	registry := filepath.Join(root, filepath.FromSlash(registryDefault))
	data, err := os.ReadFile(registry)
	require.NoError(t, err)
	require.Contains(t, stdout.String(), "observe mode")

	stdout.Reset()
	require.Equal(t, exitCommandError, initCmd(&stdout, &stderr, []string{"--root", root}))
	unchanged, err := os.ReadFile(registry)
	require.NoError(t, err)
	require.Equal(t, data, unchanged)
	require.Contains(t, stderr.String(), "never overwrites project policy")
}

func TestInitOnACargoWorkspacePointsAtTheNativeChecker(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, cargoManifestFile), []byte("[workspace]\nresolver = \"2\"\n"), 0o644))
	var stdout, stderr bytes.Buffer
	require.Equal(t, exitCommandError, initCmd(&stdout, &stderr, []string{"--root", root}))
	require.Empty(t, stdout.String())
	require.Contains(t, stderr.String(), "init requires a Go module")
	require.Contains(t, stderr.String(), "this root has a Cargo.toml but no go.mod")
	require.Contains(t, stderr.String(), "overtruss-rust")
	require.Contains(t, stderr.String(), "[workspace.metadata.overtruss.architecture]")
	_, err := os.Stat(filepath.Join(root, filepath.FromSlash(registryDefault)))
	require.True(t, os.IsNotExist(err), "init must not create a registry for a Cargo workspace")
}

func TestInitWithoutAGoModuleOrCargoManifestStaysPlain(t *testing.T) {
	root := t.TempDir()
	var stdout, stderr bytes.Buffer
	require.Equal(t, exitCommandError, initCmd(&stdout, &stderr, []string{"--root", root}))
	require.Contains(t, stderr.String(), "init requires a Go module")
	require.NotContains(t, stderr.String(), "overtruss-rust")
}
