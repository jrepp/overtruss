package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	"github.com/jrepp/overtruss/internal/engine"
	"github.com/jrepp/overtruss/internal/testgit"
	"github.com/jrepp/overtruss/internal/trussmap"
)

const (
	mapRunsFlag    = "--runs"
	mapCompareFlag = "--compare"
	mapFamilyFlag  = "--family"
	mapBundleFlag  = "--bundle"
	mapPageFile    = ".overtruss/map.html"
	rustSample     = "../../truss/schema/testdata/map-v1.rust.json"
)

// mapRepo writes a two-package module with one family of two trusses and
// commits it, so each map run has a head and a commit date.
func mapRepo(t *testing.T, module string) string {
	t.Helper()
	testgit.RequireGit(t)
	testgit.Isolate(t, os.Environ())
	root := t.TempDir()
	reg := builtinRegistry(t)
	reg.Trusses = []engine.Truss{*trussByID(reg, "go.types.named-identifiers"), *trussByID(reg, "go.architecture.declared-import-edges")}
	reg.Trusses[1].Baseline = "imports.txt"
	registry, err := yaml.Marshal(reg)
	require.NoError(t, err)
	for name, content := range map[string]string{
		testRegistryFile: string(registry), moduleManifestFile: "module " + module + "\n\ngo 1.24\n",
		"lib.go": "package lib\nimport _ \"" + module + "/child\"\n", "child/child.go": "package child\n",
		"imports.txt": "", ".gitignore": ".overtruss/\n",
	} {
		dest := filepath.Join(root, name)
		require.NoError(t, os.MkdirAll(filepath.Dir(dest), privateDirMode))
		require.NoError(t, os.WriteFile(dest, []byte(content), privateFileMode))
	}
	commit(t, root, "first")
	return root
}

func commit(t *testing.T, root, message string) {
	t.Helper()
	testgit.Run(t, os.Environ(), root, "init", "-q")
	testgit.Run(t, os.Environ(), root, "add", "-A")
	testgit.Run(t, os.Environ(), root, "commit", "-q", "--allow-empty", "-m", message)
}

func runMap(t *testing.T, root string, args ...string) (trussmap.Bundle, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	args = append([]string{flagRoot, root, flagRegistry, testRegistryFile, flagOut, mapPageFile, "--generate-coverage=false"}, args...)
	code := mapCmdWithConfig(t.Context(), &stdout, &stderr, args, testProcessConfig())
	require.LessOrEqualf(t, code, 1, "%s", stderr.String())
	return pageBundle(t, filepath.Join(root, mapPageFile)), stdout.String()
}

// TestMapKeepsEachRunAndOverlaysThePrevious maps a repository at two commits:
// each run is kept by commit with its profile, and the second lays the first
// over itself without being asked.
func TestMapKeepsEachRunAndOverlaysThePrevious(t *testing.T) {
	root := mapRepo(t, "example.test/runs")
	first, _ := runMap(t, root)
	require.Empty(t, first.Overlays)
	require.NotEmpty(t, first.Run.Committed)

	commit(t, root, "second")
	second, stdout := runMap(t, root)
	runs := trussmap.RunsIn(filepath.Join(root, filepath.FromSlash(trussmap.RunsDir)))
	require.Len(t, runs, 2)
	for _, r := range runs {
		require.FileExists(t, filepath.Join(r.Dir, trussmap.RunPage))
		require.Equal(t, "example.test/runs", r.Profile.Project)
		require.Equal(t, goLanguage, r.Profile.Language)
	}
	require.Len(t, second.Overlays, 1)
	require.Contains(t, second.Overlays[0].Label, "previous: runs (go) "+first.Result.HeadCommit[:7])
	require.Contains(t, stdout, "compared with previous")

	again, _ := runMap(t, root)
	require.Len(t, trussmap.RunsIn(filepath.Join(root, filepath.FromSlash(trussmap.RunsDir))), 2, "a run at one commit replaces itself")
	require.Equal(t, first.Result.HeadCommit, again.Overlays[0].Profile.Head)

	_, _ = runMap(t, root, mapRunsFlag, "")
	require.Len(t, trussmap.RunsIn(filepath.Join(root, filepath.FromSlash(trussmap.RunsDir))), 2, "--runs '' keeps nothing")
}

// TestMapComparesAnotherRepository lays another repository's latest run over
// this one by naming the repository.
func TestMapComparesAnotherRepository(t *testing.T) {
	other := mapRepo(t, "example.test/other")
	_, _ = runMap(t, other)
	root := mapRepo(t, "example.test/mine")
	bundle, _ := runMap(t, root, mapCompareFlag, other)
	require.Len(t, bundle.Overlays, 1)
	require.Equal(t, "example.test/other", bundle.Overlays[0].Profile.Project)

	var stdout, stderr bytes.Buffer
	code := mapCmdWithConfig(t.Context(), &stdout, &stderr, []string{flagRoot, root, flagRegistry, testRegistryFile, mapCompareFlag, t.TempDir()}, testProcessConfig())
	require.Equal(t, exitCommandError, code)
}

// TestMapFamilyAuditsOneFamily runs only one family's checks and names the
// family on the run.
func TestMapFamilyAuditsOneFamily(t *testing.T) {
	root := mapRepo(t, "example.test/family")
	bundle, _ := runMap(t, root, mapFamilyFlag, "ARCHITECTURE")
	require.Equal(t, "architecture", bundle.Run.Family)
	require.Len(t, bundle.Catalog, 1)
	require.Len(t, bundle.Result.Outcomes, 1)
	runs := trussmap.RunsIn(filepath.Join(root, filepath.FromSlash(trussmap.RunsDir)))
	require.Len(t, runs, 1)
	require.Contains(t, filepath.Base(runs[0].Dir), "-architecture")

	var stdout, stderr bytes.Buffer
	code := mapCmdWithConfig(t.Context(), &stdout, &stderr, []string{flagRoot, root, flagRegistry, testRegistryFile, mapFamilyFlag, "naming"}, testProcessConfig())
	require.Equal(t, exitCommandError, code)
}

// TestMapRendersAnotherLanguagesBundle maps the Rust sample bundle with no Go
// module present: the core records and renders it unchanged.
func TestMapRendersAnotherLanguagesBundle(t *testing.T) {
	root := t.TempDir()
	sample, err := filepath.Abs(rustSample)
	require.NoError(t, err)
	var stdout, stderr bytes.Buffer
	args := []string{flagRoot, root, flagOut, mapPageFile, mapBundleFlag, sample, mapFamilyFlag, "architecture", "--data", "rust.json"}
	require.Zerof(t, mapCmdWithConfig(t.Context(), &stdout, &stderr, args, testProcessConfig()), "%s", stderr.String())
	bundle := pageBundle(t, filepath.Join(root, mapPageFile))
	require.Equal(t, trussmap.Language("rust"), bundle.Language)
	require.Equal(t, "architecture", bundle.Run.Family)
	for _, truss := range bundle.Catalog {
		require.Equal(t, "architecture", truss.Family)
	}
	raw, err := os.ReadFile(filepath.Join(root, "rust.json"))
	require.NoError(t, err)
	var data trussmap.Bundle
	require.NoError(t, json.Unmarshal(raw, &data))
	require.Equal(t, bundle.Catalog, data.Catalog)
	run, err := trussmap.ReadRun(filepath.Join(root, filepath.FromSlash(trussmap.RunsDir), "unversioned-architecture"))
	require.NoError(t, err)
	require.Equal(t, trussmap.Language("rust"), run.Profile.Language)
}
