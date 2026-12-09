package main

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jrepp/overtruss/go/scan"
	"github.com/jrepp/overtruss/internal/engine"
	"github.com/jrepp/overtruss/truss"
)

func builtinRegistry(t *testing.T) *engine.Registry {
	t.Helper()
	reg, err := engine.ParseRegistry(truss.DefaultRegistry())
	if err != nil {
		t.Fatalf("the built-in registry does not load: %v", err)
	}
	return reg
}

// The registry compiled into the binary is the checked-in one.
func TestBuiltinRegistryIsTheCheckedInRegistry(t *testing.T) {
	onDisk, err := engine.LoadRegistry(filepath.Join("..", "..", registryDefault))
	if err != nil {
		t.Fatal(err)
	}
	if got := builtinRegistry(t).Digest; got != onDisk.Digest {
		t.Fatalf("built-in digest %s, checked-in %s", got, onDisk.Digest)
	}
}

func TestResolveRegistry(t *testing.T) {
	root := t.TempDir()
	inRoot := func(file string) string { return filepath.Join(root, file) }

	src, err := resolveRegistry("", inRoot)
	if err != nil || !src.builtin {
		t.Fatalf("a repository with no registry should get the built-in: %+v %v", src, err)
	}
	if _, err := resolveRegistry("missing.yml", inRoot); err == nil {
		t.Fatal("a named registry that does not exist fell back instead of failing")
	}
	if err := os.MkdirAll(filepath.Join(root, "truss"), privateDirMode); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(inRoot(registryDefault), truss.DefaultRegistry(), privateFileMode); err != nil {
		t.Fatal(err)
	}
	src, err = resolveRegistry("", inRoot)
	if err != nil || src.builtin || src.label != inRoot(registryDefault) {
		t.Fatalf("a repository's own registry should win: %+v %v", src, err)
	}
}

func TestResolveRegistryDoesNotFallbackOnInvalidDefaultPath(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "truss"), []byte("not a directory"), privateFileMode); err != nil {
		t.Fatal(err)
	}
	inRoot := func(file string) string { return filepath.Join(root, file) }
	src, err := resolveRegistry("", inRoot)
	if err == nil {
		t.Fatalf("resolveRegistry() fell back to %q after the repository registry path failed: %+v", src.label, src)
	}
}

// Every truss the built-in registry cannot run elsewhere is excluded with a
// reason: the ones that need a rule configured under their name, or whose
// scope names this repository's paths. Everything else travels.
func TestRepositoryBoundCoversRuleClaimsAndScopedChecks(t *testing.T) {
	reg := builtinRegistry(t)
	bound := repositoryBound(reg)
	for i := range reg.Trusses {
		p := &reg.Trusses[i]
		_, excluded := bound[p.ID]
		needsRepo := len(p.Control.Include) > 0 || p.ID == "go.architecture.declared-import-edges" || p.ID == "go.governance.record-suppressions"
		for _, claim := range p.Control.Linters {
			needsRepo = needsRepo || strings.Contains(claim, ":")
		}
		if want := needsRepo && p.Mechanical(); excluded != want {
			t.Errorf("%s: excluded=%v, want %v", p.ID, excluded, want)
		}
	}
	if len(bound) == 0 {
		t.Fatal("no truss is repository-bound; the check proves nothing")
	}
}

// TestWriteAuditReport verifies block findings sort before ratcheted findings
// even when the latter have larger counts.
func TestWriteAuditReport(t *testing.T) {
	reg := builtinRegistry(t)
	res := &engine.Result{
		Schema: engine.ResultSchema, RegistryDigest: reg.Digest, HeadCommit: "0123456789abcdef", TreeDirty: true,
		Kind: engine.KindAudit, Scope: engine.Scope{Whole: true},
		Outcomes: []engine.TrussOutcome{
			{TrussCode: "go.errors.wrap-at-boundaries", Status: engine.StatusViolation, ExistingCount: 40,
				Sites:  []engine.Site{{Label: "a", Count: 1}, {Label: "b\nsub", Count: 30}, {Label: "c", Count: 4}, {Label: "d", Count: 3}, {Label: "e", Count: 2}},
				Detail: "b\nsub/x.go:3 first sample; b/y.go:9 second sample"},
			{TrussCode: "go.errors.check-returned-errors", Status: engine.StatusViolation, ExistingCount: 2, Sites: []engine.Site{{Label: "a", Count: 2}}},
			{TrussCode: "go.correctness.staticcheck-diagnostics", Status: engine.StatusPass},
			{TrussCode: "go.correctness.duration-arithmetic", Status: engine.StatusNotRun, Detail: "worker failed:\n\tboom"},
			{TrussCode: "go.correctness.safe-slice-and-address-construction", Status: engine.StatusNotRun, Detail: "worker failed: boom"},
		},
		Excluded: []engine.Exclusion{{TrussCode: testSuppressions, Reason: "bound"}, {TrussCode: "go.determinism.injected-clock", Reason: "bound"}},
	}
	var out bytes.Buffer
	writeAuditReport(&out, reg, res, auditContext{root: testRepoRoot, registry: "built-in default"})
	got := out.String()
	for _, want := range []string{
		"truss audit: /repo",
		"0123456789ab plus uncommitted changes",
		"built-in default, ",
		"5 audited: 2 with findings, 1 clean, 2 not run; 2 not available here",
		`where: "b\nsub" 30, c 4, d 3, e 2, +1 other site`,
		`e.g.:  "b\nsub/x.go:3 first sample"` + "\n",
		"CLEAN (1)\n  go.correctness.staticcheck-diagnostics",
		"NOT RUN (2): the inventory is incomplete\n  worker failed: boom\n    go.correctness.duration-arithmetic\n    go.correctness.safe-slice-and-address-construction",
		"NOT AVAILABLE HERE (2)",
		"  bound\n    go.governance.record-suppressions go.determinism.injected-clock",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("report lacks %q:\n%s", want, got)
		}
	}
	if strings.Index(got, "go.errors.check-returned-errors") > strings.Index(got, "go.errors.wrap-at-boundaries") {
		t.Errorf("block findings should come first:\n%s", got)
	}
	if strings.Contains(got, "artifact:") {
		t.Errorf("no artifact was written, but the report names one:\n%s", got)
	}
}

func TestTopSitesNamesOmittedLocations(t *testing.T) {
	sites := []engine.Site{
		{Label: "a ", Count: 6}, {Label: "b", Count: 5}, {Label: "c", Count: 4},
		{Label: "d", Count: 3}, {Label: "e", Count: 2}, {Label: "f", Count: 1}, {Label: "g", Count: 1},
	}
	if got, want := topSites(sites), `"a " 6, b 5, c 4, d 3, +3 other sites`; got != want {
		t.Fatalf("topSites() = %q, want %q", got, want)
	}
}

func TestWriteAuditReportFormatsPackageFilesByControl(t *testing.T) {
	base := builtinRegistry(t)
	packageFiles := *trussByID(base, "go.architecture.package-file-limit")
	packageFiles.ID = testTruss009
	packageFiles.Family = "t"
	packageFiles.Title = "Custom package file count"
	packageFiles.Mode = engine.ModeRatchet
	packageFiles.Baseline = "truss/baselines/custom-package-file-count.txt"

	tests := []struct {
		name      string
		trussID   engine.Code
		configure func(*engine.Registry)
		want      []string
		wantNot   []string
	}{
		{
			name:    "custom truss code with package-files control",
			trussID: testTruss009,
			configure: func(reg *engine.Registry) {
				reg.Trusses = append(reg.Trusses, packageFiles)
			},
			want: []string{
				"922 files / 9 packages",
				"go.t.case-009 ratchet  Custom package file count",
				"where: cmd/sample 346, agfworkspace 169, coordinator 133, internal/mcpserver 63, +5 other packages",
			},
			wantNot: []string{"where: cmd/sample 346, agfworkspace 169, coordinator 133, internal/mcpserver 63, +5 other sites"},
		},
		{
			name:    "go.architecture.package-file-limit reused by a different control",
			trussID: "go.architecture.package-file-limit",
			configure: func(reg *engine.Registry) {
				trussByID(reg, "go.architecture.package-file-limit").Control.Check = "go-statements"
			},
			want: []string{
				"922",
				"go.architecture.package-file-limit block    No god packages",
				"where: cmd/sample 346, agfworkspace 169, coordinator 133, internal/mcpserver 63, +5 other sites",
			},
			wantNot: []string{"922 files / 9 packages", "+5 other packages"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reg := builtinRegistry(t)
			tt.configure(reg)
			res := &engine.Result{
				RegistryDigest: reg.Digest,
				Kind:           engine.KindAudit,
				Scope:          engine.Scope{Whole: true},
				Outcomes: []engine.TrussOutcome{{
					TrussCode: tt.trussID, Status: engine.StatusViolation, ExistingCount: 922,
					Sites: []engine.Site{
						{Label: "agfworkspace", Count: 169}, {Label: "cmd/sample", Count: 346},
						{Label: "coordination", Count: 56}, {Label: "coordinator", Count: 133},
						{Label: "hub-plugins/sample-coord", Count: 25}, {Label: "internal/hubservice", Count: 58},
						{Label: "internal/hubui", Count: 29}, {Label: "internal/hubui/view", Count: 43},
						{Label: "internal/mcpserver", Count: 63},
					},
				}},
			}
			var out bytes.Buffer
			writeAuditReport(&out, reg, res, auditContext{root: testRepoRoot, registry: "built-in default"})
			got := out.String()
			for _, want := range tt.want {
				if !strings.Contains(got, want) {
					t.Errorf("report lacks %q:\n%s", want, got)
				}
			}
			for _, want := range tt.wantNot {
				if strings.Contains(got, want) {
					t.Errorf("report unexpectedly contains %q:\n%s", want, got)
				}
			}
		})
	}
}

func TestWriteAuditReportShowsBoundedCoverageScopeForCleanOutcome(t *testing.T) {
	reg := builtinRegistry(t)
	res := &engine.Result{
		RegistryDigest: reg.Digest,
		Kind:           engine.KindAudit,
		Scope:          engine.Scope{Whole: true},
		Outcomes: []engine.TrussOutcome{{
			TrussCode: testCoverageTarget, Status: engine.StatusPass,
			CoverageScope: &engine.CoverageScope{
				Packages: []string{"example/a", "example/b", "example/c", "example/d", "example/e", testExampleF, "example/g", "example/h"},
				Missing:  []string{"example/missing-a", "example/missing-b", "example/missing-c", "example/missing-d", "example/missing-e", testMissingF, "example/missing-g"},
				Detail:   "profile was collected for a subset",
			},
		}},
	}
	var out bytes.Buffer
	writeAuditReport(&out, reg, res, auditContext{root: testRepoRoot, registry: "local"})
	got := out.String()
	for _, want := range []string{
		"COVERAGE PROFILE SCOPE",
		"go.testing.package-coverage-target (clean): partial profile; 8 package(s) represented",
		"packages: example/a, example/b, example/c, example/d, example/e, +3 more",
		"missing active package(s) (7): example/missing-a, example/missing-b, example/missing-c, example/missing-d, example/missing-e, +2 more",
		"detail: profile was collected for a subset",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("report lacks %q:\n%s", want, got)
		}
	}
	for _, omitted := range []string{testExampleF, testMissingF} {
		if strings.Contains(got, omitted) {
			t.Errorf("human report includes omitted package %q:\n%s", omitted, got)
		}
	}
}

func TestPrintPlanShowsBoundedCoverageScopeAndKeepsJSONDetails(t *testing.T) {
	scope := &engine.CoverageScope{
		Targets:  []string{"./example\nsub/..."},
		Packages: []string{"example/a", "example/b", "example/c", "example/d", "example/e", testExampleF, "example/g", "example/h"},
		Missing:  []string{"example/missing-a", "example/missing-b", "example/missing-c", "example/missing-d", "example/missing-e", testMissingF, "example/missing-g"},
		Detail:   "profile was collected for a subset",
	}
	plan := &engine.Plan{Groups: []engine.RemediationGroup{{
		Key: "burn-go.testing.package-coverage-target", TrussCode: testCoverageTarget, Phase: "burn", Title: "Improve measured coverage",
		CoverageScope: scope,
	}}}
	var out bytes.Buffer
	printPlan(&out, plan)
	got := out.String()
	for _, want := range []string{
		`coverage: partial profile; 8 package(s) represented; requested targets: "./example\nsub/..."`,
		"packages: example/a, example/b, example/c, example/d, example/e, +3 more",
		"missing active package(s) (7): example/missing-a, example/missing-b, example/missing-c, example/missing-d, example/missing-e, +2 more",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("plan lacks %q:\n%s", want, got)
		}
	}
	var jsonOut bytes.Buffer
	if err := emitJSON(&jsonOut, "", plan); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(jsonOut.String(), "example/missing-g") {
		t.Fatalf("JSON lost full coverage details: %s", jsonOut.String())
	}
}

func TestToolFailureNamesTheCause(t *testing.T) {
	crash := "level=warning noise\npanic: file requires newer Go version go1.27\n\ngoroutine 1 [running]:\n\tstack.go:1 +0x28\nError: exit status 2\n"
	if got := toolFailure(crash); got != "panic: file requires newer Go version go1.27" {
		t.Errorf("got %q", got)
	}
	if got := toolFailure("one\n\ttwo  three\n"); got != "one two three" {
		t.Errorf("without a cause the tail is flattened: got %q", got)
	}
}

func TestFindingsUnder(t *testing.T) {
	rows := []scan.Finding{
		{Path: testInternalA, Text: "internal/a -> internal/b (1)"},
		{Path: "internal/a/file.go", Text: "internal/a/file.go:4 panic"},
		{Path: "internal/a copy/file.go", Text: "internal/a copy/file.go:6 panic"},
		{Path: "internal/a:copy/file.go", Text: "internal/a:copy/file.go:1 panic"},
	}
	cases := []struct {
		name  string
		under []resolvedPath
		want  []scan.Finding
	}{
		{"no filter", nil, rows},
		{"repository root", []resolvedPath{{Path: ".", IsDir: true}}, rows},
		{"package and descendants", []resolvedPath{{Path: testInternalA, IsDir: true}}, rows[:2]},
		{"exact file", []resolvedPath{{Path: rows[1].Path}}, rows[1:2]},
		{"overlapping operands", []resolvedPath{{Path: rows[1].Path}, {Path: testInternalA, IsDir: true}}, rows[:2]},
	}
	for _, tc := range cases {
		if got := findingsUnder(rows, tc.under); !slices.Equal(got, tc.want) {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestAuditReportsFailedTextOutputAfterSavingEvidence(t *testing.T) {
	root := t.TempDir()
	registry := `schema: truss-registry/v1
trusses:
  - code: go.t.case-001
    family: t
    title: No panics
    rule: Return errors
    mode: block
    fix: Return an error
    waiver_role: ops
    points: [ci]
    control: {tool: scan, check: panics}
`
	regPath := filepath.Join(root, testRegistryFile)
	if err := os.WriteFile(regPath, []byte(registry), privateFileMode); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, moduleManifestFile), []byte("module example.test/audit\n\ngo 1.24\n"), privateFileMode); err != nil {
		t.Fatal(err)
	}
	readOnly, err := os.Open(regPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = readOnly.Close() })
	var stderr bytes.Buffer
	code := auditCmd(t.Context(), readOnly, &stderr, []string{flagRoot, root, flagRegistry, regPath, flagOut, "audit.json"})
	if code != 2 || !strings.Contains(stderr.String(), "write audit report") {
		t.Fatalf("audit exit = %d, stderr = %q", code, stderr.String())
	}
	res, ok := readResult(filepath.Join(root, "audit.json"))
	if !ok || res.Kind != engine.KindAudit || len(res.Outcomes) != 1 || res.Outcomes[0].Status != engine.StatusPass {
		t.Fatalf("saved audit = %+v, readable = %v", res, ok)
	}
}

func TestFindingLinePreservesOneRowPerResult(t *testing.T) {
	for _, tc := range []struct{ text, want string }{
		{"pkg/file.go:12 panic", "pkg/file.go:12 panic"},
		{"pkg\n9 unrelated (21)", `"pkg\n9 unrelated (21)"`},
		{"pkg/file.go:12 first\r\nsecond", `"pkg/file.go:12 first\r\nsecond"`},
		{"pkg\rfile.go:12 panic", `"pkg\rfile.go:12 panic"`},
	} {
		if got := reportField(tc.text); got != tc.want {
			t.Errorf("reportField(%q) = %q, want %q", tc.text, got, tc.want)
		}
	}
}
