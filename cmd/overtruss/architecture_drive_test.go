package main

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/jrepp/overtruss/go/arch"
	"github.com/jrepp/overtruss/internal/engine"
)

func TestTargetEdgeAllowlist(t *testing.T) {
	root := t.TempDir()
	base, err := targetEdgeAllowlist(root)
	require.NoError(t, err)
	require.Nil(t, base)

	writeTarget(t, root, &arch.Target{
		Schema:   arch.SchemaTarget,
		Module:   "example.test/m",
		Packages: map[string]arch.Package{"a": {}, "b": {}},
		Edges:    []arch.Edge{{From: "a", To: "b"}},
	})
	base, err = targetEdgeAllowlist(root)
	require.NoError(t, err)
	require.Equal(t, engine.Baseline{"a -> b": 1}, base)
}

func TestJudgeUsesTargetAsImportAllowlist(t *testing.T) {
	root := t.TempDir()
	reg := &engine.Registry{Trusses: []engine.Truss{{
		ID:       testTruss002,
		Mode:     engine.ModeRatchet,
		Baseline: "truss/baselines/go.t.case-002.txt",
		Control:  engine.Control{Tool: engine.ToolScan, Check: "import-edges"},
	}}}
	b := newBindings(root, reg)

	// A target with no edges declares every current edge undeclared.
	writeTarget(t, root, &arch.Target{
		Schema:   arch.SchemaTarget,
		Module:   "example.test/m",
		Packages: map[string]arch.Package{"a": {}, "b": {}},
	})
	out := b.judge(engine.KindEnforce, testTruss002, tally{counts: map[string]int{"a -> b": 1}})
	require.Equal(t, 1, out.NewCount)
	require.Equal(t, engine.StatusViolation, out.Status)

	// A target that declares the edge converges to zero drift.
	writeTarget(t, root, &arch.Target{
		Schema:   arch.SchemaTarget,
		Module:   "example.test/m",
		Packages: map[string]arch.Package{"a": {}, "b": {}},
		Edges:    []arch.Edge{{From: "a", To: "b"}},
	})
	out = b.judge(engine.KindEnforce, testTruss002, tally{counts: map[string]int{"a -> b": 1}})
	require.Zero(t, out.NewCount)
	require.Equal(t, engine.StatusPass, out.Status)
}
