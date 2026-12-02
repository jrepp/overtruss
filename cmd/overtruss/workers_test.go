package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/jrepp/overtruss/go/scan"
	"github.com/jrepp/overtruss/internal/engine"
	"github.com/jrepp/overtruss/internal/reviewverdict"
)

// workerRegistry is a small registry covering each way the lint worker can
// account for a finding: a block truss, a rule claim, a lint ratchet, an
// observe truss, and the compile-error truss.
func workerRegistry(t *testing.T) *engine.Registry {
	t.Helper()
	lint := func(id engine.Code, mode engine.Mode, claims ...string) engine.Truss {
		p := engine.Truss{ID: id, Family: "w", Title: string(id), Rule: "r", Mode: mode,
			Points:  []engine.Point{engine.PointCI},
			Control: engine.Control{Tool: engine.ToolGolangciLint, Linters: claims}}
		switch mode {
		case engine.ModeBlock:
			p.WaiverRole = "review"
		case engine.ModeObserve:
			p.PromoteWhen = testLintClean
		case engine.ModeRatchet:
			p.Baseline, p.PromoteWhen = "baselines/w3.txt", "empty"
		case engine.ModeReview:
			t.Fatal("a lint fixture cannot run a review-only truss")
		}
		return p
	}
	return &engine.Registry{Schema: engine.RegistrySchema, Trusses: []engine.Truss{
		lint("go.w.case-001", engine.ModeBlock, "errcheck"),
		lint("go.w.case-002", engine.ModeBlock, "gosec:G401"),
		lint("go.w.case-003", engine.ModeRatchet, "wrapcheck"),
		lint("go.w.case-004", engine.ModeObserve, "mnd"),
		lint("go.w.case-005", engine.ModeBlock, typecheckLinter),
	}}
}

func workerBindings(t *testing.T) bindings {
	t.Helper()
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "baselines"), privateDirMode))
	require.NoError(t, os.WriteFile(filepath.Join(root, "baselines", "w3.txt"), []byte("# frozen\n"+
		"2 internal/a/x.go: wrapcheck: error returned from external package is unwrapped\n"+
		"1 internal/a/y.go: wrapcheck: error returned from external package is unwrapped\n"), privateFileMode))
	reg := workerRegistry(t)
	require.NoError(t, reg.ValidateErr())
	return newBindings(root, reg)
}

func TestCoverTalliesOnlyClassifiesMissingProfileAsNoProfile(t *testing.T) {
	root := t.TempDir()
	b := bindings{root: root, coverage: "missing.out"}
	_, err := b.coverTallies([]engine.Code{testCoverageTarget})
	require.ErrorIs(t, err, errNoProfile)

	notDir := filepath.Join(root, "not-a-directory")
	require.NoError(t, os.WriteFile(notDir, []byte("file"), privateFileMode))
	b.coverage = filepath.Join("not-a-directory", "coverage.out")
	_, err = b.coverTallies([]engine.Code{testCoverageTarget})
	require.Error(t, err)
	require.NotErrorIs(t, err, errNoProfile, "a path access error is not a missing profile")
}

func issue(linter, file, text string) lintIssue {
	var i lintIssue
	i.FromLinter, i.Text, i.Pos.Filename, i.Pos.Line = linter, text, file, 7
	return i
}

func outcomeFor(t *testing.T, outcomes []engine.TrussOutcome, id engine.Code) engine.TrussOutcome {
	t.Helper()
	for _, o := range outcomes {
		if o.TrussCode == id {
			return o
		}
	}
	t.Fatalf("no outcome for %s", id)
	return engine.TrussOutcome{}
}

func enforceSpec(ids ...engine.Code) engine.WorkerSpec {
	return engine.WorkerSpec{Kind: engine.WorkerGolangci, Run: engine.KindEnforce, Trusses: ids}
}

// TestLintOutcomesAttributeAndCount checks assigned claims are counted and
// findings owned by an inactive observe truss are excluded from this run.
func TestLintOutcomesAttributeAndCount(t *testing.T) {
	b := workerBindings(t)
	outcomes, err := lintOutcomes(b, enforceSpec("go.w.case-001", "go.w.case-002", "go.w.case-005"), []lintIssue{
		issue("errcheck", "internal/a/x.go", "Error return value is not checked"),
		issue("errcheck", "internal/b/y.go", "Error return value is not checked"),
		issue("mnd", "internal/a/x.go", "Magic number: 37"),
	})
	require.NoError(t, err)
	w1 := outcomeFor(t, outcomes, "go.w.case-001")
	require.Equal(t, engine.StatusViolation, w1.Status)
	require.Equal(t, 2, w1.NewCount)
	require.Equal(t, []engine.Site{{Label: testInternalA, Count: 1}, {Label: testInternalB, Count: 1}}, w1.Sites)
	require.Equal(t, engine.StatusPass, outcomeFor(t, outcomes, "go.w.case-002").Status)
	require.Equal(t, engine.StatusPass, outcomeFor(t, outcomes, "go.w.case-005").Status)
}

// A finding no truss owns fails the worker. gosec is claimed here by rule
// only, so a gosec finding for any other rule is ungoverned.
func TestLintOutcomesRejectUngovernedFindings(t *testing.T) {
	b := workerBindings(t)
	_, err := lintOutcomes(b, enforceSpec("go.w.case-001", "go.w.case-002"), []lintIssue{
		issue("gosec", "internal/a/x.go", "G204: Subprocess launched with variable"),
	})
	require.ErrorContains(t, err, "no truss governs")
	require.ErrorContains(t, err, "G204")

	outcomes, err := lintOutcomes(b, enforceSpec("go.w.case-001", "go.w.case-002"), []lintIssue{
		issue("gosec", "internal/a/x.go", "G401: Use of weak cryptographic primitive"),
	})
	require.NoError(t, err)
	require.Equal(t, 1, outcomeFor(t, outcomes, "go.w.case-002").NewCount)
}

// When the scope does not compile, golangci-lint reports nothing else. The
// compile-error truss holds, and every other truss is not_run — never a
// pass for code no linter looked at.
func TestLintOutcomesCompileErrorLeavesTheRestNotRun(t *testing.T) {
	b := workerBindings(t)
	outcomes, err := lintOutcomes(b, enforceSpec("go.w.case-001", "go.w.case-002", "go.w.case-005"), []lintIssue{
		issue(typecheckLinter, "internal/a/x.go", "undefined: undeclared"),
	})
	require.NoError(t, err)
	require.Equal(t, engine.StatusViolation, outcomeFor(t, outcomes, "go.w.case-005").Status)
	for _, id := range []engine.Code{"go.w.case-001", "go.w.case-002"} {
		o := outcomeFor(t, outcomes, id)
		require.Equal(t, engine.StatusNotRun, o.Status)
		require.Contains(t, o.Detail, "does not compile")
	}
}

// TestLintOutcomesRatchetAndAudit compares findings by frozen fingerprint:
// fixing one and adding another in the same package is still growth, and a
// repeated finding of a recorded kind is one new debt unit. Audits count all
// findings as standing debt; a missing baseline is not a clean result.
func TestLintOutcomesRatchetAndAudit(t *testing.T) {
	b := workerBindings(t)
	wrap := func(file string) lintIssue {
		return issue("wrapcheck", file, "error returned from external package is unwrapped")
	}
	atBaseline := []lintIssue{wrap("internal/a/x.go"), wrap("internal/a/x.go"), wrap("internal/a/y.go")}

	outcomes, err := lintOutcomes(b, enforceSpec("go.w.case-003"), atBaseline)
	require.NoError(t, err)
	require.Equal(t, 0, outcomes[0].NewCount, "findings that are all recorded are existing debt")
	require.Equal(t, 3, outcomes[0].ExistingCount)

	swapped := []lintIssue{wrap("internal/a/x.go"), wrap("internal/a/x.go"), wrap("internal/a/z.go")}
	outcomes, err = lintOutcomes(b, enforceSpec("go.w.case-003"), swapped)
	require.NoError(t, err)
	require.Equal(t, 1, outcomes[0].NewCount, "the finding in z.go is new although the package total is unchanged")
	require.Contains(t, outcomes[0].Detail, "internal/a/z.go")
	require.Equal(t, engine.DecisionHold, engine.Evaluate(b.reg, &engine.Result{
		Schema: engine.ResultSchema, Kind: engine.KindAudit, Outcomes: outcomes}).Decision)

	outcomes, err = lintOutcomes(b, enforceSpec("go.w.case-003"), slices.Concat(atBaseline, []lintIssue{wrap("internal/a/x.go")}))
	require.NoError(t, err)
	require.Equal(t, 1, outcomes[0].NewCount)

	audit := engine.WorkerSpec{Kind: engine.WorkerGolangci, Run: engine.KindAudit, Trusses: []engine.Code{"go.w.case-003", "go.w.case-004"}}
	outcomes, err = lintOutcomes(b, audit, slices.Concat(swapped, []lintIssue{issue("mnd", "internal/a/x.go", "Magic number: 37")}))
	require.NoError(t, err)
	require.Equal(t, 3, outcomeFor(t, outcomes, "go.w.case-003").ExistingCount)
	require.Equal(t, 1, outcomeFor(t, outcomes, "go.w.case-004").ExistingCount)

	require.NoError(t, os.Remove(filepath.Join(b.root, "baselines", "w3.txt")))
	outcomes, err = lintOutcomes(b, enforceSpec("go.w.case-003"), atBaseline)
	require.NoError(t, err)
	require.Equal(t, engine.StatusNotRun, outcomes[0].Status)
	require.Contains(t, outcomes[0].Detail, "overtruss baseline go.w.case-003")
}

func TestAuditRatchetBaselineEvidence(t *testing.T) {
	b := workerBindings(t)
	p := trussByID(b.reg, "go.w.case-003")
	found := tally{counts: map[string]int{"internal/a/x.go": 1}, sites: map[string]int{testInternalA: 1}}

	got := b.judge(engine.KindAudit, p.ID, found)
	require.Equal(t, engine.StatusViolation, got.Status)
	require.Equal(t, 1, got.ExistingCount)
	require.NotNil(t, got.RatchetBaseline)
	require.NotNil(t, got.RatchetBaseline.Entries)
	require.Equal(t, 2, *got.RatchetBaseline.Entries)
	require.Empty(t, got.RatchetBaseline.Error)

	data, err := json.Marshal(got)
	require.NoError(t, err)
	require.Contains(t, string(data), `"ratchet_baseline":{"entries":2}`)

	baselinePath := filepath.Join(b.root, filepath.FromSlash(p.Baseline))
	require.NoError(t, os.WriteFile(baselinePath, nil, privateFileMode))
	clean := b.judge(engine.KindAudit, p.ID, tally{})
	require.Equal(t, engine.StatusPass, clean.Status)
	require.Zero(t, clean.ExistingCount)
	require.NotNil(t, clean.RatchetBaseline)
	require.NotNil(t, clean.RatchetBaseline.Entries)
	require.Zero(t, *clean.RatchetBaseline.Entries, "a readable empty baseline is measured zero")

	require.NoError(t, os.Remove(baselinePath))
	unreadable := b.judge(engine.KindAudit, p.ID, tally{})
	require.Equal(t, engine.StatusPass, unreadable.Status, "baseline access does not change audit tally status")
	require.Zero(t, unreadable.ExistingCount)
	require.NotNil(t, unreadable.RatchetBaseline)
	require.Nil(t, unreadable.RatchetBaseline.Entries)
	require.NotEmpty(t, unreadable.RatchetBaseline.Error)
	data, err = json.Marshal(unreadable)
	require.NoError(t, err)
	require.Contains(t, string(data), `"ratchet_baseline":{"error":`)
}

// A scan truss counts the tree the bindings point at, through its include
// paths, and its key names the package the finding sits in.
func TestScanTalliesAndSites(t *testing.T) {
	root := t.TempDir()
	write := func(rel, src string) {
		t.Helper()
		require.NoError(t, os.MkdirAll(filepath.Dir(filepath.Join(root, rel)), privateDirMode))
		require.NoError(t, os.WriteFile(filepath.Join(root, rel), []byte(src), privateFileMode))
	}
	write("cmd/app/hub.go", "package main\nfunc run() { go work(); panic(\"x\") }\n")
	write("cmd/app/other.go", "package main\nfunc other() { go work() }\n")
	write("internal/a/a.go", "package a\nfunc A() { go work() }\n")
	scanTruss := func(id engine.Code, check string, include ...string) engine.Truss {
		return engine.Truss{ID: id, Family: "s", Title: string(id), Rule: "r", Mode: engine.ModeObserve, PromoteWhen: testLintClean,
			Points: []engine.Point{engine.PointCI}, Control: engine.Control{Tool: engine.ToolScan, Check: check, Include: include}}
	}
	reg := &engine.Registry{Schema: engine.RegistrySchema, Trusses: []engine.Truss{
		scanTruss("go.s.case-001", "go-statements", "cmd/app/hub*.go", "internal/"),
		scanTruss("go.s.case-002", "panics"),
		scanTruss("go.s.case-003", "no-such-check"),
	}}
	b := newBindings(root, reg)
	tallies, err := b.scanTallies([]engine.Code{"go.s.case-001", "go.s.case-002"})
	require.NoError(t, err)
	require.Equal(t, map[string]int{"cmd/app/hub.go": 1, "internal/a/a.go": 1}, tallies["go.s.case-001"].counts, "other.go is outside the include paths")
	require.Equal(t, map[string]int{testPackageApp: 1, testInternalA: 1}, tallies["go.s.case-001"].sites)
	require.Equal(t, 1, tallies["go.s.case-002"].total())

	_, err = b.scanTallies([]engine.Code{"go.s.case-003"})
	require.ErrorContains(t, err, "unknown check")
}

// TestScanTalliesDeriveSitesFromFindingPaths injects a path that Windows
// cannot represent as a filename, verifying attribution uses Finding.Path.
func TestScanTalliesDeriveSitesFromFindingPaths(t *testing.T) {
	root := t.TempDir()
	write := func(rel, src string) {
		t.Helper()
		file := filepath.Join(root, rel)
		require.NoError(t, os.MkdirAll(filepath.Dir(file), privateDirMode))
		require.NoError(t, os.WriteFile(file, []byte(src), privateFileMode))
	}
	write(moduleManifestFile, "module example.test/m\n\ngo 1.27.0\n")
	write("internal/pkg.go/file.go", "package pkg\nfunc run() { go run() }\n")
	write("internal/dep/dep.go", "package dep\nfunc D() {}\n")
	for i := range scan.PackageFileLimit + 1 {
		write(fmt.Sprintf("internal/files.go/f%03d.go", i), "package files\n")
	}

	scanTruss := func(id engine.Code, check string) engine.Truss {
		return engine.Truss{ID: id, Family: "s", Title: string(id), Rule: "r", Mode: engine.ModeObserve,
			Points: []engine.Point{engine.PointCI}, Control: engine.Control{Tool: engine.ToolScan, Check: check}, PromoteWhen: testLintClean}
	}
	reg := &engine.Registry{Schema: engine.RegistrySchema, Trusses: []engine.Truss{
		scanTruss("go.s.case-001", "go-statements"), scanTruss("go.s.case-002", "import-edges"), scanTruss("go.s.case-003", "package-files"),
	}}
	tree, err := scan.Scan(root, "")
	require.NoError(t, err)
	tree.Files["internal/foo -> bar/edge.go"] = scan.FileFacts{
		Package: "foo", Imports: []string{"example.test/m/internal/dep"},
	}
	b := newBindings(root, reg)
	b.tree = func() (*scan.Tree, error) { return tree, nil }
	tallies, err := b.scanTallies([]engine.Code{"go.s.case-001", "go.s.case-002", "go.s.case-003"})
	require.NoError(t, err)

	require.Equal(t, map[string]int{"internal/pkg.go": 1}, tallies["go.s.case-001"].sites,
		"file findings use their containing package directory, even when it ends in .go")
	require.Equal(t, map[string]int{"internal/foo -> bar": 1}, tallies["go.s.case-002"].sites,
		"import-edge findings use their importer path, not a split of the rendered edge")
	require.Equal(t, map[string]int{"internal/files.go": scan.PackageFileLimit + 1}, tallies["go.s.case-003"].sites,
		"package-file debt is attributed to the directory itself")
	require.Equal(t, "internal/foo -> bar", tallies["go.s.case-002"].lines[0].Path)
	require.Equal(t, "internal/files.go", tallies["go.s.case-003"].lines[0].Path)
}

func TestReviewStatus(t *testing.T) {
	in := reviewInputs{System: testReviewSystem, PR: "7", Head: testHeadSHA}
	at := func(head string, tier reviewverdict.Tier, outcome reviewverdict.Outcome) reviewverdict.Verdict {
		return reviewverdict.Verdict{System: testReviewSystem, PR: "7", HeadSHA: head, Tier: tier, ReviewerSession: string(tier), Outcome: outcome}
	}
	cases := []struct {
		name     string
		verdicts []reviewverdict.Verdict
		want     engine.OutcomeStatus
	}{
		{"no verdicts", nil, engine.StatusNotRun},
		{"gate verdict at another head", []reviewverdict.Verdict{at("old", reviewverdict.TierGate, reviewverdict.OutcomeNonBlocking)}, engine.StatusNotRun},
		{"triage alone never unlocks", []reviewverdict.Verdict{at(testHeadSHA, reviewverdict.TierTriage, reviewverdict.OutcomeNonBlocking)}, engine.StatusViolation},
		{"blocking gate verdict", []reviewverdict.Verdict{at(testHeadSHA, reviewverdict.TierGate, reviewverdict.OutcomeBlocking)}, engine.StatusViolation},
		{"gate verdict at the head", []reviewverdict.Verdict{at(testHeadSHA, reviewverdict.TierGate, reviewverdict.OutcomeNonBlocking)}, engine.StatusPass},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, _ := reviewStatus(tc.verdicts, in)
			require.Equal(t, tc.want, got)
		})
	}
}

func TestReadVerdictsRejectsImportedSelfAuthoredGate(t *testing.T) {
	verdict := reviewverdict.Verdict{
		System:             testReviewSystem,
		PR:                 "7",
		HeadSHA:            testHeadSHA,
		Tier:               reviewverdict.TierGate,
		ReviewerSession:    "review-session",
		HeadAuthorSessions: []string{"review-session"},
		Outcome:            reviewverdict.OutcomeNonBlocking,
		CreatedAt:          time.Date(2026, 11, 18, 0, 30, 0, 0, time.UTC),
	}
	raw, err := json.Marshal([]reviewverdict.Verdict{verdict})
	require.NoError(t, err)
	file := filepath.Join(t.TempDir(), "verdicts.json")
	require.NoError(t, os.WriteFile(file, raw, 0o600))
	_, err = readVerdicts(file)
	require.ErrorIs(t, err, reviewverdict.ErrSelfGate)
}

// freeze writes what a control counted, and the gate reads it back: debt
// that was just frozen is not new.
func TestWriteBaselineIsWhatTheGateReads(t *testing.T) {
	b := workerBindings(t)
	var found tally
	found.add("internal/a/x.go: mnd: Magic number: #", "internal/a/x.go", "")
	found.add("internal/a/x.go: mnd: Magic number: #", "internal/a/x.go", "")
	found.add("internal/b/y.go: mnd: Magic number: #", "internal/b/y.go", "")

	p := trussByID(b.reg, "go.w.case-004")
	file, err := writeBaseline(b.root, p, found, "abc123", nil)
	require.NoError(t, err)
	require.Equal(t, "truss/baselines/go.w.case-004.txt", file, "a truss with no baseline yet gets the conventional path")
	base, err := readBaseline(b.root, file)
	require.NoError(t, err)
	require.Equal(t, engine.Baseline(found.counts), base)
	grown, existing := base.Split(found.counts)
	require.Equal(t, []int{0, 3}, []int{grown, existing})

	_, err = b.wholeTallies(t.Context(), []engine.Code{"TR-NOPE"})
	require.ErrorContains(t, err, "not in the registry")
}
