package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/require"

	"github.com/jrepp/overtruss/internal/engine"
)

// testRegistry is a self-contained registry: one block truss, one observe
// lint truss that can carry debt, and one observe lint truss kept clean.
const testRegistry = `schema: truss-registry/v1
trusses:
  - code: go.t.case-001
    family: t
    title: Blocked thing
    rule: never do the blocked thing
    mode: block
    points: [ci, hook]
    control: {tool: golangci-lint, linters: [alpha]}
    waiver_role: review
  - code: go.t.case-002
    family: t
    title: Observed debt
    rule: carries debt
    mode: observe
    points: [ci]
    control: {tool: golangci-lint, linters: [beta]}
    promote_when: the audit shows zero findings
  - code: go.t.case-003
    family: t
    title: Observed clean
    rule: audits clean
    mode: observe
    points: [ci]
    control: {tool: golangci-lint, linters: [gamma]}
    promote_when: the audit shows zero findings
`

const (
	headNow   = "1111111111111111111111111111111111111111"
	headOther = "2222222222222222222222222222222222222222"
)

// fixture is a temp directory holding a registry and, optionally, artifacts.
type fixture struct {
	dir      string
	registry string
	reg      *engine.Registry
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	dir := t.TempDir()
	registry := filepath.Join(dir, testRegistryFile)
	require.NoError(t, os.WriteFile(registry, []byte(testRegistry), privateFileMode))
	reg, err := engine.LoadRegistry(registry)
	require.NoError(t, err)
	return fixture{dir: dir, registry: registry, reg: reg}
}

func (f fixture) write(t *testing.T, name string, v any) {
	t.Helper()
	data, err := json.Marshal(v)
	require.NoError(t, err)
	file := filepath.Join(f.dir, name)
	require.NoError(t, os.WriteFile(file, data, privateFileMode))
}

func (f fixture) status(t *testing.T, head string, args ...string) (int, string, string) {
	t.Helper()
	return f.statusWithTree(t, head, false, args...)
}

func (f fixture) statusWithTree(t *testing.T, head string, dirty bool, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := statusCmd(&stdout, &stderr, args, statusInputs{
		registry: f.registry,
		result:   filepath.Join(f.dir, "result.json"),
		audit:    filepath.Join(f.dir, "audit.json"),
		state:    func() (string, bool, error) { return head, dirty, nil },
	})
	return code, stdout.String(), stderr.String()
}

func (f fixture) plan(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := planCmd(&stdout, &stderr, append([]string{"-registry", f.registry}, args...), filepath.Join(f.dir, "audit.json"))
	return code, stdout.String(), stderr.String()
}

func TestFindingsReportsUnavailableControlsInsteadOfZero(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want string
	}{
		{
			name: "review-only control",
			args: []string{flagRoot, testRootEnv, "go.review.generation-residue"},
			want: "review controls are decided by recorded verdicts",
		},
		{
			name: "repository-bound control with built-in registry",
			args: []string{flagRoot, testRootEnv, "go.architecture.layered-imports"},
			want: "built-in registry cannot run this repository-bound control",
		},
		{
			name: "coverage control without profile",
			args: []string{flagRoot, testRootEnv, flagCoverage, "missing.cover", testCoverageTarget},
			want: "it needs a coverage profile",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			args := append([]string(nil), tt.args...)
			for i := range args {
				if args[i] == testRootEnv {
					args[i] = root
				}
			}
			var stdout, stderr bytes.Buffer
			code := findingsCmd(context.Background(), &stdout, &stderr, args)
			require.Equal(t, 2, code)
			require.Empty(t, stdout.String())
			require.Contains(t, stderr.String(), "findings unavailable")
			require.Contains(t, stderr.String(), tt.want)
			require.NotContains(t, stderr.String(), "0 finding line(s)")
		})
	}
}

func TestFindingsPreservesMeasuredZero(t *testing.T) {
	root := t.TempDir()
	var stdout, stderr bytes.Buffer
	code := findingsCmd(context.Background(), &stdout, &stderr, []string{flagRoot, root, testSuppressions})
	require.Zero(t, code)
	require.Empty(t, stdout.String())
	require.Contains(t, stderr.String(), "0 finding line(s)")
}

func TestFindingsPackageFilesSummaryCountsFilesAndDirectoriesByControl(t *testing.T) {
	root := t.TempDir()
	registry := `schema: truss-registry/v1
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
	require.NoError(t, os.MkdirAll(filepath.Join(root, "pkg"), 0o700))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "pkg copy"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(root, testRegistryFile), []byte(registry), privateFileMode))
	for i := range 21 {
		file := filepath.Join(root, "pkg copy", fmt.Sprintf("file_%02d.go", i))
		require.NoError(t, os.WriteFile(file, []byte("package pkg\n"), privateFileMode))
	}

	for _, tc := range []struct {
		name    string
		paths   []string
		rows    string
		summary string
	}{
		{"whole module", nil, "pkg copy (21)\n", "1 oversized package directories; 21 production Go files total"},
		{"sibling prefix", []string{"pkg"}, "", "0 oversized package directories; 0 production Go files total"},
		{"overlapping paths", []string{".", "pkg copy"}, "pkg copy (21)\n", "1 oversized package directories; 21 production Go files total"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			args := append([]string{flagRoot, root, flagRegistry, testRegistryFile, testTruss009}, tc.paths...)
			require.Zero(t, findingsCmd(t.Context(), &stdout, &stderr, args))
			require.Equal(t, tc.rows, stdout.String())
			require.Contains(t, stderr.String(), tc.summary)
		})
	}
}

func checkResult(digest, head string, dirty bool) engine.Result {
	return engine.Result{
		Schema: engine.ResultSchema, RegistryDigest: digest, HeadCommit: head, TreeDirty: dirty,
		Point: engine.PointCI, Kind: engine.KindEnforce,
		Outcomes: []engine.TrussOutcome{{TrussCode: testTruss001, Status: engine.StatusViolation, NewCount: 1}},
	}
}

func auditResult(digest, head string) engine.Result {
	return engine.Result{
		Schema: engine.ResultSchema, RegistryDigest: digest, HeadCommit: head,
		Point: engine.PointNightly, Kind: engine.KindAudit, Scope: engine.Scope{Whole: true},
		Outcomes: []engine.TrussOutcome{
			{TrussCode: testTruss001, Status: engine.StatusPass},
			{TrussCode: testTruss002, Status: engine.StatusViolation, ExistingCount: 7,
				Sites: []engine.Site{{Label: "internal/x", Count: 7}}},
			{TrussCode: testTruss003, Status: engine.StatusPass},
		},
	}
}

func TestStatusLastCheck(t *testing.T) {
	tests := []struct {
		name    string
		result  func(digest string) engine.Result
		head    string
		want    []string
		wantNot []string
	}{
		{
			name:    "current artifact shows its verdict and provenance",
			result:  func(d string) engine.Result { return checkResult(d, headNow, false) },
			head:    headNow,
			want:    []string{"last check: hold (point=ci head=111111111111 clean tree)"},
			wantNot: []string{testStaleLabel},
		},
		{
			name: "current artifact reports pass despite a new blocking finding",
			result: func(d string) engine.Result {
				res := checkResult(d, headNow, false)
				res.Outcomes[0].Status = engine.StatusPass
				return res
			},
			head: headNow,
			want: []string{testHoldLabel},
		},
		{
			name: "a mistyped enforcement point explains the hold",
			result: func(d string) engine.Result {
				res := checkResult(d, headNow, false)
				res.Point = "c1"
				return res
			},
			head: headNow,
			want: []string{testHoldLabel, `unknown enforcement point "c1"`},
		},
		{
			name:    "recorded dirty tree is unconfirmed after it becomes clean",
			result:  func(d string) engine.Result { return checkResult(d, headNow, true) },
			head:    headNow,
			want:    []string{"last check: recorded-only; current verdict unconfirmed (recorded run used uncommitted changes", "recorded hold", "dirty tree", "1 trusses"},
			wantNot: []string{testStaleLabel},
		},
		{
			name:    "a different head is stale and shows no verdict",
			result:  func(d string) engine.Result { return checkResult(d, headOther, false) },
			head:    headNow,
			want:    []string{"last check: STALE, no current verdict", "head=222222222222", "HEAD is now 111111111111", "re-run `overtruss check`"},
			wantNot: []string{testHoldLabel},
		},
		{
			name:    "a different registry is stale",
			result:  func(string) engine.Result { return checkResult("not-this-registry", headNow, false) },
			head:    headNow,
			want:    []string{testStalePrefix, testRegistryMismatch},
			wantNot: []string{testHoldLabel},
		},
		{
			name:    "an artifact without a registry digest is stale",
			result:  func(string) engine.Result { return checkResult("", headNow, false) },
			head:    headNow,
			want:    []string{testStalePrefix, testRegistryMismatch},
			wantNot: []string{testHoldLabel},
		},
		{
			name:    "an artifact without a head commit is stale",
			result:  func(d string) engine.Result { return checkResult(d, "", false) },
			head:    headNow,
			want:    []string{testStalePrefix, "head=unknown", "records no head commit"},
			wantNot: []string{testHoldLabel},
		},
		{
			name:    "an unreadable HEAD cannot confirm the artifact",
			result:  func(d string) engine.Result { return checkResult(d, headNow, false) },
			head:    "",
			want:    []string{testStalePrefix, "current HEAD cannot be read"},
			wantNot: []string{testHoldLabel},
		},
		{
			name:    "an audit artifact at the check path is not a check",
			result:  func(d string) engine.Result { return auditResult(d, headNow) },
			head:    headNow,
			wantNot: []string{"last check"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			f.write(t, "result.json", tt.result(f.reg.Digest))
			code, stdout, _ := f.status(t, tt.head)
			require.Equal(t, 0, code)
			require.Contains(t, stdout, "block 1 · ratchet 0 · review 0 · observe 2")
			for _, want := range tt.want {
				require.Contains(t, stdout, want)
			}
			for _, not := range tt.wantNot {
				require.NotContains(t, stdout, not)
			}
		})
	}
}

func TestStatusWorkingTreeDirtyMakesRecordedCheckUnconfirmed(t *testing.T) {
	f := newFixture(t)
	result := checkResult(f.reg.Digest, headNow, false)
	f.write(t, "result.json", result)
	code, stdout, _ := f.statusWithTree(t, headNow, true)
	require.Equal(t, 0, code)
	require.Contains(t, stdout, "last check: recorded-only; current verdict unconfirmed (current working tree has uncommitted changes")
	require.Contains(t, stdout, "clean tree")
	require.Contains(t, stdout, "1 trusses")
	require.NotContains(t, stdout, testStaleLabel)
}

func TestStatusBothRecordedAndCurrentTreesDirtyRemainUnconfirmed(t *testing.T) {
	f := newFixture(t)
	f.write(t, "result.json", checkResult(f.reg.Digest, headNow, true))
	code, stdout, _ := f.statusWithTree(t, headNow, true)
	require.Equal(t, 0, code)
	require.Contains(t, stdout, "last check: recorded-only; current verdict unconfirmed (current working tree has uncommitted changes; recorded run used uncommitted changes")
	require.Contains(t, stdout, "dirty tree")
	require.Contains(t, stdout, "1 trusses")
}

func TestStatusReadsHeadAndTreeStateOnceForBothArtifacts(t *testing.T) {
	f := newFixture(t)
	f.write(t, "result.json", checkResult(f.reg.Digest, headNow, false))
	f.write(t, "audit.json", auditResult(f.reg.Digest, headNow))
	calls := 0
	var stdout, stderr bytes.Buffer
	code := statusCmd(&stdout, &stderr, nil, statusInputs{
		registry: f.registry,
		result:   filepath.Join(f.dir, "result.json"),
		audit:    filepath.Join(f.dir, "audit.json"),
		state: func() (string, bool, error) {
			calls++
			return headNow, false, nil
		},
	})
	require.Equal(t, 0, code)
	require.Equal(t, 1, calls)
	require.Contains(t, stdout.String(), testHoldLabel)
	require.Contains(t, stdout.String(), "recorded audit: 1 trusses with findings")
}

func TestStatusDirtyAuditPreservesSummaryAsUnconfirmed(t *testing.T) {
	f := newFixture(t)
	f.write(t, "audit.json", auditResult(f.reg.Digest, headNow))
	code, stdout, _ := f.statusWithTree(t, headNow, true)
	require.Equal(t, 0, code)
	require.Contains(t, stdout, "recorded audit: current state unconfirmed")
	require.Contains(t, stdout, "1 trusses with findings; 2 clean; 0 not run; 0 excluded")
	require.Contains(t, stdout, "current working tree has uncommitted changes")
}

func TestStatusAuditReportsMalformedExclusionSeparatelyFromCounts(t *testing.T) {
	f := newFixture(t)
	res := auditResult(f.reg.Digest, headNow)
	res.Outcomes = []engine.TrussOutcome{
		res.Outcomes[0], res.Outcomes[2],
	}
	res.Excluded = []engine.Exclusion{{TrussCode: testTruss002, Reason: " \t "}}
	f.write(t, "audit.json", res)
	code, stdout, _ := f.status(t, headNow)
	require.Equal(t, 0, code)
	require.Contains(t, stdout, "recorded audit: 0 trusses with findings; 2 clean; 0 not run; 1 excluded")
	require.Contains(t, stdout, "recorded remediation planning: incomplete (1 issue(s))")
	require.Contains(t, stdout, "counts above are raw recorded outcomes")
	require.Contains(t, stdout, "exclusion for go.t.case-002 has no reason")
}

func TestStatusScopedAuditQualifiesCleanCountsAndPlanning(t *testing.T) {
	f := newFixture(t)
	res := auditResult(f.reg.Digest, headNow)
	res.Scope = engine.Scope{Packages: []string{"./pkg/selected"}}
	res.Outcomes[1] = engine.TrussOutcome{TrussCode: testTruss002, Status: engine.StatusPass}
	f.write(t, "audit.json", res)
	code, stdout, _ := f.status(t, headNow)
	require.Equal(t, 0, code)
	require.Contains(t, stdout, "3 clean")
	require.Contains(t, stdout, "scope=1 package(s)")
	require.Contains(t, stdout, "recorded remediation planning: incomplete")
	require.Contains(t, stdout, "scoped audit cannot establish that go.t.case-002 is clean repository-wide")
	require.Contains(t, stdout, "counts above are raw recorded outcomes")
}

func TestStatusBoundsAuditPlanningDiagnostics(t *testing.T) {
	f := newFixture(t)
	res := auditResult(f.reg.Digest, headNow)
	for range 8 {
		res.Excluded = append(res.Excluded, engine.Exclusion{TrussCode: "go.ghost.case-001", Reason: "unknown by design"})
	}
	f.write(t, "audit.json", res)
	code, stdout, _ := f.status(t, headNow)
	require.Equal(t, 0, code)
	require.Contains(t, stdout, "recorded remediation planning: incomplete")
	require.Contains(t, stdout, "and 12 more planning issue(s)")
	require.Equal(t, statusPlanProblemLimit, strings.Count(stdout, "planning issue:"))
}

func TestStatusAuditDebt(t *testing.T) {
	tests := []struct {
		name    string
		audit   func(digest string) engine.Result
		want    []string
		wantNot []string
	}{
		{
			name:    "current audit shows truss categories and source scope",
			audit:   func(d string) engine.Result { return auditResult(d, headNow) },
			want:    []string{"recorded audit: 1 trusses with findings; 2 clean; 0 not run; 0 excluded (scope=whole module; point=nightly head=111111111111 clean tree)", "recorded remediation planning: complete for whole module"},
			wantNot: []string{testStaleLabel},
		},
		{
			name: "an audit of another head is stale",
			audit: func(d string) engine.Result {
				res := auditResult(d, headOther)
				res.TreeDirty = true
				return res
			},
			want: []string{"recorded audit: STALE (1 trusses with findings; 2 clean; 0 not run; 0 excluded",
				"point=nightly head=222222222222 dirty tree", "HEAD is now 111111111111", "re-run `overtruss audit`", "recorded remediation planning: complete for whole module"},
		},
		{
			name:    "an audit under another registry is stale and is not planned",
			audit:   func(string) engine.Result { return auditResult("other", headNow) },
			want:    []string{"recorded audit: STALE", testRegistryMismatch},
			wantNot: []string{"recorded remediation planning:"},
		},
		{
			name: "summary distinguishes findings, clean, not run, excluded, and scope",
			audit: func(d string) engine.Result {
				res := auditResult(d, headNow)
				res.Scope = engine.Scope{Files: []string{"reactor/actions.go"}, Packages: []string{"./reactor"}}
				res.Outcomes = append(res.Outcomes, engine.TrussOutcome{TrussCode: "go.t.case-004", Status: engine.StatusNotRun})
				res.Excluded = []engine.Exclusion{{TrussCode: "go.t.case-005", Reason: "needs repository config"}, {TrussCode: "go.t.case-006", Reason: "needs profile"}}
				return res
			},
			want: []string{"recorded audit: 1 trusses with findings; 2 clean; 1 not run; 2 excluded (scope=1 path(s) given; point=nightly head=111111111111 clean tree)"},
		},
		{
			name:    "an enforce artifact at the audit path records no debt",
			audit:   func(d string) engine.Result { return checkResult(d, headNow, false) },
			wantNot: []string{"recorded audit:"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			f.write(t, "audit.json", tt.audit(f.reg.Digest))
			code, stdout, _ := f.status(t, headNow)
			require.Equal(t, 0, code)
			for _, want := range tt.want {
				require.Contains(t, stdout, want)
			}
			for _, not := range tt.wantNot {
				require.NotContains(t, stdout, not)
			}
		})
	}
}

func TestStatusWithoutArtifactsDoesNotReadHead(t *testing.T) {
	f := newFixture(t)
	var stdout, stderr bytes.Buffer
	code := statusCmd(&stdout, &stderr, nil, statusInputs{
		registry: f.registry,
		result:   filepath.Join(f.dir, "result.json"),
		audit:    filepath.Join(f.dir, "audit.json"),
		state: func() (string, bool, error) {
			t.Fatal("status read HEAD with no artifact to judge")
			return "", false, nil
		},
	})
	require.Equal(t, 0, code)
	require.Contains(t, stdout.String(), "overtruss check [paths]")
	require.NotContains(t, stdout.String(), "last check")
	require.NotContains(t, stdout.String(), "audit debt")
}

func TestStatusRejectsArgumentsAndMissingRegistry(t *testing.T) {
	f := newFixture(t)
	code, stdout, stderr := f.status(t, headNow, "extra")
	require.Equal(t, 2, code)
	require.Empty(t, stdout)
	require.Contains(t, stderr, "status takes no arguments")

	var out, errOut bytes.Buffer
	code = statusCmd(&out, &errOut, nil, statusInputs{registry: filepath.Join(f.dir, "absent.yml"), state: func() (string, bool, error) { return headNow, false, nil }})
	require.Equal(t, 2, code)
	require.Contains(t, errOut.String(), "next: run `overtruss init`")
}

// TestPlanCommand checks artifact selection and plan phase ordering. The
// check artifact is deliberately written to a different filename in cases
// that exercise explicit audit artifact selection.
func TestPlanCommand(t *testing.T) {
	incomplete := func(d string) engine.Result {
		res := auditResult(d, headNow)
		res.Outcomes = append(res.Outcomes, engine.TrussOutcome{TrussCode: "go.gone.case-001", Status: engine.StatusPass})
		return res
	}
	tests := []struct {
		name       string
		audit      func(digest string) engine.Result
		other      func(digest string) engine.Result
		args       []string
		wantCode   int
		wantStdout []string
		wantStderr []string
	}{
		{
			name:       "default audit artifact plans in phase order",
			audit:      func(d string) engine.Result { return auditResult(d, headNow) },
			wantCode:   0,
			wantStdout: []string{`"key": "promote-go.t.case-003"`, "freeze-go.t.case-002", "burn-go.t.case-002"},
			wantStderr: []string{testThreeGroups, "after=[freeze-go.t.case-002]"},
		},
		{
			name:       "explicit artifact wins over the default",
			other:      func(d string) engine.Result { return auditResult(d, headNow) },
			args:       []string{testOtherJSON},
			wantCode:   0,
			wantStderr: []string{testThreeGroups},
		},
		{
			name:       "no artifact says how to produce one",
			wantCode:   2,
			wantStderr: []string{"no audit artifact at", "overtruss audit"},
		},
		{
			name:       "a check artifact never plans",
			other:      func(d string) engine.Result { return checkResult(d, headNow, false) },
			args:       []string{testOtherJSON},
			wantCode:   2,
			wantStderr: []string{"plan needs an audit result"},
		},
		{
			name:       "an incomplete plan is not clean",
			audit:      incomplete,
			wantCode:   1,
			wantStderr: []string{testThreeGroups, "unregistered truss go.gone.case-001", "the plan is incomplete"},
		},
		{
			name:       "more than one artifact is a usage error",
			audit:      func(d string) engine.Result { return auditResult(d, headNow) },
			args:       []string{testOtherJSON, "third.json"},
			wantCode:   2,
			wantStderr: []string{"at most one artifact path"},
		},
		{
			name:       "a missing explicit artifact is an error",
			args:       []string{testOtherJSON},
			wantCode:   2,
			wantStderr: []string{testOtherJSON},
		},
		{
			name:     "an unknown flag is a usage error",
			audit:    func(d string) engine.Result { return auditResult(d, headNow) },
			args:     []string{"--nope"},
			wantCode: 2,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			if tt.audit != nil {
				f.write(t, "audit.json", tt.audit(f.reg.Digest))
			}
			if tt.other != nil {
				f.write(t, testOtherJSON, tt.other(f.reg.Digest))
			}
			args := make([]string, 0, len(tt.args))
			for _, a := range tt.args {
				if filepath.Ext(a) == ".json" {
					a = filepath.Join(f.dir, a)
				}
				args = append(args, a)
			}
			code, stdout, stderr := f.plan(t, args...)
			if tt.wantCode != 2 {
				var plan engine.Plan
				require.NoError(t, json.Unmarshal([]byte(stdout), &plan))
				require.Equal(t, tt.wantCode == 0, plan.Complete)
				if tt.wantCode == 1 {
					require.Contains(t, strings.Join(plan.Problems, "\n"), "unregistered truss go.gone.case-001")
				}
			}
			require.Equal(t, tt.wantCode, code, "stderr: %s", stderr)
			for _, want := range tt.wantStdout {
				require.Contains(t, stdout, want)
			}
			for _, want := range tt.wantStderr {
				require.Contains(t, stderr, want)
			}
			if tt.wantCode == 2 {
				require.NotContains(t, stdout, "groups)")
			}
		})
	}
}

// TestPlanDoesNotFallBackToTheCheckArtifact ensures a check artifact beside
// the absent audit artifact cannot be mistaken for plan input.
func TestPlanDoesNotFallBackToTheCheckArtifact(t *testing.T) {
	f := newFixture(t)
	f.write(t, "result.json", checkResult(f.reg.Digest, headNow, false))
	code, stdout, stderr := f.plan(t)
	require.Equal(t, 2, code)
	require.Empty(t, stdout)
	require.Contains(t, stderr, "run `overtruss audit`")
}

func TestPlanWritesToOut(t *testing.T) {
	f := newFixture(t)
	f.write(t, "audit.json", auditResult(f.reg.Digest, headNow))
	out := filepath.Join(f.dir, "plan.json")
	code, stdout, stderr := f.plan(t, "-out", out)
	require.Equal(t, 0, code, stderr)
	require.Contains(t, stdout, testThreeGroups)
	require.NotContains(t, stdout, `"key"`)
	data, err := os.ReadFile(out)
	require.NoError(t, err)
	var plan engine.Plan
	require.NoError(t, json.Unmarshal(data, &plan))
	keys := make([]string, 0, len(plan.Groups))
	for _, g := range plan.Groups {
		keys = append(keys, g.Key)
	}
	require.Equal(t, []string{"promote-go.t.case-003", "freeze-go.t.case-002", "burn-go.t.case-002"}, keys)
}

// Go's flag package stops at the first positional, so a flag written after a
// path is read as a path. It must then fail as a path that does not exist,
// never run as a check of the remaining paths.
func TestCheckFlagAfterPathIsANonexistentPath(t *testing.T) {
	good := "go/testdata/acceptance/go.errors.check-returned-errors/good"
	_, err := explicitScope(repoRoot, []string{good, testFlagStrict})
	require.ErrorContains(t, err, `scope path "--strict" does not exist`)

	require.Equal(t, 2, checkCmd(t.Context(), []string{flagRoot, repoRoot, flagOut, filepath.Join(t.TempDir(), "result.json"), good, testFlagStrict}))
}

func TestTruncatePreservesUTF8WithinByteLimit(t *testing.T) {
	for _, tc := range []struct {
		name  string
		text  string
		limit int
		want  string
	}{
		{name: "under limit", text: "é", limit: 2, want: "é"},
		{name: "ascii", text: "abcdefgh", limit: 6, want: "abc..."},
		{name: "mixed width boundary", text: "ab界éxyz", limit: 9, want: "ab界..."},
		{name: "limit shorter than marker", text: "long", limit: 2, want: ".."},
		{name: "negative limit", text: "long", limit: -1, want: ""},
		{name: "invalid input is repaired", text: string([]byte{0xff, 'a'}), limit: 4, want: "�a"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := truncate(tc.text, tc.limit)
			require.Equal(t, tc.want, got)
			require.LessOrEqual(t, len(got), max(tc.limit, 0), "limit is in bytes")
			require.True(t, utf8.ValidString(got))
		})
	}
}

func TestResolveVersion(t *testing.T) {
	require.Equal(t, "v1.2.3", resolveVersion("v1.2.3", nil))
	require.Equal(t, "v2.0.0", resolveVersion("", func() (*debug.BuildInfo, bool) {
		return &debug.BuildInfo{Main: debug.Module{Version: "v2.0.0"}}, true
	}))
	require.Equal(t, "(devel)", resolveVersion("", func() (*debug.BuildInfo, bool) {
		return &debug.BuildInfo{}, true
	}))
	require.Equal(t, "(devel)", resolveVersion("", func() (*debug.BuildInfo, bool) {
		return nil, false
	}))
}
