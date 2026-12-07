package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/jrepp/overtruss/internal/engine"
)

const guardRegistry = `schema: truss-registry/v1
trusses:
  - code: go.t.case-009
    family: t
    title: No god packages
    rule: A package has a bounded file count.
    fix: Split the package.
    mode: ratchet
    points: [ci]
    control: {tool: scan, check: package-files}
    baseline: truss/baselines/go.t.case-009.txt
    promote_when: the baseline is empty.
`

func TestConflictMarkerIsGitsSevenCharacterForm(t *testing.T) {
	for line, want := range map[string]string{
		"<<<<<<< HEAD": "<<<<<<<", "=======": "=======", ">>>>>>> main": ">>>>>>>", "||||||| base": "|||||||",
		"<<<<<<<<": "", "=== note": "", "2 a.go": "", "# ======= in a comment": "", "": "",
	} {
		require.Equal(t, want, conflictMarker(line), line)
	}
}

// A baseline left with conflict markers is refused with the file and line,
// before any truss runs, even at a point that would never read it.
func TestCheckRefusesAConflictedBaselineAtEveryPoint(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "truss", "baselines"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(root, registryDefault), []byte(guardRegistry), privateFileMode))
	baseline := filepath.Join(root, "truss", "baselines", "go.t.case-009.txt")
	require.NoError(t, os.WriteFile(baseline, []byte("# go.t.case-009\n<<<<<<< HEAD\n2 pkg\n=======\n3 pkg\n>>>>>>> main\n"), privateFileMode))
	reg, err := engine.LoadRegistry(filepath.Join(root, registryDefault))
	require.NoError(t, err)

	err = refuseConflicted(root, trussInputs(reg)...)
	require.EqualError(t, err, "truss/baselines/go.t.case-009.txt:2 holds a merge-conflict marker; resolve the conflict, then run overtruss again")

	require.Equal(t, exitCommandError, checkCmd(t.Context(), []string{flagRoot, root, "-point", "pre-commit"}))

	require.NoError(t, os.WriteFile(baseline, []byte("2 pkg\n"), privateFileMode))
	require.NoError(t, refuseConflicted(root, trussInputs(reg)...))
}

func TestResolveRegistryRefusesAConflictedRegistry(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "truss"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(root, registryDefault), []byte("schema: truss-registry/v1\n<<<<<<< HEAD\ntrusses: []\n"), privateFileMode))
	_, err := resolveRegistry("", func(rel string) string { return filepath.Join(root, rel) })
	require.EqualError(t, err, "truss/registry.yml:2 holds a merge-conflict marker; resolve the conflict, then run overtruss again")
}
