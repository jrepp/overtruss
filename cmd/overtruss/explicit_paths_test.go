package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/jrepp/overtruss/internal/engine"
)

func TestAuditResolvesAbsolutePathAndRejectsMixedMissingPathBeforeWorkers(t *testing.T) {
	root := findingsPathRoot(t)
	file := filepath.Join(root, "pkg", "file with space.go")

	var stdout, stderr bytes.Buffer
	code := auditCmd(t.Context(), &stdout, &stderr, []string{flagRoot, root, flagRegistry, testRegistryFile, flagOut, "audit.json", file})
	require.Zero(t, code, stderr.String())
	data, err := os.ReadFile(filepath.Join(root, "audit.json"))
	require.NoError(t, err)
	var result engine.Result
	require.NoError(t, json.Unmarshal(data, &result))
	require.Equal(t, []string{"pkg/file with space.go"}, result.Scope.Files)
	require.Equal(t, []string{"./pkg"}, result.Scope.Packages)

	require.NoError(t, os.WriteFile(filepath.Join(root, "broken.go"), []byte("package broken {{{\n"), privateFileMode))
	stdout.Reset()
	stderr.Reset()
	code = auditCmd(t.Context(), &stdout, &stderr, []string{flagRoot, root, flagRegistry, testRegistryFile, ".", "pkg/missing.go"})
	require.Equal(t, 2, code)
	require.Empty(t, stdout.String())
	require.Contains(t, stderr.String(), `scope path "pkg/missing.go" does not exist`)
	require.NotContains(t, stderr.String(), "parse broken.go")
}
