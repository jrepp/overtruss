package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	"github.com/jrepp/overtruss/internal/engine"
	"github.com/jrepp/overtruss/internal/testgit"
)

const (
	allowanceBaselinePath = "truss/baselines/allowances.txt"
	allowanceTrussCode    = "go.test.allowance"
)

type allowanceTrussSpec struct {
	code     engine.Code
	mode     engine.Mode
	points   []engine.Point
	include  []string
	baseline string
	rule     string
}

func TestAllowancesReviewsEffectiveImportTargetAcrossRevisions(t *testing.T) {
	repo := allowanceTestRepo(t)
	registry := bytes.ReplaceAll(allowanceRegistry(allowanceTrussSpec{
		code: allowanceTrussCode, mode: engine.ModeRatchet, baseline: allowanceBaselinePath,
	}), []byte("package-files"), []byte("import-edges"))
	base := commitAllowanceTree(t, repo, registry, map[string]string{allowanceBaselinePath: "1 app -> core\n"}, nil)
	target := "schema: overtruss/architecture-target/v2\nmodule: example.test/m\npackages:\n  app:\n    imports:\n      - core\n  core: {}\n  ui: {}\n"
	adopt := commitAllowanceTree(t, repo, registry, map[string]string{architectureTarget: target}, nil)
	report, err := compareAllowances(t.Context(), repo, base, adopt)
	require.NoError(t, err)
	require.Empty(t, report.RatchetGrowth)
	require.Empty(t, report.RatchetReductions)

	changed := strings.Replace(target, "      - core", "      - ui", 1)
	head := commitAllowanceTree(t, repo, registry, map[string]string{architectureTarget: changed}, nil)
	report, err = compareAllowances(t.Context(), repo, adopt, head)
	require.NoError(t, err)
	require.Len(t, report.RatchetGrowth, 1)
	require.Equal(t, architectureTarget, report.RatchetGrowth[0].CandidateBaseline)
	require.Equal(t, []baselineCount{{Key: "app -> ui", Count: 1}}, report.RatchetGrowth[0].Added)
	require.Equal(t, []baselineCount{{Key: "app -> core", Count: 1}}, report.RatchetReductions[0].Removed)

	bad := commitAllowanceTree(t, repo, registry, map[string]string{architectureTarget: "invalid target"}, nil)
	_, err = compareAllowances(t.Context(), repo, head, bad)
	require.ErrorContains(t, err, architectureTarget)
}

func TestAllowancesReportsQuotedKeyChangesAndReductions(t *testing.T) {
	repo := allowanceTestRepo(t)
	base := commitAllowanceTree(t, repo,
		allowanceRegistry(allowanceTrussSpec{code: allowanceTrussCode, mode: engine.ModeRatchet, baseline: allowanceBaselinePath}),
		map[string]string{allowanceBaselinePath: "quoted 2 \"path with spaces: \\\"quoted\\\"\"\n3 removed-key\n"}, nil)
	candidate := commitAllowanceTree(t, repo,
		allowanceRegistry(allowanceTrussSpec{code: allowanceTrussCode, mode: engine.ModeRatchet, baseline: allowanceBaselinePath}),
		map[string]string{allowanceBaselinePath: "quoted 1 \"path with spaces: \\\"quoted\\\"\"\n"}, nil)

	var stdout, stderr bytes.Buffer
	code := allowancesCmdAt(t.Context(), &stdout, &stderr, repo, []string{base, candidate})
	require.Zero(t, code, stderr.String())
	var report allowanceComparison
	require.NoError(t, json.Unmarshal(stdout.Bytes(), &report))
	require.Empty(t, report.RatchetGrowth)
	require.Len(t, report.RatchetReductions, 1)
	require.Equal(t, []baselineCount{{Key: "removed-key", Count: 3}}, report.RatchetReductions[0].Removed)
	require.Equal(t, []baselineChange{{Key: `path with spaces: "quoted"`, From: 2, To: 1}}, report.RatchetReductions[0].Decreased)
}

func TestAllowancesRequiresApprovalForRatchetGrowth(t *testing.T) {
	repo := allowanceTestRepo(t)
	base := commitAllowanceTree(t, repo,
		allowanceRegistry(allowanceTrussSpec{code: allowanceTrussCode, mode: engine.ModeRatchet, baseline: allowanceBaselinePath}),
		map[string]string{allowanceBaselinePath: "1 existing-key\n"}, nil)
	candidate := commitAllowanceTree(t, repo,
		allowanceRegistry(allowanceTrussSpec{code: allowanceTrussCode, mode: engine.ModeRatchet, baseline: allowanceBaselinePath}),
		map[string]string{allowanceBaselinePath: "2 existing-key\n1 added-key\n"}, nil)

	var stdout, stderr bytes.Buffer
	code := allowancesCmdAt(t.Context(), &stdout, &stderr, repo, []string{base, candidate})
	require.Equal(t, exitAllowanceGrowth, code, stderr.String())
	var report allowanceComparison
	require.NoError(t, json.Unmarshal(stdout.Bytes(), &report))
	require.Len(t, report.RatchetGrowth, 1)
	require.Equal(t, []baselineCount{{Key: "added-key", Count: 1}}, report.RatchetGrowth[0].Added)
	require.Equal(t, []baselineChange{{Key: "existing-key", From: 1, To: 2}}, report.RatchetGrowth[0].Increased)
}

func TestAllowancesNewRatchetDebtStartsAgainstEmptyBaseline(t *testing.T) {
	repo := allowanceTestRepo(t)
	base := commitAllowanceTree(t, repo, allowanceRegistry(), nil, nil)
	candidate := commitAllowanceTree(t, repo,
		allowanceRegistry(allowanceTrussSpec{code: "go.test.new-policy", mode: engine.ModeRatchet, baseline: allowanceBaselinePath}),
		map[string]string{allowanceBaselinePath: "2 existing-debt\n"}, nil)

	var stdout, stderr bytes.Buffer
	code := allowancesCmdAt(t.Context(), &stdout, &stderr, repo, []string{base, candidate})
	require.Equal(t, exitAllowanceGrowth, code, stderr.String())
	var report allowanceComparison
	require.NoError(t, json.Unmarshal(stdout.Bytes(), &report))
	require.Len(t, report.RatchetGrowth, 1)
	require.Equal(t, engine.Code("go.test.new-policy"), report.RatchetGrowth[0].Code)
	require.Equal(t, []baselineCount{{Key: "existing-debt", Count: 2}}, report.RatchetGrowth[0].Added)
}

func TestAllowancesAcceptsEmptyRatchetPromotion(t *testing.T) {
	repo := allowanceTestRepo(t)
	base := commitAllowanceTree(t, repo,
		allowanceRegistry(allowanceTrussSpec{code: allowanceTrussCode, mode: engine.ModeRatchet, baseline: allowanceBaselinePath}),
		map[string]string{allowanceBaselinePath: ""}, nil)
	candidate := commitAllowanceTree(t, repo,
		allowanceRegistry(allowanceTrussSpec{code: allowanceTrussCode, mode: engine.ModeBlock}), nil, nil)

	var stdout, stderr bytes.Buffer
	code := allowancesCmdAt(t.Context(), &stdout, &stderr, repo, []string{base, candidate})
	require.Zero(t, code, stderr.String())
	var report allowanceComparison
	require.NoError(t, json.Unmarshal(stdout.Bytes(), &report))
	require.Empty(t, report.ApprovalRequired)
	require.Contains(t, report.PolicyStrengthened, policyChange{Code: allowanceTrussCode, Reason: "empty ratchet promoted to block"})
}

func TestAllowancesBlocksEnforcedPolicyWeakening(t *testing.T) {
	repo := allowanceTestRepo(t)
	base := commitAllowanceTree(t, repo,
		allowanceRegistry(allowanceTrussSpec{
			code: allowanceTrussCode, mode: engine.ModeBlock,
			points: []engine.Point{engine.PointCI, engine.PointPreCommit}, include: []string{"go/"},
		}), nil, nil)
	candidate := commitAllowanceTree(t, repo,
		allowanceRegistry(allowanceTrussSpec{
			code: allowanceTrussCode, mode: engine.ModeRatchet,
			points: []engine.Point{engine.PointCI}, include: []string{"go/scan/"}, baseline: allowanceBaselinePath,
		}), map[string]string{allowanceBaselinePath: ""}, nil)

	var stdout, stderr bytes.Buffer
	code := allowancesCmdAt(t.Context(), &stdout, &stderr, repo, []string{base, candidate})
	require.Equal(t, exitAllowanceApproval, code, stderr.String())
	var report allowanceComparison
	require.NoError(t, json.Unmarshal(stdout.Bytes(), &report))
	require.Contains(t, report.ApprovalRequired, policyChange{Code: allowanceTrussCode, Reason: "mode demoted from block to ratchet"})
	require.Contains(t, report.ApprovalRequired, policyChange{Code: allowanceTrussCode, Reason: "enforcement points removed", Points: []engine.Point{engine.PointPreCommit}})
	require.Contains(t, report.ApprovalRequired, policyChange{Code: allowanceTrussCode, Reason: "control include scope narrowed"})
}

func TestAllowancesRequiresApprovalForRemovedEnforcedPolicy(t *testing.T) {
	repo := allowanceTestRepo(t)
	base := commitAllowanceTree(t, repo,
		allowanceRegistry(allowanceTrussSpec{code: allowanceTrussCode, mode: engine.ModeBlock}), nil, nil)
	candidate := commitAllowanceTree(t, repo, allowanceRegistry(), nil, nil)

	var stdout, stderr bytes.Buffer
	code := allowancesCmdAt(t.Context(), &stdout, &stderr, repo, []string{base, candidate})
	require.Equal(t, exitAllowanceApproval, code, stderr.String())
	var report allowanceComparison
	require.NoError(t, json.Unmarshal(stdout.Bytes(), &report))
	require.Contains(t, report.ApprovalRequired, policyChange{Code: allowanceTrussCode, Reason: "enforced truss removed"})
}

func TestAllowancesFailsClosedOnMissingOrMalformedBaseline(t *testing.T) {
	tests := []struct {
		name      string
		baseline  string
		writeFile bool
	}{
		{name: "missing", baseline: "truss/baselines/missing.txt"},
		{name: "malformed", baseline: allowanceBaselinePath, writeFile: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := allowanceTestRepo(t)
			files := map[string]string{}
			if tt.writeFile {
				files[tt.baseline] = "not a count row\n"
			}
			commit := commitAllowanceTree(t, repo,
				allowanceRegistry(allowanceTrussSpec{code: allowanceTrussCode, mode: engine.ModeRatchet, baseline: tt.baseline}), files, nil)
			_, err := compareAllowances(t.Context(), repo, commit, commit)
			require.Error(t, err)
		})
	}
}

func TestAllowancesRejectsSymlinkedBaselineBlob(t *testing.T) {
	repo := allowanceTestRepo(t)
	link := "truss/baselines/linked.txt"
	commit := commitAllowanceTree(t, repo,
		allowanceRegistry(allowanceTrussSpec{code: allowanceTrussCode, mode: engine.ModeRatchet, baseline: link}),
		map[string]string{"truss/baselines/target.txt": "1 debt\n"}, map[string]string{link: "target.txt"})
	_, err := compareAllowances(t.Context(), repo, commit, commit)
	require.ErrorContains(t, err, "not a regular file")
}

func TestAllowancesRejectsInvalidCommitIDs(t *testing.T) {
	repo := allowanceTestRepo(t)
	_, err := compareAllowances(t.Context(), repo, "HEAD", "not-a-commit")
	require.ErrorContains(t, err, "full 40- or 64-character hexadecimal")
}

func allowanceRegistry(specs ...allowanceTrussSpec) []byte {
	registry := engine.Registry{Schema: engine.RegistrySchema}
	for _, spec := range specs {
		points := spec.points
		if len(points) == 0 {
			points = []engine.Point{engine.PointCI}
		}
		rule := spec.rule
		if rule == "" {
			rule = "The test policy stays enforced."
		}
		truss := engine.Truss{
			ID: spec.code, Family: "test", Title: "Allowance test", Rule: rule,
			Fix: "Keep the test policy enforced.", Mode: spec.mode, Points: points,
			Control:  engine.Control{Tool: engine.ToolScan, Check: "package-files", Include: spec.include},
			Baseline: spec.baseline,
		}
		if spec.mode == engine.ModeBlock {
			truss.WaiverRole = "maintainer"
		}
		if spec.mode == engine.ModeObserve {
			truss.PromoteWhen = "the test is clean"
		}
		registry.Trusses = append(registry.Trusses, truss)
	}
	data, err := yaml.Marshal(registry)
	if err != nil {
		panic(err)
	}
	return data
}

func allowanceTestRepo(t *testing.T) string {
	t.Helper()
	testgit.RequireGit(t)
	repo := t.TempDir()
	testgit.Run(t, os.Environ(), repo, "init", "-q")
	return repo
}

func commitAllowanceTree(t *testing.T, repo string, registry []byte, baselines map[string]string, symlinks map[string]string) string {
	t.Helper()
	write := func(file string, data []byte) {
		t.Helper()
		full := filepath.Join(repo, filepath.FromSlash(file))
		require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o755))
		require.NoError(t, os.WriteFile(full, data, 0o644))
	}
	write("truss/registry.yml", registry)
	for file, data := range baselines {
		write(file, []byte(data))
	}
	for link, target := range symlinks {
		full := filepath.Join(repo, filepath.FromSlash(link))
		require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o755))
		require.NoError(t, os.Symlink(target, full))
	}
	testgit.Run(t, os.Environ(), repo, "add", "-A")
	testgit.Run(t, os.Environ(), repo, "-c", "user.name=Allowance Test", "-c", "user.email=allowance@example.test", "commit", "-q", "-m", "snapshot")
	return testgit.Run(t, os.Environ(), repo, "rev-parse", "HEAD")
}
