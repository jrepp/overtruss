package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/jrepp/overtruss/go/coverage"
	"github.com/jrepp/overtruss/internal/engine"
	"github.com/jrepp/overtruss/internal/testgit"
)

func TestCoverageAuditAndPlanRespectProfilePackageScope(t *testing.T) {
	root := newCoverageProject(t)
	cleanProfile := writeCoverageProfile(t, root, "clean.out", "./pkg/covered")
	cleanAudit := runCoverageAudit(t, root, cleanProfile, "clean-audit.json")
	require.True(t, cleanAudit.Scope.Whole)
	out := cleanAudit.Outcomes[0]
	require.Equal(t, engine.StatusPass, out.Status)
	require.NotNil(t, out.CoverageScope)
	require.False(t, out.CoverageScope.Complete)
	require.Contains(t, out.CoverageScope.Missing, "example.test/coverage-scope/pkg/uncovered")
	require.NotContains(t, out.CoverageScope.Missing, "example.test/coverage-scope/pkg/declarations")
	require.Contains(t, out.CoverageScope.Missing, "example.test/coverage-scope/pkg/literal")

	code, stdout, stderr := runCoveragePlan(t, root, filepath.Join(root, "clean-audit.json"))
	require.Equal(t, 1, code, stderr)
	var cleanPlan engine.Plan
	require.NoError(t, json.Unmarshal([]byte(stdout), &cleanPlan))
	require.Empty(t, cleanPlan.Groups, "a complete-looking package profile cannot promote with a meaningful package missing")
	require.Contains(t, stderr, "coverage profile for go.cov.case-001 is incomplete")

	partialProfile := writeCoverageProfile(t, root, "partial.out", "./pkg/partial")
	partialAudit := runCoverageAudit(t, root, partialProfile, "partial-audit.json")
	require.Equal(t, engine.StatusViolation, partialAudit.Outcomes[0].Status)
	require.False(t, partialAudit.Outcomes[0].CoverageScope.Complete)
	code, stdout, stderr = runCoveragePlan(t, root, filepath.Join(root, "partial-audit.json"))
	require.Equal(t, 1, code, stderr)
	var partialPlan engine.Plan
	require.NoError(t, json.Unmarshal([]byte(stdout), &partialPlan))
	require.Empty(t, partialPlan.Groups, "partial observe debt cannot freeze a module baseline")
	require.Contains(t, stderr, "repository-wide baseline was not planned")

	fullProfile := writeCoverageProfile(t, root, "full.out", "./...")
	fullAudit := runCoverageAudit(t, root, fullProfile, "full-audit.json")
	require.True(t, fullAudit.Outcomes[0].CoverageScope.Complete)
	require.Empty(t, fullAudit.Outcomes[0].CoverageScope.Missing)
	code, stdout, stderr = runCoveragePlan(t, root, filepath.Join(root, "full-audit.json"))
	require.Equal(t, 0, code, stderr)
	var fullPlan engine.Plan
	require.NoError(t, json.Unmarshal([]byte(stdout), &fullPlan))
	require.Equal(t, []string{"freeze-go.cov.case-001", "burn-go.cov.case-001"}, coverageGroupKeys(fullPlan.Groups))
}

func TestCoverageFreezeRequiresCompleteModuleProfile(t *testing.T) {
	root := newCoverageProject(t)
	partialProfile := writeCoverageProfile(t, root, "partial.out", "./pkg/covered")
	baselinePath := filepath.Join(root, "truss", "baselines", "go.cov.case-001.txt")
	priorBaseline := "# existing baseline must remain intact\n1 pkg/covered\n"
	require.NoError(t, os.MkdirAll(filepath.Dir(baselinePath), privateDirMode))
	require.NoError(t, os.WriteFile(baselinePath, []byte(priorBaseline), privateFileMode))
	code := freezeCmd(t.Context(), []string{
		flagRoot, root, flagRegistry, registryDefault, flagCoverage, filepath.Base(partialProfile), testCovTruss,
	})
	require.Equal(t, 2, code)
	got, err := os.ReadFile(baselinePath)
	require.NoError(t, err)
	require.Equal(t, priorBaseline, string(got))

	fullProfile := writeCoverageProfile(t, root, "full.out", "./...")
	code = freezeCmd(t.Context(), []string{
		flagRoot, root, flagRegistry, registryDefault, flagCoverage, filepath.Base(fullProfile), "--grow-reason", "the full profile measures packages the partial one left out", testCovTruss,
	})
	require.Equal(t, 0, code)
	updated, err := os.ReadFile(baselinePath)
	require.NoError(t, err)
	require.Contains(t, string(updated), "pkg/uncovered")
	require.Contains(t, string(updated), "pkg/partial")

	profile, err := os.ReadFile(fullProfile)
	require.NoError(t, err)
	mixed := filepath.Join(root, "mixed.out")
	require.NoError(t, os.WriteFile(mixed, append(profile, []byte("external.example/dep/file.go:1.1,1.2 1 0\n")...), privateFileMode))
	audit := runCoverageAudit(t, root, mixed, "mixed-audit.json")
	require.Equal(t, []string{"external.example/dep"}, audit.Outcomes[0].CoverageScope.OutsideModule)
	for _, site := range audit.Outcomes[0].Sites {
		require.NotContains(t, site.Label, "external.example/dep", "external profile entries are outside measured module debt")
	}
	code, _, reason := runCoveragePlan(t, root, filepath.Join(root, "mixed-audit.json"))
	require.Equal(t, 1, code)
	require.Contains(t, reason, "outside the module")
	require.Equal(t, 2, freezeCmd(t.Context(), []string{flagRoot, root, flagCoverage, mixed, testCovTruss}))
	preserved, err := os.ReadFile(baselinePath)
	require.NoError(t, err)
	require.Equal(t, updated, preserved)
}

// TestCoverageFindingsKeepScopedExternalProfileUsableWithoutInventory verifies
// findings read the supplied profile without invoking go list.
func TestCoverageFindingsKeepScopedExternalProfileUsableWithoutInventory(t *testing.T) {
	root := newCoverageProject(t)
	profile := filepath.Join(root, "external.out")
	require.NoError(t, os.WriteFile(profile, []byte("mode: set\nexternal.example/pkg/file.go:1.1,1.2 1 0\n"), privateFileMode))
	t.Setenv("PATH", "")
	var stdout, stderr bytes.Buffer
	code := findingsCmd(t.Context(), &stdout, &stderr, []string{
		flagRoot, root, flagRegistry, registryDefault, flagCoverage, "external.out", testCovTruss,
	})
	require.Equal(t, 0, code, stderr.String())
	require.Contains(t, stdout.String(), "external.example/pkg: 0% of 1 statements covered, target 70%")
}

func TestCoverageAuditWithHeaderOnlyProfileIsNotRunAndCannotPlan(t *testing.T) {
	root := newCoverageProject(t)
	profile := filepath.Join(root, "header.out")
	require.NoError(t, os.WriteFile(profile, []byte("mode: set\n"), privateFileMode))
	audit := runCoverageAuditWithCode(t, root, profile, "header-audit.json", 1)
	out := audit.Outcomes[0]
	require.Equal(t, engine.StatusNotRun, out.Status)
	require.NotNil(t, out.CoverageScope)
	require.False(t, out.CoverageScope.Complete)
	require.NotEmpty(t, out.CoverageScope.Missing)
	require.Empty(t, out.Sites, "an empty profile must not be reported as measured zero debt")
	require.Contains(t, out.Detail, "matched no main-module packages")

	code, stdout, stderr := runCoveragePlan(t, root, filepath.Join(root, "header-audit.json"))
	require.Equal(t, 1, code, stderr)
	var plan engine.Plan
	require.NoError(t, json.Unmarshal([]byte(stdout), &plan))
	require.Empty(t, plan.Groups, "an unmeasured profile cannot produce remediation groups")
	require.Contains(t, stderr, "audit did not run go.cov.case-001")
}

func TestCoverageAuditWithExternalOnlyProfileDoesNotCreateExternalDebt(t *testing.T) {
	root := newCoverageProject(t)
	profile := filepath.Join(root, "external-only.out")
	require.NoError(t, os.WriteFile(profile, []byte("mode: set\nexternal.example/dep/file.go:1.1,1.2 1 0\n"), privateFileMode))
	audit := runCoverageAuditWithCode(t, root, profile, "external-audit.json", 1)
	out := audit.Outcomes[0]
	require.Equal(t, engine.StatusNotRun, out.Status)
	require.NotNil(t, out.CoverageScope)
	require.Contains(t, out.CoverageScope.OutsideModule, "external.example/dep")
	require.NotEmpty(t, out.CoverageScope.Missing)
	require.Empty(t, out.Sites, "external profile entries are not module debt")
}

func TestCoverageHeaderOnlyProfileIsCleanForDeclarationOnlyModule(t *testing.T) {
	root := t.TempDir()
	writeCoverageFile(t, root, moduleManifestFile, "module example.test/declarations-only\n\ngo 1.27\n")
	writeCoverageFile(t, root, "types/types.go", "package types\ntype T struct{}\nconst C = 1\n")
	profile := filepath.Join(root, "header.out")
	require.NoError(t, os.WriteFile(profile, []byte("mode: set\n"), privateFileMode))
	b := newBindings(root, scopedCoverageRegistry(t))
	b.coverage = filepath.Base(profile)
	specs, err := engine.BuildCheckPlan(b.reg, engine.PointCI, engine.KindAudit)
	require.NoError(t, err)
	got, err := workerRunner(b)(t.Context(), specs[0], engine.Scope{Whole: true})
	require.NoError(t, err)
	out := outcomeFor(t, got, testCovTruss)
	require.Equal(t, engine.StatusPass, out.Status)
	require.NotNil(t, out.CoverageScope)
	require.True(t, out.CoverageScope.Complete, out.CoverageScope.Detail)
	require.Empty(t, out.CoverageScope.Packages)
	require.Empty(t, out.CoverageScope.Missing)
	require.Empty(t, out.Sites)
}

func TestCoverageInventoryFailureIsNotRunWithSpecificReason(t *testing.T) {
	root := newCoverageProject(t)
	profile := filepath.Join(root, "header.out")
	require.NoError(t, os.WriteFile(profile, []byte("mode: set\n"), privateFileMode))
	b := newBindings(root, scopedCoverageRegistry(t))
	b.coverage = filepath.Base(profile)
	specs, err := engine.BuildCheckPlan(b.reg, engine.PointCI, engine.KindAudit)
	require.NoError(t, err)
	t.Setenv("PATH", "")
	got, err := workerRunner(b)(t.Context(), specs[0], engine.Scope{Whole: true})
	require.NoError(t, err)
	out := outcomeFor(t, got, testCovTruss)
	require.Equal(t, engine.StatusNotRun, out.Status)
	require.NotNil(t, out.CoverageScope)
	require.NotEmpty(t, out.CoverageScope.Detail)
	require.Contains(t, out.Detail, "exec: \"go\"")
	require.Equal(t, out.CoverageScope.Detail, out.Detail)
}

func TestScopedCoverageAuditUsesRequestedPackages(t *testing.T) {
	root := newCoverageProject(t)
	profile := writeCoverageProfile(t, root, "partial.out", "./pkg/partial")

	for _, tc := range []struct {
		path   string
		code   int
		status engine.OutcomeStatus
	}{
		{"pkg/partial", 0, engine.StatusViolation},
		{testCoveragePackage, 1, engine.StatusNotRun},
	} {
		t.Run(filepath.Base(tc.path), func(t *testing.T) {
			result := runCoverageAuditWithCode(t, root, profile, "scoped-audit.json", tc.code, tc.path)
			out := outcomeFor(t, result.Outcomes, testCovTruss)
			require.Equal(t, tc.status, out.Status)
			require.NotNil(t, out.CoverageScope)
			require.Equal(t, []string{"./" + tc.path + "/..."}, out.CoverageScope.Targets)
			if tc.status == engine.StatusNotRun {
				require.Empty(t, out.Sites)
				require.Equal(t, []string{"example.test/coverage-scope/" + tc.path}, out.CoverageScope.Missing)
			} else {
				require.Len(t, out.Sites, 1)
				require.Equal(t, tc.path, out.Sites[0].Label)
				require.True(t, out.CoverageScope.Complete)
			}
		})
	}
}

func TestScopedCoverageEnforcementUsesRequestedPackages(t *testing.T) {
	root := newCoverageProject(t)
	reg := scopedCoverageRegistry(t)
	profile := writeCoverageProfile(t, root, "alpha.out", "./pkg/covered")
	b := newBindings(root, reg)
	b.coverage = filepath.Base(profile)
	runner := workerRunner(b)
	specs, err := engine.BuildCheckPlan(reg, engine.PointCI, engine.KindEnforce)
	require.NoError(t, err)
	require.Len(t, specs, 1)

	betaScope, err := explicitScope(root, []string{"pkg/uncovered"})
	require.NoError(t, err)
	got, err := runner(t.Context(), specs[0], betaScope)
	require.NoError(t, err)
	beta := outcomeFor(t, got, testCovTruss)
	require.Equal(t, engine.StatusNotRun, beta.Status, "a scoped profile with no represented requested package is unmeasured")
	require.NotNil(t, beta.CoverageScope)
	require.Equal(t, []string{"./pkg/uncovered/..."}, beta.CoverageScope.Targets)
	require.Contains(t, beta.CoverageScope.Missing, "example.test/coverage-scope/pkg/uncovered")
	require.Empty(t, beta.Sites, "findings outside the requested package are excluded")

	fullProfile := writeCoverageProfile(t, root, "full.out", "./...")
	b.coverage = filepath.Base(fullProfile)
	alphaScope, err := explicitScope(root, []string{testCoveragePackage})
	require.NoError(t, err)
	got, err = runner(t.Context(), specs[0], alphaScope)
	require.NoError(t, err)
	alpha := outcomeFor(t, got, testCovTruss)
	require.Equal(t, engine.StatusPass, alpha.Status, "unrelated low coverage in pkg/partial does not hold a clean scoped package")
	require.Equal(t, []string{"./pkg/covered/..."}, alpha.CoverageScope.Targets)
	require.True(t, alpha.CoverageScope.Complete)
	require.Empty(t, alpha.Sites)
}

func TestScopedCoverageInventoryRejectsUnmatchedPatterns(t *testing.T) {
	root := newCoverageProject(t)
	require.NoError(t, os.MkdirAll(filepath.Join(root, "pkg", "empty"), privateDirMode))
	profile := writeCoverageProfile(t, root, "profile.out", "./pkg/covered")
	b := newBindings(root, scopedCoverageRegistry(t))
	b.coverage = filepath.Base(profile)
	evidence := b.coverageEvidenceForTargets(t.Context(), []string{"example.test/coverage-scope/pkg/covered"},
		[]string{"./pkg/covered/...", "./pkg/empty/..."}, true)
	require.False(t, evidence.Complete)
	require.Contains(t, evidence.Detail, "patterns matched no packages")
	require.Contains(t, evidence.Detail, "./pkg/empty/...")
}

func TestScopedCoverageInventoryMatchesExplicitRootFileScope(t *testing.T) {
	root := newCoverageProject(t)
	writeCoverageFile(t, root, "main.go", "package coverage\nfunc Root() int { return 1 }\n")
	profile := writeCoverageProfile(t, root, "root.out", "./.")
	scope, err := explicitScope(root, []string{"main.go"})
	require.NoError(t, err)
	require.Equal(t, []string{"./."}, scope.Packages)
	b := newBindings(root, scopedCoverageRegistry(t))
	b.coverage = filepath.Base(profile)
	evidence := b.coverageEvidenceForTargets(t.Context(), []string{"example.test/coverage-scope"}, scopeTargets(scope), true)
	require.True(t, evidence.Complete, evidence.Detail)
	require.Equal(t, []string{"./."}, evidence.Targets, "the artifact preserves the caller's target spelling")
	require.Equal(t, []string{"example.test/coverage-scope"}, evidence.Packages)
}

func scopedCoverageRegistry(t *testing.T) *engine.Registry {
	t.Helper()
	reg := &engine.Registry{Schema: engine.RegistrySchema, Trusses: []engine.Truss{{
		ID: testCovTruss, Family: "cov", Title: "coverage", Rule: "selected module packages meet their coverage target",
		Mode: engine.ModeBlock, Points: []engine.Point{engine.PointCI},
		Control: engine.Control{Tool: engine.ToolCoverage, Target: 70}, WaiverRole: "maintainer",
	}}}
	require.NoError(t, reg.ValidateErr())
	return reg
}

func TestCoverageInventoryCountsFunctionBodiesAndPackageFunctionLiterals(t *testing.T) {
	root := t.TempDir()
	writeCoverageFile(t, root, "decl/decl.go", "package decl\ntype T struct{}\nconst C = 1\n")
	writeCoverageFile(t, root, "body/body.go", "package body\nfunc Work() {}\n")
	writeCoverageFile(t, root, "literal/literal.go", "package literal\nvar Work = func() {}\n")

	check := func(dir, name string) bool {
		return coverage.HasStatements(coverage.ListedPackage{Dir: filepath.Join(root, dir), GoFiles: []string{name}})
	}
	require.False(t, check("decl", "decl.go"))
	require.True(t, check("body", "body.go"))
	require.True(t, check("literal", "literal.go"))
}

func newCoverageProject(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	writeCoverageFile(t, root, moduleManifestFile, "module example.test/coverage-scope\n\ngo 1.27\n")
	writeCoverageFile(t, root, registryDefault, `schema: truss-registry/v1
trusses:
  - code: go.cov.case-001
    family: cov
    title: Package coverage target
    rule: Each active module package with executable statements reaches the target.
    fix: Add tests for uncovered statements.
    mode: observe
    points: [ci]
    control: {tool: coverage, target: 70}
    promote_when: the whole module meets the target.
`)
	writeCoverageFile(t, root, "pkg/covered/covered.go", "package covered\nfunc Value() int { return 7 }\n")
	writeCoverageFile(t, root, "pkg/covered/covered_test.go", `package covered
import "testing"
func TestValue(t *testing.T) { if Value() != 7 { t.Fatal("wrong value") } }
`)
	writeCoverageFile(t, root, "pkg/uncovered/uncovered.go", "package uncovered\nfunc Value() int { return 11 }\n")
	writeCoverageFile(t, root, "pkg/partial/partial.go", "package partial\nfunc Covered() int { return 13 }\nfunc Uncovered() int { return 17 }\n")
	writeCoverageFile(t, root, "pkg/partial/partial_test.go", `package partial
import "testing"
func TestCovered(t *testing.T) { if Covered() != 13 { t.Fatal("wrong value") } }
`)
	writeCoverageFile(t, root, "pkg/declarations/types.go", "package declarations\ntype T struct{}\nconst C = 1\n")
	writeCoverageFile(t, root, "pkg/literal/literal.go", "package literal\nvar Work = func() int { return 19 }\n")
	for _, args := range [][]string{
		{"init", "-q"},
		{"config", "user.name", "coverage test"},
		{"config", "user.email", "coverage@example.test"},
		{"add", moduleManifestFile, "truss", "pkg"},
		{"commit", "-qm", "coverage fixture"},
	} {
		testgit.Run(t, os.Environ(), root, args...)
	}
	return root
}

func writeCoverageFile(t *testing.T, root, name, content string) {
	t.Helper()
	file := filepath.Join(root, name)
	require.NoError(t, os.MkdirAll(filepath.Dir(file), privateDirMode))
	require.NoError(t, os.WriteFile(file, []byte(content), privateFileMode))
}

func writeCoverageProfile(t *testing.T, root, name string, packages ...string) string {
	t.Helper()
	profile := filepath.Join(root, name)
	args := append([]string{"test", "-coverprofile=" + profile}, packages...)
	cmd := exec.CommandContext(t.Context(), "go", args...)
	cmd.Dir = root
	output, err := cmd.CombinedOutput()
	require.NoError(t, err, "go %s: %s", strings.Join(args, " "), output)
	return profile
}

func runCoverageAudit(t *testing.T, root, profile, artifact string) engine.Result {
	t.Helper()
	return runCoverageAuditWithCode(t, root, profile, artifact, 0)
}

func runCoverageAuditWithCode(t *testing.T, root, profile, artifact string, wantCode int, paths ...string) engine.Result {
	t.Helper()
	var stdout, stderr bytes.Buffer
	args := []string{flagRoot, root, flagRegistry, registryDefault, flagCoverage, filepath.Base(profile), flagOut, filepath.Join(root, artifact)}
	code := auditCmd(t.Context(), &stdout, &stderr, append(args, paths...))
	require.Equal(t, wantCode, code, stderr.String())
	data, err := os.ReadFile(filepath.Join(root, artifact))
	require.NoError(t, err)
	var result engine.Result
	require.NoError(t, json.Unmarshal(data, &result))
	return result
}

func runCoveragePlan(t *testing.T, root, artifact string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := planCmd(&stdout, &stderr, []string{flagRegistry, filepath.Join(root, registryDefault), artifact}, "")
	return code, stdout.String(), stderr.String()
}

func coverageGroupKeys(groups []engine.RemediationGroup) []string {
	keys := make([]string, 0, len(groups))
	for _, group := range groups {
		keys = append(keys, group.Key)
	}
	return keys
}
