package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/afero"
	"github.com/stretchr/testify/require"

	"github.com/jrepp/overtruss/go/arch"
	"github.com/jrepp/overtruss/go/scan"
)

// fileMode is the permission for a written source file.
const fileMode = 0o644

func TestPlanMoveVerifyLoop(t *testing.T) {
	root := t.TempDir()
	writeModuleFile(t, root, "go.mod", "module example.test/m\n\ngo 1.24\n")
	writeModuleFile(t, root, "a/a.go", "package a\n\nimport \"example.test/m/x\"\n\nvar _ = x.Value\n")
	writeModuleFile(t, root, "x/x.go", "package x\n\nconst Value = 1\n")

	cache := filepath.Join(root, ".scan-cache")

	before := scanGraph(t, root, cache)
	target := arch.FromGraph(before)
	require.Empty(t, arch.PlanGraph(before, target).Moves)

	target.Packages["b"] = arch.Package{}
	delete(target.Packages, "a")
	target.Edges = []arch.Edge{{From: "b", To: "x"}}
	target.Moves = []arch.Relocation{{From: "a", To: "b"}}
	require.Empty(t, target.Validate())

	plan := arch.PlanGraph(before, target)
	require.Equal(t, []arch.Move{{Kind: arch.KindMovePackage, From: "a", To: "b"}}, plan.Moves)

	fsys := afero.NewOsFs()
	notes, err := applyPlan(fsys, root, plan, false)
	require.NoError(t, err)
	require.Contains(t, strings.Join(notes, "\n"), "moved a -> b")

	after := scanGraph(t, root, cache)
	require.Empty(t, arch.PlanGraph(after, target).Moves)
	_, err = os.Stat(filepath.Join(root, "b", "a.go"))
	require.NoError(t, err)

	_, err = applyPlan(fsys, root, plan, false)
	require.NoError(t, err)
}

func TestAnalyzeCommandReportsCrossings(t *testing.T) {
	root := t.TempDir()
	writeModuleFile(t, root, "go.mod", "module example.test/m\n\ngo 1.24\n")
	writeModuleFile(t, root, "a/a.go", "package a\nfunc Value() int { return helper() }\n")
	writeModuleFile(t, root, "a/helper.go", "package a\nfunc helper() int { return 1 }\n")
	cmd := exec.Command("go", "run", ".", "--root", root, "--analyze", "a/a.go")
	output, err := cmd.CombinedOutput()
	require.NoError(t, err, "%s", output)
	require.Contains(t, string(output), "declared outside the family, used by it")
	require.Contains(t, string(output), "helper")
}

func scanGraph(t *testing.T, root, cache string) scan.DependencyGraph {
	t.Helper()
	tree, err := scan.Scan(root, cache)
	require.NoError(t, err)
	return tree.DependencyGraph()
}

func writeModuleFile(t *testing.T, root, rel, content string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(rel))
	require.NoError(t, os.MkdirAll(filepath.Dir(path), dirMode))
	require.NoError(t, os.WriteFile(path, []byte(content), fileMode))
}
