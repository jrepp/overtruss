package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/jrepp/overtruss/internal/engine"
)

func TestTypedTalliesSharesCheckFindingsAcrossTrusses(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, moduleManifestFile), []byte("module example.test/typed\n\ngo 1.27.0\n"), privateFileMode))
	source := "package typed\n\nimport \"time\"\n\nfunc now() time.Time { return time.Now() }\n"
	require.NoError(t, os.WriteFile(filepath.Join(root, "clock.go"), []byte(source), privateFileMode))

	truss := func(id engine.Code) engine.Truss {
		return engine.Truss{ID: id, Family: "t", Title: string(id), Rule: "read no wall clock", Mode: engine.ModeObserve,
			Points: []engine.Point{engine.PointCI}, Control: engine.Control{Tool: engine.ToolGoAnalysis, Check: "wall-clock"},
			PromoteWhen: "wall-clock reads are removed"}
	}
	reg := &engine.Registry{Schema: engine.RegistrySchema, Trusses: []engine.Truss{truss(testTruss001), truss(testTruss002)}}
	require.NoError(t, reg.ValidateErr(), "the registry accepts trusses that share a typed check")

	b := bindings{root: root, reg: reg}
	tallies, err := b.typedTallies(context.Background(), []engine.Code{testTruss001, testTruss002}, []string{"."})
	require.NoError(t, err)
	require.Equal(t, map[string]int{"clock.go": 1}, tallies[testTruss001].counts)
	require.Equal(t, map[string]int{"clock.go": 1}, tallies[testTruss002].counts)
}
