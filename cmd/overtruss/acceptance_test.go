package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	"github.com/jrepp/overtruss/go/reach"
	"github.com/jrepp/overtruss/go/scan"
	"github.com/jrepp/overtruss/go/typed"
	"github.com/jrepp/overtruss/internal/engine"
	"github.com/jrepp/overtruss/internal/limits"
)

// acceptanceIndexPath and related values describe the truss acceptance matrix.
// go/acceptance.yml is the index: one case per registry truss, each with code
// the truss must reject and code it must accept. TestAcceptanceIndexCoversEveryTruss
// keeps the index complete; TestTrussAcceptance executes it through the gate's
// workers, one parallel subtest per truss.
const (
	acceptanceIndexPath = "go/acceptance.yml"
	acceptanceSchema    = "truss-acceptance/v1"
	acceptanceEnv       = "OVERTRUSS_ACCEPTANCE"
)

// The case kinds of the acceptance index.
const (
	caseLint        = "lint"
	caseScan        = "scan"
	caseTyped       = "typed"
	caseReview      = "review"
	caseCoverage    = "coverage"
	caseUnvalidated = "unvalidated"
)

type acceptanceIndex struct {
	Language string           `yaml:"language"`
	Schema   string           `yaml:"schema"`
	Fixtures string           `yaml:"fixtures"`
	Cases    []acceptanceCase `yaml:"cases"`
}

type regressionCase struct {
	Name   string        `yaml:"name"`
	Count  int           `yaml:"count"`
	Limits limits.Config `yaml:"limits,omitempty"`
}

type acceptanceCase struct {
	Regressions []regressionCase `yaml:"regressions,omitempty"`
	expected    int
	limits      limits.Config
	Truss       engine.Code `yaml:"truss"`
	Kind        string      `yaml:"kind"`
	Negative    string      `yaml:"negative,omitempty"`
	Positive    string      `yaml:"positive,omitempty"`
	Generate    string      `yaml:"generate,omitempty"`
	Reason      string      `yaml:"reason,omitempty"`
	// Measurement records the web index's exact negative count; the other
	// indexes derive it from the negative fixture's findings.txt.
	Measurement int `yaml:"measurement,omitempty"`
}

func loadAcceptanceIndex(t *testing.T) acceptanceIndex {
	t.Helper()
	return readAcceptanceIndex(t, acceptanceIndexPath, "go")
}

func readAcceptanceIndex(t *testing.T, path, language string) acceptanceIndex {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(repoRoot, path))
	require.NoError(t, err)
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var idx acceptanceIndex
	require.NoError(t, dec.Decode(&idx))
	require.Equal(t, acceptanceSchema, idx.Schema)
	require.Equal(t, language, idx.Language)
	require.NotEmpty(t, idx.Fixtures)
	return idx
}

// wantCaseKind is the acceptance kind a truss's control calls for.
func wantCaseKind(p engine.Truss) string {
	switch {
	case p.Planned != "":
		return caseUnvalidated
	case p.Mode == engine.ModeReview:
		return caseReview
	case p.Control.Tool == engine.ToolCoverage:
		return caseCoverage
	case p.Control.Tool == engine.ToolScan:
		return caseScan
	case p.Control.Tool == engine.ToolGoAnalysis:
		return caseTyped
	default:
		return caseLint
	}
}

// The index has exactly one case per truss, of the kind the truss's
// control calls for, and everything a case names exists. A truss added to
// the registry without an acceptance case fails here.
func TestAcceptanceIndexCoversEveryTruss(t *testing.T) {
	reg := loadRepoRegistry(t)
	idx := loadAcceptanceIndex(t)

	cases := map[engine.Code]acceptanceCase{}
	for _, c := range idx.Cases {
		require.Truef(t, strings.HasPrefix(string(c.Truss), idx.Language+"."), "%s is outside the %s acceptance suite", c.Truss, idx.Language)
		_, dup := cases[c.Truss]
		require.Falsef(t, dup, "%s has more than one acceptance case", c.Truss)
		cases[c.Truss] = c
	}
	known := map[engine.Code]bool{}
	for _, p := range reg.Trusses {
		known[p.ID] = true
		c, ok := cases[p.ID]
		require.Truef(t, ok, "%s has no acceptance case in %s", p.ID, acceptanceIndexPath)
		validateRegressions(t, idx.Fixtures, c)
		require.Equalf(t, wantCaseKind(p), c.Kind, "%s: acceptance kind does not match its control", p.ID)
		fixture := func(rel string) string { return filepath.Join(repoRoot, idx.Fixtures, filepath.FromSlash(rel)) }
		switch c.Kind {
		case caseLint, caseTyped:
			require.DirExistsf(t, fixture(c.Negative), "%s negative fixture", p.ID)
			require.DirExistsf(t, fixture(c.Positive), "%s positive fixture", p.ID)
		case caseScan:
			if c.Generate != "" {
				require.Equalf(t, p.Control.Check, c.Generate, "%s: generated fixture is for another check", p.ID)
				break
			}
			require.DirExistsf(t, fixture(c.Negative), "%s negative fixture", p.ID)
			require.DirExistsf(t, fixture(c.Positive), "%s positive fixture", p.ID)
		case caseCoverage:
			require.FileExistsf(t, fixture(c.Negative), "%s negative profile", p.ID)
			require.FileExistsf(t, fixture(c.Positive), "%s positive profile", p.ID)
		case caseReview:
			require.FileExistsf(t, fixture(c.Negative), "%s negative verdicts", p.ID)
			require.FileExistsf(t, fixture(c.Positive), "%s positive verdicts", p.ID)
		case caseUnvalidated:
			t.Fatalf("%s needs executable Go acceptance evidence", p.ID)
		}
	}
	regressionDirs, err := filepath.Glob(filepath.Join(repoRoot, idx.Fixtures, "*", "regressions"))
	require.NoError(t, err)
	for _, dir := range regressionDirs {
		id := engine.Code(filepath.Base(filepath.Dir(dir)))
		require.Contains(t, cases, id, "regression fixtures belong to an unregistered truss")
	}

	for id := range cases {
		require.Truef(t, known[id], "acceptance case for %s, which is not in the registry", id)
	}
}

// requireAcceptanceTools skips the matrix when its tools are missing, unless
// the run was asked to prove the matrix: then a missing tool is a failure,
// so a lint job cannot pass by not running it.
func requireAcceptanceTools(t *testing.T) {
	t.Helper()
	for _, tool := range []string{"golangci-lint", "go"} {
		if _, err := exec.LookPath(tool); err != nil {
			if os.Getenv(acceptanceEnv) != "" {
				t.Fatalf("%s is set but %s is not on PATH: %v", acceptanceEnv, tool, err)
			}
			t.Skipf("%s is not on PATH; set %s=1 where the matrix must run", tool, acceptanceEnv)
		}
	}
}

// acceptanceEvidence is what the shared tool runs produced. Every lint and
// typed case reads it; no case runs a tool of its own.
type acceptanceEvidence struct {
	b        bindings
	fixtures string
	issues   []lintIssue
	typed    []typed.Finding
	reach    reach.Report
}

// gatherEvidence runs the lint worker and the typed worker over every
// fixture package they own, concurrently. A package that does not compile
// silences every other linter in its run, so the compile-error case gets a
// run of its own.
func gatherEvidence(t *testing.T, reg *engine.Registry, idx acceptanceIndex) acceptanceEvidence {
	t.Helper()
	root, err := filepath.Abs(repoRoot)
	require.NoError(t, err)
	ev := acceptanceEvidence{fixtures: idx.Fixtures, b: newBindings(root, reg)}

	var shared, isolated lintGroup
	var typedTargets, reachTargets []string
	for _, c := range idx.measuredCases() {
		targets := []string{"./" + idx.Fixtures + "/" + c.Negative + "/...", "./" + idx.Fixtures + "/" + c.Positive + "/..."}
		switch c.Kind {
		case caseLint:
			group := &shared
			if owner, _ := ev.b.claims.Attribute(typecheckLinter, ""); owner == c.Truss {
				group = &isolated
			}
			group.trusses = append(group.trusses, c.Truss)
			group.targets = append(group.targets, targets...)
		case caseTyped:
			if reach.Known(trussByID(reg, c.Truss).Control.Check) {
				reachTargets = append(reachTargets, targets...)
				break
			}
			typedTargets = append(typedTargets, targets...)
		}
	}

	var wg sync.WaitGroup
	var sharedIssues, isolatedIssues []lintIssue
	var sharedErr, isolatedErr, typedErr, reachErr error
	wg.Go(func() {
		if len(reachTargets) > 0 {
			ev.reach, reachErr = reach.Analyze(t.Context(), root, reachTargets, reach.Options{})
		}
	})
	wg.Go(func() {
		if len(shared.targets) > 0 {
			sharedIssues, sharedErr = lintIssues(t.Context(), root, os.Environ(), engine.LintersFor(reg, shared.trusses), shared.targets)
		}
	})
	wg.Go(func() {
		if len(isolated.targets) > 0 {
			isolatedIssues, isolatedErr = lintIssues(t.Context(), root, os.Environ(), engine.LintersFor(reg, isolated.trusses), isolated.targets)
		}
	})
	wg.Go(func() {
		if len(typedTargets) == 0 {
			return
		}
		pkgs, loadErr := typed.Load(t.Context(), root, typedTargets)
		if loadErr != nil {
			typedErr = loadErr
			return
		}
		ev.typed, typedErr = typed.Run(pkgs, typed.Checks())
	})
	wg.Wait()
	require.NoError(t, sharedErr, "the lint worker must run over the fixtures")
	require.NoError(t, isolatedErr, "the lint worker must run over the compile-error fixture")
	require.NoError(t, typedErr, "the typed worker must load the fixtures")
	require.NoError(t, reachErr, "the reachability analysis must load the fixtures")
	require.Empty(t, compileErrors(sharedIssues), "a fixture outside the compile-error case does not compile")
	ev.issues = slices.Concat(sharedIssues, isolatedIssues)
	return ev
}

// reachFindings returns what the reachability analysis found for a check,
// and nothing for a check that is not its own.
func (ev acceptanceEvidence) reachFindings(check string) []reach.Finding {
	switch check {
	case reach.CheckUnreachable:
		return ev.reach.Unreachable
	case reach.CheckUntested:
		return ev.reach.Untested
	}
	return nil
}

// lintGroup is one golangci-lint run over a set of fixture packages.
type lintGroup struct {
	trusses []engine.Code
	targets []string
}

// under reports the findings in one fixture directory.
func (ev acceptanceEvidence) under(dir string) []lintIssue {
	prefix := ev.fixtures + "/" + dir + "/"
	var out []lintIssue
	for _, issue := range ev.issues {
		if strings.HasPrefix(filepath.ToSlash(issue.Pos.Filename), prefix) {
			out = append(out, issue)
		}
	}
	return out
}

// decide gates one truss's outcome alone. An audit-kind result is judged
// truss by truss, whatever the mode, so the verdict is this truss's.
func decide(reg *engine.Registry, point engine.Point, kind engine.RunKind, out engine.TrussOutcome) engine.TrussDecision {
	verdict := engine.Evaluate(reg, &engine.Result{Schema: engine.ResultSchema, RegistryDigest: reg.Digest,
		Point: point, Kind: kind, Outcomes: []engine.TrussOutcome{out}})
	for _, pd := range verdict.Trusses {
		if pd.TrussCode == out.TrussCode {
			return pd
		}
	}
	return engine.TrussDecision{}
}

func TestTrussAcceptance(t *testing.T) {
	t.Parallel()
	requireAcceptanceTools(t)
	reg := loadRepoRegistry(t)
	idx := loadAcceptanceIndex(t)
	wanted := os.Getenv("OVERTRUSS_REGRESSION_CODE")
	if wanted != "" {
		idx.Cases = slices.DeleteFunc(idx.Cases, func(c acceptanceCase) bool { return string(c.Truss) != wanted })
		require.Lenf(t, idx.Cases, 1, "unknown regression truss %q", wanted)
	}
	ev := gatherEvidence(t, reg, idx)
	if wanted == "" {
		t.Run("manual", func(t *testing.T) { checkManual(t, ev, idx) })
	}
	for _, c := range idx.Cases {
		t.Run(string(c.Truss), func(t *testing.T) {
			t.Parallel()
			p := trussByID(reg, c.Truss)
			require.NotEmpty(t, p.ID, "case names a truss the registry does not define")
			runAcceptance(t, ev, p, c)
			for _, r := range c.Regressions {
				t.Run(r.Name, func(t *testing.T) { runAcceptance(t, ev, p, c.regression(r)) })
			}
			if c.Truss == layeredImportsCode {
				t.Run("consumer-rule-configuration", testConsumerRuleConfiguration)
			}
		})
	}
}

func runAcceptance(t *testing.T, ev acceptanceEvidence, p *engine.Truss, c acceptanceCase) {
	t.Helper()
	switch c.Kind {
	case caseLint:
		acceptLint(t, ev, p, c)
	case caseScan:
		acceptScan(t, ev, p, c)
	case caseTyped:
		acceptTyped(t, ev, p, c)
	case caseCoverage:
		acceptCoverage(t, ev, p, c)
	case caseReview:
		acceptReview(t, ev, p, c)
	case caseUnvalidated:
		t.Fatalf("truss %s needs executable Go acceptance evidence: %s", c.Truss, c.Reason)
	default:
		t.Fatalf("unknown acceptance kind %q", c.Kind)
	}
}

// acceptLint checks that every claim reports in the negative package, the
// truss reports nothing in the positive package, and the gate decides
// accordingly. Observe trusses count debt without blocking.
func acceptLint(t *testing.T, ev acceptanceEvidence, p *engine.Truss, c acceptanceCase) {
	t.Helper()
	spec := engine.WorkerSpec{Kind: engine.WorkerGolangci, Run: engine.KindAudit, Trusses: []engine.Code{p.ID}}

	negative := ev.under(c.Negative)
	for _, raw := range p.Control.Linters {
		if c.expected > 0 {
			break
		}
		claim, err := engine.ParseClaim(raw)
		require.NoError(t, err)
		hits := 0
		for _, issue := range negative {
			if owner, _ := ev.b.claims.Attribute(issue.FromLinter, issue.Text); issue.FromLinter == claim.Linter && owner == p.ID {
				hits++
			}
		}
		require.Positivef(t, hits, "negative: claim %s reported nothing in %s", raw, c.Negative)
	}
	outcomes, err := lintOutcomes(ev.b, spec, negative)
	require.NoError(t, err, "negative: every finding in the fixture must be governed")
	require.Equal(t, engine.StatusViolation, outcomes[0].Status, "negative: the worker must report a violation")
	rejected := engine.DecisionHold
	if p.Mode == engine.ModeObserve {
		rejected = engine.DecisionObserve
	}
	pd := decide(ev.b.reg, engine.PointCI, engine.KindAudit, outcomes[0])
	require.Equalf(t, rejected, pd.Decision, "negative: gate decision (%s)", pd.Detail)
	require.Positive(t, outcomes[0].ExistingCount, "negative: the audit must count the debt")
	c.checkCount(t, outcomes[0].ExistingCount)

	positive := ev.under(c.Positive)
	outcomes, err = lintOutcomes(ev.b, spec, positive)
	require.NoError(t, err, "positive: every finding in the fixture must be governed")
	require.Equalf(t, engine.StatusPass, outcomes[0].Status, "positive: %s must be clean for this truss, got: %s", c.Positive, outcomes[0].Detail)
	if p.Mode != engine.ModeObserve {
		require.Equal(t, engine.DecisionPass, decide(ev.b.reg, engine.PointCI, engine.KindAudit, outcomes[0]).Decision)
	}
}

// rejects and accepts state what the gate must decide for a tally with
// findings and for one without. An observe truss records debt and never
// blocks, so its rejection is the debt being counted in an audit. The
// fixture's findings are outside every baseline, and the same findings
// become existing debt once recorded.
func rejects(t *testing.T, ev acceptanceEvidence, p *engine.Truss, found tally) {
	t.Helper()
	require.Positive(t, found.total(), "negative: the control must count the banned shape")
	if p.Mode == engine.ModeObserve {
		out := ev.b.judge(engine.KindAudit, p.ID, found)
		require.Positive(t, out.ExistingCount, "negative: the audit must count the debt")
		require.Equal(t, engine.DecisionObserve, decide(ev.b.reg, engine.PointCI, engine.KindAudit, out).Decision)
		return
	}
	out := ev.b.judge(engine.KindEnforce, p.ID, found)
	require.NotEqual(t, engine.StatusNotRun, out.Status, out.Detail)
	require.Equal(t, found.total(), out.NewCount, "negative: findings outside the baseline are new")
	pd := decide(ev.b.reg, engine.PointCI, engine.KindEnforce, out)
	require.Equalf(t, engine.DecisionHold, pd.Decision, "negative: gate decision (%s)", pd.Detail)
	grown, existing := engine.BaselineOf(found.counts).Split(found.counts)
	require.Equal(t, []int{0, found.total()}, []int{grown, existing}, "recorded debt must not read as new")
}

func accepts(t *testing.T, ev acceptanceEvidence, p *engine.Truss, found tally) {
	t.Helper()
	require.Zerof(t, found.total(), "positive: the control must not count allowed code, got %v", found.counts)
	kind := engine.KindEnforce
	if p.Mode == engine.ModeObserve {
		kind = engine.KindAudit
	}
	out := ev.b.judge(kind, p.ID, found)
	require.Equal(t, engine.StatusPass, out.Status, out.Detail)
	if p.Mode != engine.ModeObserve {
		require.Equal(t, engine.DecisionPass, decide(ev.b.reg, engine.PointCI, kind, out).Decision)
	}
}

// acceptScan scans the negative and positive trees and gates each. Each case
// is a standalone tree with paths relative to its own root. Copy fixtures
// outside the checkout so newly written cases also run before they are staged.
func acceptScan(t *testing.T, ev acceptanceEvidence, p *engine.Truss, c acceptanceCase) {
	t.Helper()
	var negative, positive string
	if c.Generate != "" {
		negative, positive = packageOfSize(t, scan.PackageFileLimit+1), packageOfSize(t, scan.PackageFileLimit)
	} else {
		copyFixture := func(rel string) string {
			source := filepath.Join(ev.b.root, ev.fixtures, filepath.FromSlash(rel))
			root := t.TempDir()
			require.NoError(t, os.CopyFS(root, os.DirFS(source)))
			return root
		}
		negative, positive = copyFixture(c.Negative), copyFixture(c.Positive)
	}
	count := func(root string) tally {
		tree, err := scan.Scan(root, "")
		require.NoError(t, err)
		counts, _, err := measureScan(root, tree, engine.Control{Check: p.Control.Check, Limits: c.limits})
		require.NoError(t, err)
		return tally{counts: counts}
	}
	found := count(negative)
	c.checkCount(t, found.total())
	rejects(t, ev, p, found)
	accepts(t, ev, p, count(positive))
	if usesAllowlist(p) {
		acceptRecordedInventory(t, ev.b, p, found)
	}
}

// packageOfSize writes a package directory of n Go files.
func packageOfSize(t *testing.T, n int) string {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, "big")
	require.NoError(t, os.Mkdir(dir, privateDirMode))
	for i := range n {
		require.NoError(t, os.WriteFile(filepath.Join(dir, fmt.Sprintf("f%03d.go", i)), []byte("package big\n"), privateFileMode))
	}
	for _, name := range []string{"_draft.go", ".draft.go", "big_test.go"} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte("package big\n"), privateFileMode))
	}
	return root
}

// acceptTyped reads the typed worker's findings for the two fixture
// packages and gates each.
func acceptTyped(t *testing.T, ev acceptanceEvidence, p *engine.Truss, c acceptanceCase) {
	t.Helper()
	under := func(dir string) tally {
		var found tally
		for _, f := range ev.reachFindings(p.Control.Check) {
			if strings.HasPrefix(f.File, ev.fixtures+"/"+dir+"/") {
				found.add(f.File+": "+f.Func, f.File, f.Func)
			}
		}
		for _, f := range ev.typed {
			if f.Check == p.Control.Check && strings.HasPrefix(f.File, ev.fixtures+"/"+dir+"/") {
				found.addN(f.BaselineKey(), f.File, f.Message, f.Count())
			}
		}
		return found
	}
	found := under(c.Negative)
	c.checkCount(t, found.total())
	rejects(t, ev, p, found)
	accepts(t, ev, p, under(c.Positive))
}

// acceptReview: blocking verdicts hold, a gate verdict at the head passes,
// and no verdicts is an outstanding review, never a pass.
func acceptReview(t *testing.T, ev acceptanceEvidence, p *engine.Truss, c acceptanceCase) {
	t.Helper()
	spec := engine.WorkerSpec{Kind: engine.WorkerReview, Run: engine.KindEnforce, Trusses: []engine.Code{p.ID}}
	decideWith := func(verdicts string) engine.Decision {
		b := ev.b
		b.review = reviewInputs{System: "acceptance", PR: "1", Head: strings.Repeat("1", 40)}
		if verdicts != "" {
			b.review.VerdictsPath = filepath.Join(ev.b.root, ev.fixtures, filepath.FromSlash(verdicts))
		}
		outcomes, err := runReview(b, spec)
		require.NoError(t, err)
		return decide(ev.b.reg, engine.PointReview, engine.KindEnforce, outcomes[0]).Decision
	}
	require.Equal(t, engine.DecisionHold, decideWith(c.Negative), "negative: unresolved blocking verdicts hold")
	require.Equal(t, engine.DecisionPass, decideWith(c.Positive), "positive: a gate verdict at the head unlocks")
	require.Equal(t, engine.DecisionNeedsReview, decideWith(""), "no verdicts is an outstanding review")
}

// acceptCoverage reads the two profiles through the coverage worker: a
// package below the target is counted, and a profile where every package
// meets it is clean.
func acceptCoverage(t *testing.T, ev acceptanceEvidence, p *engine.Truss, c acceptanceCase) {
	t.Helper()
	read := func(profile string) tally {
		b := ev.b
		b.coverage = ev.fixtures + "/" + profile
		tallies, err := b.coverTallies([]engine.Code{p.ID})
		require.NoError(t, err)
		return tallies[p.ID]
	}
	found := read(c.Negative)
	c.checkCount(t, found.total())
	rejects(t, ev, p, found)
	accepts(t, ev, p, read(c.Positive))

	b := ev.b
	b.coverage = ev.fixtures + "/no-such-profile.out"
	_, err := b.coverTallies([]engine.Code{p.ID})
	require.ErrorIs(t, err, errNoProfile, "a missing profile is not a clean run")
}
