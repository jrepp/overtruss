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
