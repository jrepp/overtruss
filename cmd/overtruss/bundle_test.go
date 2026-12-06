package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	"github.com/jrepp/overtruss/go/typed"
	"github.com/jrepp/overtruss/internal/engine"
	"github.com/jrepp/overtruss/internal/trussmap"
)

// TestMapWritesTheSharedBundle checks the overtruss/map/v1 artifact through
// the CLI: an unrecorded import edge reports at a site that names a unit, and
// the catalog describes its truss.
func TestMapWritesTheSharedBundle(t *testing.T) {
	root := t.TempDir()
	const (
		edgeID     = "go.architecture.declared-import-edges"
		bundlePath = "bundle.json"
		childUnit  = "child"
		childFile  = "child/child.go"
	)
	reg := builtinRegistry(t)
	edge := *trussByID(reg, edgeID)
	edge.Baseline = "imports.txt"
	reg.Trusses = []engine.Truss{edge}
	registry, err := yaml.Marshal(reg)
	require.NoError(t, err)
	for _, file := range []struct{ name, content string }{
		{testRegistryFile, string(registry)}, {moduleManifestFile, "module example.test/bundle\n\ngo 1.24\n"},
		{"lib.go", "package lib\nimport _ \"example.test/bundle/child\"\n"}, {childFile, "package child\n"},
		{edge.Baseline, ""},
	} {
		dest := filepath.Join(root, file.name)
		require.NoError(t, os.MkdirAll(filepath.Dir(dest), privateDirMode))
		require.NoError(t, os.WriteFile(dest, []byte(file.content), privateFileMode))
	}
	var stdout, stderr bytes.Buffer
	args := []string{flagRoot, root, flagRegistry, testRegistryFile, flagOut, "map.html", "--data", bundlePath}
	require.Zerof(t, mapCmdWithConfig(t.Context(), &stdout, &stderr, args, testProcessConfig()), "%s", stderr.String())
	data, err := os.ReadFile(filepath.Join(root, bundlePath))
	require.NoError(t, err)
	var bundle trussmap.Bundle
	require.NoError(t, json.Unmarshal(data, &bundle))

	require.Equal(t, trussmap.Schema, bundle.Schema)
	require.Equal(t, goLanguage, bundle.Language)
	require.Equal(t, "example.test/bundle", bundle.Project)
	require.Equal(t, goVocabulary(), bundle.Vocabulary)
	require.Equal(t, []trussmap.Unit{
		{ID: moduleRootDir, Group: moduleRootDir, DependsOn: []string{childUnit}, Files: []trussmap.File{}},
		{ID: childUnit, Group: childUnit, DependsOn: []string{}, Files: []trussmap.File{}},
	}, bundle.Units)
	require.Len(t, bundle.Catalog, 1)
	require.Equal(t, engine.Code(edgeID), bundle.Catalog[0].Code)
	require.Equal(t, "scan import-edges", bundle.Catalog[0].Control)
	require.Equal(t, edge.Baseline, bundle.Catalog[0].Allowance.Path)
	require.Len(t, bundle.Result.Outcomes, 1)
	require.Equal(t, engine.StatusViolation, bundle.Result.Outcomes[0].Status)
	require.Equal(t, moduleRootDir, bundle.Result.Outcomes[0].Sites[0].Label)
	require.Len(t, bundle.Occurrences, 1)
	require.Equal(t, engine.Code(edgeID), bundle.Occurrences[0].TrussCode)
}

// TestBundleUnitPlacesFilesInTheRepository checks that a unit's files and
// their sibling references are repository-relative, with coverage attached.
func TestBundleUnitPlacesFilesInTheRepository(t *testing.T) {
	const (
		dir     = "internal/engine"
		percent = 80
	)
	page := mapPage{
		PackageCoverage: map[string]int{dir: percent},
		Structure: map[string]typed.PackageStructure{
			dir:           {Files: []typed.FileStructure{{Name: "gate.go", Lines: 9, Uses: []string{"plan.go"}}}, Components: []string{"gate.go"}},
			moduleRootDir: {Files: []typed.FileStructure{{Name: "main.go", Lines: 4}}},
		},
	}
	covered := percent
	require.Equal(t, trussmap.Unit{
		ID: dir, Group: "internal", DependsOn: []string{}, Coverage: &covered, Components: []string{"gate.go"},
		Files: []trussmap.File{{Path: "internal/engine/gate.go", Lines: 9, Uses: []string{"internal/engine/plan.go"}}},
	}, page.bundleUnit(dir, nil))
	require.Equal(t, []trussmap.File{{Path: "main.go", Lines: 4}}, page.bundleUnit(moduleRootDir, nil).Files)
}
