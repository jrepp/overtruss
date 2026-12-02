package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/afero"
	"github.com/stretchr/testify/require"

	"github.com/jrepp/overtruss/go/arch"
)

const testModule = "example.test/m"

func TestReadPlanParsesAndValidates(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "plan.json")

	plan := &arch.Plan{Schema: arch.SchemaPlan, Module: testModule}
	var buf bytes.Buffer
	require.NoError(t, plan.Write(&buf))
	require.NoError(t, os.WriteFile(path, buf.Bytes(), 0o600))

	got, err := readPlan(path)
	require.NoError(t, err)
	require.Equal(t, arch.SchemaPlan, got.Schema)
	require.Equal(t, "example.test/m", got.Module)

	require.NoError(t, os.WriteFile(path, []byte(`{"schema":"overtruss/other/v1"}`), 0o600))
	_, err = readPlan(path)
	require.Error(t, err)
	require.Contains(t, err.Error(), "want")
}

func TestApplyPlanMovesPackage(t *testing.T) {
	fs, root := moduleFixture(t)
	plan := &arch.Plan{
		Schema: arch.SchemaPlan,
		Module: testModule,
		Moves:  []arch.Move{{Kind: arch.KindMovePackage, From: "a", To: "b"}},
	}
	notes, err := applyPlan(fs, root, plan, false)
	require.NoError(t, err)
	require.Contains(t, notes, "moved a -> b")
	_, err = fs.Stat(filepath.Join(root, "b", "a.go"))
	require.NoError(t, err)
	_, err = fs.Stat(filepath.Join(root, "a"))
	require.Error(t, err)
}

func TestApplyPlanStopsOnReview(t *testing.T) {
	fs, root := moduleFixture(t)
	plan := &arch.Plan{
		Schema: arch.SchemaPlan,
		Module: testModule,
		Moves: []arch.Move{
			{Kind: arch.KindAddEdge, From: "a", To: "b", Review: ptr(true)},
		},
	}
	_, err := applyPlan(fs, root, plan, false)
	require.Error(t, err)
	require.Contains(t, err.Error(), "needs review")

	notes, err := applyPlan(fs, root, plan, true)
	require.NoError(t, err)
	require.Contains(t, strings.Join(notes, "\n"), "add-edge a -> b")
}

func TestApplyPlanIsIdempotent(t *testing.T) {
	fs, root := moduleFixture(t)
	plan := &arch.Plan{
		Schema: arch.SchemaPlan,
		Module: testModule,
		Moves:  []arch.Move{{Kind: arch.KindMovePackage, From: "a", To: "b"}},
	}
	_, err := applyPlan(fs, root, plan, false)
	require.NoError(t, err)
	_, err = applyPlan(fs, root, plan, false)
	require.NoError(t, err)
	_, err = fs.Stat(filepath.Join(root, "b", "a.go"))
	require.NoError(t, err)
	_, err = fs.Stat(filepath.Join(root, "a"))
	require.Error(t, err)
}

func TestApplyPlanRejectsMergeWithoutDestination(t *testing.T) {
	fs, root := moduleFixture(t)
	plan := &arch.Plan{
		Schema: arch.SchemaPlan,
		Module: testModule,
		Moves:  []arch.Move{{Kind: arch.KindMergePackage, From: "a", Review: ptr(true)}},
	}
	_, err := applyPlan(fs, root, plan, true)
	require.Error(t, err)
	require.Contains(t, err.Error(), "no destination")
}

func moduleFixture(t *testing.T) (afero.Fs, string) {
	t.Helper()
	fs := afero.NewMemMapFs()
	root := "/m"
	require.NoError(t, afero.WriteFile(fs, filepath.Join(root, "go.mod"), []byte("module example.test/m\n\ngo 1.24\n"), 0o644))
	require.NoError(t, fs.MkdirAll(filepath.Join(root, "a"), 0o755))
	require.NoError(t, afero.WriteFile(fs, filepath.Join(root, "a", "a.go"), []byte("package a\n\nconst Value = 1\n"), 0o644))
	return fs, root
}

func ptr(b bool) *bool { return &b }
