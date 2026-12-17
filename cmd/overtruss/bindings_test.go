package main

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/jrepp/overtruss/go/reach"
	"github.com/jrepp/overtruss/go/scan"
	"github.com/jrepp/overtruss/go/typed"
	"github.com/jrepp/overtruss/internal/engine"
)

const repoRoot = "../.."

func loadRepoRegistry(t *testing.T) *engine.Registry {
	t.Helper()
	reg, err := engine.LoadRegistry(filepath.Join(repoRoot, registryDefault))
	require.NoError(t, err, "registry must exist and validate")
	return reg
}

// TestChecksAreKnownAndOwnedOnce verifies the repository registry binding:
// scan and typed trusses name known checks, with no duplicate ownership. A
// check the gate does not run would stay not_run forever; shared ownership
// would count one finding twice. The core does not know these controls exist.
func TestChecksAreKnownAndOwnedOnce(t *testing.T) {
	reg := loadRepoRegistry(t)
	owner := map[string]engine.Code{}
	for _, p := range reg.Trusses {
		if p.Planned != "" {
			continue
		}
		switch p.Control.Tool {
		case engine.ToolScan:
			require.Truef(t, scan.Known(p.Control.Check), "%s: %q is not a scan check (known: %v)", p.ID, p.Control.Check, scan.Checks())
		case engine.ToolGoAnalysis:
			require.Truef(t, reach.Known(p.Control.Check) || typed.Known(p.Control.Check), "%s: %q is not a typed check (known: %v)", p.ID, p.Control.Check, typed.Checks())
		case engine.ToolGolangciLint, engine.ToolReviewGate, engine.ToolCodeQL, engine.ToolCoverage, engine.ToolCommand, engine.ToolProducer:
			continue
		default:
			require.FailNowf(t, "unknown control tool", "%s: %q", p.ID, p.Control.Tool)
		}
		key := string(p.Control.Tool) + ":" + p.Control.Check
		require.Emptyf(t, owner[key], "%s and %s both run %s", p.ID, owner[key], key)
		owner[key] = p.ID
	}
}

// Whole-module scan and analysis counts must stay within the recorded allowances.
func TestRatchetsStayWithinAllowances(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("the go command is not on PATH")
	}
	reg := loadRepoRegistry(t)
	root, err := filepath.Abs(repoRoot)
	require.NoError(t, err)
	var ids []engine.Code
	for _, p := range reg.Trusses {
		if p.Mode == engine.ModeRatchet && (p.Control.Tool == engine.ToolScan || p.Control.Tool == engine.ToolGoAnalysis) {
			ids = append(ids, p.ID)
		}
	}
	require.NotEmpty(t, ids)
	b := newBindings(root, reg)
	tallies, err := b.wholeTallies(t.Context(), ids)
	require.NoError(t, err)
	for _, id := range ids {
		p := trussByID(reg, id)
		base, err := readBaseline(root, p.Baseline)
		require.NoErrorf(t, err, "%s", id)
		counts := tallies[id].counts
		assert.Emptyf(t, base.Grown(counts), "%s (%s): new occurrences beyond %s. %s", id, p.Title, p.Baseline, p.Rule)
	}
}

func TestFormerEmptyRatchetsAreBlocksWithoutBaselines(t *testing.T) {
	reg := loadRepoRegistry(t)
	want := []engine.Code{
		"go.architecture.package-file-limit",
		"go.architecture.typed-store-access",
		"go.architecture.package-cohesion",
		"go.architecture.type-size-limits",
		"go.architecture.file-size-limit",
		"go.architecture.no-reexports",
		"go.architecture.package-contracts",
		"go.context.roots-at-entrypoints",
		"go.errors.no-panic-control-flow",
		"go.concurrency.owned-goroutines",
		"go.lifecycle.exit-only-from-main",
		"go.determinism.injected-clock",
		"go.testing.cover-exported-api",
		"go.reachability.unreachable-code",
		"go.documentation.declaration-comments",
	}
	for _, id := range want {
		p := trussByID(reg, id)
		require.Equalf(t, engine.ModeBlock, p.Mode, "%s should reject new findings", id)
		require.Emptyf(t, p.Baseline, "%s should not have an empty baseline", id)
		require.NotEmptyf(t, p.WaiverRole, "%s should have an explicit waiver role", id)
	}
}

// Every truss says what to change to clear a finding: the line a reader
// of a finding list or a hold acts on.
func TestEveryTrussStatesItsFix(t *testing.T) {
	for _, p := range loadRepoRegistry(t).Trusses {
		require.NotEmptyf(t, p.Fix, "%s has no fix in %s", p.ID, registryDefault)
		require.Truef(t, strings.HasSuffix(p.Fix, "."), "%s: fix is a sentence: %q", p.ID, p.Fix)
	}
}
