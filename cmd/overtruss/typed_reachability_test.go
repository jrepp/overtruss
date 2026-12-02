package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/jrepp/overtruss/go/reach"
	"github.com/jrepp/overtruss/internal/engine"
)

func TestTypedWorkerMeasuresModuleWithoutReachabilityRoots(t *testing.T) {
	const (
		clockCode engine.Code = "go.determinism.injected-clock"
		reachCode engine.Code = "go.reachability.unreachable-code"
	)
	reg := loadRepoRegistry(t)
	scope := engine.Scope{Whole: true}
	for _, tc := range []struct {
		fixture string
		count   int
		status  engine.OutcomeStatus
	}{
		{"bad", 1, engine.StatusViolation},
		{"good", 0, engine.StatusPass},
	} {
		t.Run(tc.fixture, func(t *testing.T) {
			root := t.TempDir()
			require.NoError(t, os.WriteFile(filepath.Join(root, moduleManifestFile), []byte("module example.test/clock\n\ngo 1.27.0\n"), privateFileMode))
			fixture := filepath.Join(repoRoot, "go/testdata/acceptance", string(clockCode), "regressions/no-reachability-roots", tc.fixture)
			source, err := os.ReadFile(filepath.Join(fixture, "clock.go"))
			require.NoError(t, err)
			require.NoError(t, os.WriteFile(filepath.Join(root, "clock.go"), source, privateFileMode))
			b := newBindings(root, reg)
			run := workerRunner(b)
			codes := []engine.Code{clockCode, reachCode}

			audit, err := run(t.Context(), engine.WorkerSpec{Kind: engine.WorkerAnalysis, Run: engine.KindAudit, Trusses: codes}, scope)
			require.NoError(t, err)
			require.Len(t, audit, 2)
			require.Equal(t, tc.status, audit[0].Status)
			require.Equal(t, tc.count, audit[0].ExistingCount)
			require.Equal(t, engine.StatusNotRun, audit[1].Status)
			require.Contains(t, audit[1].Detail, reach.ErrNoProgram.Error())

			check, err := run(t.Context(), engine.WorkerSpec{Kind: engine.WorkerAnalysis, Run: engine.KindEnforce, Trusses: codes}, scope)
			require.NoError(t, err)
			require.Len(t, check, 2)
			require.Equal(t, tc.status, check[0].Status)
			require.Equal(t, tc.count, check[0].NewCount)
			require.Equal(t, engine.StatusNotRun, check[1].Status)
			require.Equal(t, engine.DecisionHold, decide(reg, engine.PointCI, engine.KindEnforce, check[1]).Decision)

			tallies, err := b.wholeTallies(t.Context(), codes[:1])
			require.NoError(t, err)
			require.Equal(t, tc.count, tallies[clockCode].total())
			_, err = b.wholeTallies(t.Context(), codes)
			require.ErrorIs(t, err, reach.ErrNoProgram)
		})
	}
}
