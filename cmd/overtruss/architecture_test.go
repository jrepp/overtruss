package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/jrepp/overtruss/go/arch"
)

func TestArchitectureInitWritesSnapshotAndSeedsTarget(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.test/m\n\ngo 1.24\n"), 0o600))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "cmd", "tool"), 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(root, "cmd", "tool", "main.go"), []byte("package main\n\nimport \"example.test/m/internal/core\"\n\nvar _ = core.Value\n"), 0o600))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "internal", "core"), 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(root, "internal", "core", "core.go"), []byte("package core\n\nconst Value = 1\n"), 0o600))

	var stdout, stderr bytes.Buffer
	require.Zerof(t, architectureInit(&stdout, &stderr, []string{flagRoot, root}), "%s", stderr.String())

	graphBytes, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(architectureGraph)))
	require.NoError(t, err)
	require.Contains(t, string(graphBytes), `"schema": "overtruss/go-import-graph/v1"`)
	require.Contains(t, string(graphBytes), `"directory": "cmd/tool"`)

	targetBytes, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(architectureTarget)))
	require.NoError(t, err)
	target, err := arch.Parse(targetBytes)
	require.NoError(t, err)
	require.Equal(t, "example.test/m", target.Module)
	require.Contains(t, target.Packages, "cmd/tool")
	require.Equal(t, []arch.Edge{{From: "cmd/tool", To: "internal/core"}}, target.Edges)
}

func TestArchitectureInitDoesNotOverwriteTarget(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.test/m\n\ngo 1.24\n"), 0o600))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "internal"), 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(root, "internal", "core.go"), []byte("package core\n"), 0o600))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "truss"), 0o750))
	targetPath := filepath.Join(root, filepath.FromSlash(architectureTarget))
	require.NoError(t, os.WriteFile(targetPath, []byte("edited target\n"), 0o600))

	var stdout, stderr bytes.Buffer
	require.Zerof(t, architectureInit(&stdout, &stderr, []string{flagRoot, root}), "%s", stderr.String())

	data, err := os.ReadFile(targetPath)
	require.NoError(t, err)
	require.Equal(t, "edited target\n", string(data))
	_, err = os.Stat(filepath.Join(root, filepath.FromSlash(architectureGraph)))
	require.NoError(t, err)
}

func TestArchitectureValidateSound(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, filepath.FromSlash(architectureDir)), 0o750))
	target := &arch.Target{
		Schema: arch.SchemaTarget,
		Module: "example.test/m",
		Layers: []string{"cmd", "internal"},
		Packages: map[string]arch.Package{
			"cmd/tool":      {Layer: "cmd"},
			"internal/core": {Layer: "internal"},
		},
		Edges: []arch.Edge{{From: "cmd/tool", To: "internal/core"}},
	}
	writeTarget(t, root, target)

	var stdout, stderr bytes.Buffer
	require.Zerof(t, architectureValidate(&stdout, &stderr, []string{flagRoot, root}), "%s", stderr.String())
	require.Contains(t, stdout.String(), "sound")
}

func TestArchitectureValidateReportsViolations(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, filepath.FromSlash(architectureDir)), 0o750))
	target := &arch.Target{
		Schema: arch.SchemaTarget,
		Module: "example.test/m",
		Packages: map[string]arch.Package{
			"a": {}, "b": {},
		},
		Edges: []arch.Edge{
			{From: "a", To: "b"},
			{From: "b", To: "a"},
			{From: "a", To: "missing"},
		},
	}
	writeTarget(t, root, target)

	var stdout, stderr bytes.Buffer
	require.Equal(t, 1, architectureValidate(&stdout, &stderr, []string{flagRoot, root}))
	require.Contains(t, stdout.String(), "import cycle: a, b")
	require.Contains(t, stdout.String(), `unknown package "missing"`)
}

func writeTarget(t *testing.T, root string, target *arch.Target) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(architectureTarget))
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o750))
	var buf bytes.Buffer
	require.NoError(t, target.Encode(&buf))
	require.NoError(t, os.WriteFile(path, buf.Bytes(), 0o600))
}

func TestArchitecturePlanWritesArtifactAndReport(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.test/m\n\ngo 1.24\n"), 0o600))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "a"), 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(root, "a", "a.go"), []byte("package a\n\nimport \"example.test/m/b\"\n\nvar _ = b.Value\n"), 0o600))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "b"), 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(root, "b", "b.go"), []byte("package b\n\nconst Value = 1\n"), 0o600))
	writeTarget(t, root, &arch.Target{
		Schema: arch.SchemaTarget,
		Module: "example.test/m",
		Packages: map[string]arch.Package{
			"a": {}, "b": {}, "d": {},
		},
		Edges: []arch.Edge{
			{From: "a", To: "b"},
			{From: "b", To: "d"},
		},
	})

	var stdout, stderr bytes.Buffer
	require.Zerof(t, architecturePlan(&stdout, &stderr, []string{flagRoot, root}), "%s", stderr.String())
	require.Contains(t, stdout.String(), "add-edge")
	require.Contains(t, stdout.String(), "create-package")

	planBytes, err := os.ReadFile(filepath.Join(root, ".overtruss", "architecture-plan.json"))
	require.NoError(t, err)
	require.Contains(t, string(planBytes), `"schema": "overtruss/architecture-plan/v1"`)
	require.Contains(t, string(planBytes), `"kind": "add-edge"`)
	require.Contains(t, string(planBytes), `"kind": "create-package"`)
}
