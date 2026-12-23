package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/jrepp/overtruss/internal/engine"
)

func TestGeneratedRegistryIsStableAndMergeFriendly(t *testing.T) {
	first, err := generatedRegistryFor(true, false, false)
	require.NoError(t, err)
	second, err := generatedRegistryFor(true, false, false)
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

func TestInitOnACargoWorkspaceSeedsProducerRegistryAndMatchesCatalog(t *testing.T) {
	goldenRaw, err := os.ReadFile(filepath.Join(repoRoot, "rust/tests/goldens/catalog-v1.json"))
	require.NoError(t, err)
	var golden []rustCatalogSeed
	require.NoError(t, json.Unmarshal(goldenRaw, &golden))
	require.Equal(t, golden, rustProducerCatalogSeeds(), "seeded Rust catalog must match rust/tests/goldens/catalog-v1.json")

	t.Run("pure cargo workspace", func(t *testing.T) {
		cargoRoot := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(cargoRoot, cargoManifestFile), []byte("[workspace]\nresolver = \"3\"\n"), 0o644))
		var stdout, stderr bytes.Buffer
		require.Equal(t, 0, initCmd(&stdout, &stderr, []string{"--root", cargoRoot}), stderr.String())
		require.Contains(t, stdout.String(), "overtruss-rust")
		cargoRegRaw, readErr := os.ReadFile(filepath.Join(cargoRoot, filepath.FromSlash(registryDefault)))
		require.NoError(t, readErr)
		cargoReg, parseErr := engine.ParseRegistry(cargoRegRaw)
		require.NoError(t, parseErr)
		require.Len(t, cargoReg.Trusses, len(golden))
		for _, p := range cargoReg.Trusses {
			require.True(t, strings.HasPrefix(string(p.ID), "rust."), p.ID)
			require.Equal(t, engine.ModeObserve, p.Mode)
			require.Equal(t, engine.ToolProducer, p.Control.Tool)
			require.Equal(t, "overtruss-rust", p.Control.Check)
		}
	})

	t.Run("mixed go and cargo workspace", func(t *testing.T) {
		mixedRoot := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(mixedRoot, moduleManifestFile), []byte("module example.test/mixed\n\ngo 1.27.4\n"), 0o644))
		require.NoError(t, os.WriteFile(filepath.Join(mixedRoot, cargoManifestFile), []byte("[workspace]\nresolver = \"3\"\n"), 0o644))
		var stdout, stderr bytes.Buffer
		require.Equal(t, 0, initCmd(&stdout, &stderr, []string{"--root", mixedRoot}), stderr.String())
		mixedRaw, readErr := os.ReadFile(filepath.Join(mixedRoot, filepath.FromSlash(registryDefault)))
		require.NoError(t, readErr)
		mixedReg, parseErr := engine.ParseRegistry(mixedRaw)
		require.NoError(t, parseErr)
		require.Greater(t, len(mixedReg.Trusses), len(golden))
		codes := make([]string, len(mixedReg.Trusses))
		for i, p := range mixedReg.Trusses {
			codes[i] = string(p.ID)
		}
		require.True(t, sort.StringsAreSorted(codes))
	})
}

func TestInitOnASinglePackageCargoManifestPointsAtWorkspaceOrNativeChecker(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, cargoManifestFile), []byte("[package]\nname = \"solo\"\nversion = \"0.1.0\"\n"), 0o644))
	var stdout, stderr bytes.Buffer
	require.Equal(t, exitCommandError, initCmd(&stdout, &stderr, []string{"--root", root}))
	require.Empty(t, stdout.String())
	require.Contains(t, stderr.String(), "[workspace]")
	require.Contains(t, stderr.String(), "overtruss-rust")
	_, err := os.Stat(filepath.Join(root, filepath.FromSlash(registryDefault)))
	require.True(t, os.IsNotExist(err))
}

func TestInitWithoutAGoModuleOrCargoManifestStaysPlain(t *testing.T) {
	root := t.TempDir()
	var stdout, stderr bytes.Buffer
	require.Equal(t, exitCommandError, initCmd(&stdout, &stderr, []string{"--root", root}))
	require.Contains(t, stderr.String(), "init requires a Go module")
	require.NotContains(t, stderr.String(), "overtruss-rust")
}

func TestInitOnAPythonProjectSeedsProducerRegistryAndMatchesCatalog(t *testing.T) {
	goldenRaw, err := os.ReadFile(filepath.Join(repoRoot, "rust/python/tests/goldens/catalog-v1.json"))
	require.NoError(t, err)
	var golden []rustCatalogSeed
	require.NoError(t, json.Unmarshal(goldenRaw, &golden))
	require.Equal(t, golden, pythonProducerCatalogSeeds(), "seeded Python catalog must match rust/python/tests/goldens/catalog-v1.json")

	t.Run("pure python project", func(t *testing.T) {
		pyRoot := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(pyRoot, "pyproject.toml"), []byte("[project]\nname = \"demo\"\nversion = \"0.1.0\"\n"), 0o644))
		var stdout, stderr bytes.Buffer
		require.Equal(t, 0, initCmd(&stdout, &stderr, []string{"--root", pyRoot}), stderr.String())
		require.Contains(t, stdout.String(), "overtruss-python")
		raw, readErr := os.ReadFile(filepath.Join(pyRoot, filepath.FromSlash(registryDefault)))
		require.NoError(t, readErr)
		reg, parseErr := engine.ParseRegistry(raw)
		require.NoError(t, parseErr)
		require.Len(t, reg.Trusses, len(golden))
		for _, p := range reg.Trusses {
			require.True(t, strings.HasPrefix(string(p.ID), "python."), p.ID)
			require.Equal(t, engine.ModeObserve, p.Mode)
			require.Equal(t, engine.ToolProducer, p.Control.Tool)
			require.Equal(t, "overtruss-python", p.Control.Check)
		}
	})

	t.Run("mixed go cargo and python workspace", func(t *testing.T) {
		mixedRoot := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(mixedRoot, moduleManifestFile), []byte("module example.test/poly\n\ngo 1.27.4\n"), 0o644))
		require.NoError(t, os.WriteFile(filepath.Join(mixedRoot, cargoManifestFile), []byte("[workspace]\nresolver = \"3\"\n"), 0o644))
		require.NoError(t, os.WriteFile(filepath.Join(mixedRoot, "pyproject.toml"), []byte("[project]\nname = \"poly\"\nversion = \"0.1.0\"\n"), 0o644))
		var stdout, stderr bytes.Buffer
		require.Equal(t, 0, initCmd(&stdout, &stderr, []string{"--root", mixedRoot}), stderr.String())
		raw, readErr := os.ReadFile(filepath.Join(mixedRoot, filepath.FromSlash(registryDefault)))
		require.NoError(t, readErr)
		reg, parseErr := engine.ParseRegistry(raw)
		require.NoError(t, parseErr)
		require.Greater(t, len(reg.Trusses), len(golden)+len(rustProducerCatalogSeeds()))
		codes := make([]string, len(reg.Trusses))
		for i, p := range reg.Trusses {
			codes[i] = string(p.ID)
		}
		require.True(t, sort.StringsAreSorted(codes))
	})
}
