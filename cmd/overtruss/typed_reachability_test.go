package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/jrepp/overtruss/go/reach"
	"github.com/jrepp/overtruss/go/typed"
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

func TestTypedAndReachShareSinglePackageLoad(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, moduleManifestFile), []byte("module example.test/sharedload\n\ngo 1.27.0\n"), privateFileMode))
	require.NoError(t, os.WriteFile(filepath.Join(root, "main.go"), []byte("package main\n\nimport \"time\"\n\nfunc main() {\n\t_ = time.Now()\n}\n\nfunc dead() {}\n"), privateFileMode))

	reg := loadRepoRegistry(t)
	b := newBindings(root, reg)
	var described []*typed.Package
	b.describe = func(pkgs []*typed.Package) { described = pkgs }
	codes := []engine.Code{
		"go.determinism.injected-clock",
		"go.reachability.unreachable-code",
	}
	outcomes, err := workerRunner(b)(t.Context(), engine.WorkerSpec{
		Kind:    engine.WorkerAnalysis,
		Run:     engine.KindAudit,
		Trusses: codes,
	}, engine.Scope{Whole: true})
	require.NoError(t, err)
	require.Equal(t, 1, b.reach.loadCalls)
	require.Len(t, described, 1)
	require.Len(t, outcomes, 2)
	require.Equal(t, 1, outcomes[0].ExistingCount)
	require.Equal(t, 1, outcomes[1].ExistingCount)

	directPkgs, err := typed.Load(t.Context(), root, []string{wholeModulePattern})
	require.NoError(t, err)
	directFindings, err := typed.Run(directPkgs, typed.Checks())
	require.NoError(t, err)
	sharedFindings, err := typed.Run(described, typed.Checks())
	require.NoError(t, err)
	require.Equal(t, directFindings, sharedFindings)
}

func TestVerdictSurfacesReachLoaderCauseWithoutCodeFixRemediation(t *testing.T) {
	const (
		reachCode    engine.Code = "go.reachability.unreachable-code"
		exportedCode engine.Code = "go.testing.cover-exported-api"
		errcheckCode engine.Code = "go.errors.check-returned-errors"
	)
	reg := loadRepoRegistry(t)
	subset := &engine.Registry{
		Schema: reg.Schema,
		Digest: "test-digest",
		Trusses: []engine.Truss{
			*trussByID(reg, errcheckCode),
			*trussByID(reg, reachCode),
			*trussByID(reg, exportedCode),
		},
	}

	emptyBin := t.TempDir()
	b := newBindingsContext(t.Context(), repoRoot, subset, []string{"PATH=" + emptyBin})
	outcomes, err := workerRunner(b)(t.Context(), engine.WorkerSpec{
		Kind:    engine.WorkerAnalysis,
		Run:     engine.KindEnforce,
		Trusses: []engine.Code{reachCode, exportedCode},
	}, engine.Scope{Packages: []string{"./go/testdata/acceptance/go.errors.check-returned-errors/bad"}})
	require.NoError(t, err)
	require.Len(t, outcomes, 2)
	for _, out := range outcomes {
		require.Equal(t, engine.StatusNotRun, out.Status)
		require.Contains(t, out.Detail, "trussreach:")
	}

	res := &engine.Result{
		Schema:         engine.ResultSchema,
		RegistryDigest: subset.Digest,
		Point:          engine.PointCI,
		Kind:           engine.KindEnforce,
		Outcomes: append([]engine.TrussOutcome{
			{TrussCode: errcheckCode, Status: engine.StatusViolation, NewCount: 1},
		}, outcomes...),
	}
	verdict := engine.Evaluate(subset, res)
	require.Equal(t, engine.DecisionHold, verdict.Decision)

	var rendered bytes.Buffer
	writeVerdict(&rendered, subset, engine.PointCI, "", res, verdict)
	output := rendered.String()
	require.Contains(t, output, "check did not run; enforced points fail closed")
	require.Contains(t, output, "→ cause: trussreach:")
	require.Contains(t, output, "→ fix: Handle the returned error", "real violations still show their code remediation")
	require.NotContains(t, output, "Delete unreachable product code", "not_run must not suggest deleting code")
	require.NotContains(t, output, "Write a test that calls the function", "not_run must not suggest writing tests")
}
