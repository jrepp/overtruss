package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/jrepp/overtruss/go/coverage"
	"github.com/jrepp/overtruss/go/reach"
	"github.com/jrepp/overtruss/go/scan"
	"github.com/jrepp/overtruss/go/typed"
	"github.com/jrepp/overtruss/internal/engine"
	"github.com/jrepp/overtruss/internal/reviewverdict"
)

// typecheckLinter is golangci-lint's always-on pseudo-linter: it reports
// compile errors and cannot be enabled or disabled.
const typecheckLinter = "typecheck"

// reviewInputs locate the recorded review verdicts for a review-point run:
// which pull request and head the run is deciding, and where the
// recorded verdicts are.
type reviewInputs struct {
	VerdictsPath string
	System       string
	PR           string
	Head         string
}

// bindings connects the generic engine to repository controls. Changing the
// concrete lint bundle or scan implementation belongs here and in the
// registry. Each counting worker produces a tally by baseline key; judging
// turns that tally into an outcome, and baseline records the same counts.
type bindings struct {
	// record retains detailed worker evidence when rendering a map.
	record   func(engine.Code, tally)
	describe func([]*typed.Package)
	// reach is the reachability analysis of the whole repository, run at
	// most once however many trusses read it.
	reach *reachOnce
	// coverage is the coverage profile a test run wrote, relative to root.
	coverage string
	root     string
	environ  []string
	reg      *engine.Registry
	claims   engine.Claims
	review   reviewInputs
	// scope is what this run covers. A whole-module run can say that a
	// baseline row is stale; a scoped one cannot, because a key out of scope
	// says nothing about the debt.
	scope engine.Scope
	// tree scans the repository's source once per run, on first use: the
	// scan worker and the scope inference read the same scan.
	tree func() (*scan.Tree, error)
}

func newBindingsContext(ctx context.Context, root string, reg *engine.Registry, environ []string) bindings {
	return bindings{root: root, reg: reg, environ: environ, claims: engine.NewClaims(reg),
		tree:  sync.OnceValues(func() (*scan.Tree, error) { return scan.ScanContext(ctx, root, scanCachePath(root)) }),
		reach: &reachOnce{}, coverage: coverageDefault}
}

// reachOnce runs the reachability analysis of a repository at most once,
// under the context of whichever truss asks first.
type reachOnce struct {
	once   sync.Once
	report reach.Report
	err    error
}

func (r *reachOnce) get(ctx context.Context, root string) (reach.Report, error) {
	r.once.Do(func() {
		var patterns []string
		if patterns, r.err = reach.Patterns(ctx, root); r.err == nil {
			r.report, r.err = reach.Analyze(ctx, root, patterns, reach.Options{})
		}
	})
	return r.report, r.err
}

// scanCachePath is where the scan remembers file facts between runs: the
// user's cache directory, one file per repository, never the repository
// itself. "" turns the cache off.
func scanCachePath(root string) string {
	dir, err := os.UserCacheDir()
	abs, absErr := filepath.Abs(root)
	if err != nil || absErr != nil {
		return ""
	}
	sum := sha256.Sum256([]byte(abs))
	return filepath.Join(dir, "overtruss", "scan-"+hex.EncodeToString(sum[:8])+".json")
}

// tally is what a control counted for one truss.
type tally struct {
	// unavailable records why this truss could not be measured.
	unavailable error
	// counts are findings by baseline key.
	counts map[string]int
	// sites are the same findings by package directory.
	sites map[string]int
	// samples are a few findings in words, for the reader.
	samples []string
	// lines retain source paths beside their rendered text for `findings`.
	lines []scan.Finding
	// coverageScope is attached to coverage outcomes after one inventory check.
	coverageScope *engine.CoverageScope
	// coveragePackages are the import paths present in the supplied profile.
	coveragePackages []string
	// coverageDirs is the set of measured package directories.
	coverageDirs map[string]struct{}
}

func (t *tally) add(key, file, text string) { t.addN(key, file, text, 1) }

// addN records one finding that carries n units of debt under key: a size
// past its limit is one row for the reader and its excess for the ratchet.
func (t *tally) addN(key, file, text string, n int) {
	if t.counts == nil {
		t.counts, t.sites = map[string]int{}, map[string]int{}
	}
	t.counts[key] += n
	t.sites[path.Dir(file)] += n
	if text != "" {
		t.lines = append(t.lines, scan.Finding{Path: file, Text: text})
	}
	if text != "" && len(t.samples) < baselineExampleLimit {
		t.samples = append(t.samples, text)
	}
}

func (t tally) total() int {
	n := 0
	for _, c := range t.counts {
		n += c
	}
	return n
}

// workerRunner dispatches worker specs to this repository's workers.
func workerRunner(b bindings) engine.CheckRunner {
	return func(ctx context.Context, spec engine.WorkerSpec, scope engine.Scope) ([]engine.TrussOutcome, error) {
		switch spec.Kind {
		case engine.WorkerGolangci:
			return b.runLintWorker(ctx, spec, scopeTargets(scope))
		case engine.WorkerScan:
			tallies, err := b.scanTallies(spec.Trusses)
			if err != nil {
				return nil, err
			}
			return b.judgeAll(spec, tallies), nil
		case engine.WorkerAnalysis:
			tallies, err := b.typedTallies(ctx, spec.Trusses, scopeTargets(scope))
			if err != nil {
				return nil, err
			}
			return b.judgeAll(spec, tallies), nil
		case engine.WorkerCoverage:
			stats, profilePackages, err := b.readCoverage()
			if errors.Is(err, errNoProfile) {
				return notRun(spec.Trusses, err.Error()), nil
			}
			if err != nil {
				return nil, err
			}
			var evidence engine.CoverageScope
			if !scope.Whole {
				targets := scopeTargets(scope)
				evidence = b.coverageEvidenceForTargets(ctx, profilePackages, targets, true)
			} else {
				evidence = b.coverageEvidence(ctx, profilePackages)
			}
			selected := make(map[string]bool, len(evidence.Packages))
			for _, pkg := range evidence.Packages {
				selected[pkg] = true
			}
			if len(selected) == 0 && (!evidence.Complete || evidence.Detail != "") {
				reason := coverageScopeNotRunReason(evidence)
				outcomes := notRun(spec.Trusses, reason)
				for i := range outcomes {
					outcomes[i].CoverageScope = &evidence
				}
				return outcomes, nil
			}
			tallies := b.coverTalliesFromStats(spec.Trusses, selected, stats, profilePackages)
			for id, item := range tallies {
				item.coverageScope = &evidence
				tallies[id] = item
			}
			return b.judgeAll(spec, tallies), nil
		case engine.WorkerReview:
			return runReview(b, spec)
		case engine.WorkerQuery:
			return nil, errors.New("CodeQL query worker is not implemented")
		default:
			return nil, fmt.Errorf("no worker bound for %s", spec.Kind)
		}
	}
}

func coverageScopeNotRunReason(scope engine.CoverageScope) string {
	if scope.Detail != "" {
		return scope.Detail
	}
	if len(scope.Missing) > 0 {
		return fmt.Sprintf("coverage profile matched no main-module packages; %d active package(s) are missing", len(scope.Missing))
	}
	if len(scope.OutsideModule) > 0 {
		return "coverage profile matched no main-module packages; profile entries are outside the module"
	}
	return "coverage profile matched no main-module packages and did not establish complete scope"
}

// lintIssue is one golangci-lint finding.
type lintIssue struct {
	FromLinter string `json:"FromLinter"`
	Text       string `json:"Text"`
	Pos        struct {
		Filename string `json:"Filename"`
		Line     int    `json:"Line"`
	} `json:"Pos"`
}

// lintOutput is the subset of golangci-lint's JSON output the worker reads.
type lintOutput struct {
	Issues []lintIssue `json:"Issues"`
	Report struct {
		Error string `json:"Error"`
	} `json:"Report"`
}

// lintArgs builds the golangci-lint invocation. The linter set comes from
// the registry, not from the lint config's enable list, so observe and
// ratchet trusses can run without making the plain lint job zero-tolerance
// for them. Linter settings and exclusions still come from the config. The
// issue caps are lifted: a truncated count is a wrong count.
func lintArgs(linters, targets []string) []string {
	enable := make([]string, 0, len(linters))
	for _, l := range linters {
		if l != typecheckLinter {
			enable = append(enable, l)
		}
	}
	args := []string{"run",
		"--output.json.path", "stdout", "--output.text.path", "stderr",
		"--enable-only", strings.Join(enable, ","),
		"--max-issues-per-linter", "0", "--max-same-issues", "0", "--uniq-by-line=false",
		"--allow-parallel-runners", "--timeout", "30m"}
	return append(args, targets...)
}

func scopeTargets(scope engine.Scope) []string {
	if scope.Whole || len(scope.Packages) == 0 {
		return []string{wholeModulePattern}
	}
	return scope.Packages
}

// lintIssues runs golangci-lint once and returns its findings. Exit code 1
// means findings, not failure; every other way the run can go wrong is an
// error, so a broken run never reads as a clean one. Linter names come from
// the registry and package patterns are validated under root. The JSON
// decoder accepts the first result because golangci-lint may print afterward.
func lintIssues(ctx context.Context, root string, environ, linters, targets []string, configArgs ...string) ([]lintIssue, error) {
	tool, err := resolveLintCommand(ctx, environ)
	if err != nil {
		return nil, err
	}
	targets = append(configArgs, targets...)
	// #nosec G204 -- linter names come from the checked-in registry; targets are validated.
	cmd := exec.CommandContext(ctx, "golangci-lint", lintArgs(linters, targets)...)
	tool.apply(cmd)
	cmd.Dir = root
	cmd.Env = append(slices.Clone(environ), "GOFLAGS=-buildvcs=false")
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) || exitErr.ExitCode() != 1 {
			return nil, fmt.Errorf("golangci-lint: %w: %s", err, toolFailure(stderr.String()))
		}
	}
	var parsed lintOutput
	if err := json.NewDecoder(bytes.NewReader(stdout.Bytes())).Decode(&parsed); err != nil {
		return nil, fmt.Errorf("golangci-lint printed no result: %s", toolFailure(stderr.String()))
	}
	if parsed.Report.Error != "" {
		return nil, fmt.Errorf("golangci-lint reported: %s", parsed.Report.Error)
	}
	if strings.Contains(stderr.String(), "level=error") {
		return nil, fmt.Errorf("golangci-lint logged an error: %s", tail(stderr.String(), toolOutputTailLimit))
	}
	return parsed.Issues, nil
}

// lintTallies attributes findings to the assigned trusses. A finding no
// truss governs is an error: an unattributed finding is a check that ran
// without a rule, and dropping it would let, for one, a compile error read
// as a clean run. Findings governed by a truss not live at this point are
// intentionally excluded from this run's tally.
func lintTallies(b bindings, trusses []engine.Code, issues []lintIssue) (map[engine.Code]tally, error) {
	assigned := make(map[engine.Code]bool, len(trusses))
	for _, id := range trusses {
		assigned[id] = true
	}
	tallies := make(map[engine.Code]tally, len(trusses))
	var ungoverned []string
	for _, issue := range issues {
		file := filepath.ToSlash(issue.Pos.Filename)
		where := fmt.Sprintf("%s:%d", file, issue.Pos.Line)
		id, ok := b.claims.Attribute(issue.FromLinter, issue.Text)
		if !ok {
			if len(ungoverned) < ungovernedIssueLimit {
				ungoverned = append(ungoverned, fmt.Sprintf("%s %s %s", issue.FromLinter, where, issue.Text))
			}
			continue
		}
		if !assigned[id] {
			continue
		}
		t := tallies[id]
		t.add(engine.Fingerprint(file, issue.FromLinter, issue.Text), file, where+" "+issue.Text)
		tallies[id] = t
	}
	if len(ungoverned) > 0 {
		return nil, fmt.Errorf("findings no truss governs: %s", strings.Join(ungoverned, "; "))
	}
	return tallies, nil
}

// lintOutcomes builds one outcome per assigned truss from one
// golangci-lint run. When a package does not compile, only the compile-error
// truss ran; every other linter is recorded as not run.
func lintOutcomes(b bindings, spec engine.WorkerSpec, issues []lintIssue) ([]engine.TrussOutcome, error) {
	tallies, err := lintTallies(b, spec.Trusses, issues)
	if err != nil {
		return nil, err
	}
	uncompiled := compileErrors(issues)
	owner, _ := b.claims.Attribute(typecheckLinter, "")
	outcomes := make([]engine.TrussOutcome, 0, len(spec.Trusses))
	for _, id := range spec.Trusses {
		if uncompiled != "" && id != owner {
			outcomes = append(outcomes, engine.TrussOutcome{TrussCode: id, Status: engine.StatusNotRun,
				Detail: "not evaluated: the scope does not compile: " + uncompiled})
			continue
		}
		outcomes = append(outcomes, b.judge(spec.Run, id, tallies[id]))
	}
	return outcomes, nil
}

// compileErrors returns the first compile error among the findings, or "".
func compileErrors(issues []lintIssue) string {
	for _, issue := range issues {
		if issue.FromLinter == typecheckLinter {
			return fmt.Sprintf("%s:%d %s", issue.Pos.Filename, issue.Pos.Line, tail(issue.Text, compileErrorLimit))
		}
	}
	return ""
}

// scanTallies is the scan worker: one scan of the tree answers every
// assigned truss. The scan covers the whole repository whatever the run's
// scope, because a count is only comparable with a baseline of the same
// extent; it is cached by file content, so that costs a directory walk.
func (b bindings) scanTallies(trusses []engine.Code) (map[engine.Code]tally, error) {
	tree, err := b.tree()
	if err != nil {
		return nil, err
	}
	tallies := make(map[engine.Code]tally, len(trusses))
	for _, id := range trusses {
		p := trussByID(b.reg, id)
		counts, lines, err := measureScan(b.root, tree, p.Control)
		if errors.Is(err, errLayerRuleUnavailable) {
			tallies[id] = tally{unavailable: err}
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", id, err)
		}
		t := tally{counts: counts, lines: lines, sites: map[string]int{}}
		keys := make([]string, 0, len(counts))
		for key := range counts {
			keys = append(keys, key)
		}
		sort.Slice(keys, func(i, j int) bool {
			if counts[keys[i]] != counts[keys[j]] {
				return counts[keys[i]] > counts[keys[j]]
			}
			return keys[i] < keys[j]
		})
		for _, key := range keys[:min(baselineExampleLimit, len(keys))] {
			t.samples = append(t.samples, fmt.Sprintf("%s (%d)", key, counts[key]))
		}
		switch p.Control.Check {
		case scan.CheckImportEdges, scan.CheckLayerEdges:
			for _, finding := range t.lines {
				t.sites[finding.Path]++
			}
		case "package-files":
			for _, finding := range t.lines {
				t.sites[finding.Path] = counts[finding.Path]
			}
		default:
			for _, finding := range t.lines {
				t.sites[path.Dir(finding.Path)]++
			}
		}
		tallies[id] = t
	}
	return tallies, nil
}

// typedTallies is the typed worker: one type-check of the packages in
// scope answers every assigned truss. Findings are keyed by file.
func (b bindings) typedTallies(ctx context.Context, trusses []engine.Code, targets []string) (map[engine.Code]tally, error) {
	tallies := make(map[engine.Code]tally, len(trusses))
	var typedIDs []engine.Code
	for _, id := range trusses {
		p := trussByID(b.reg, id)
		check := p.Control.Check
		if reach.Known(check) {
			t, err := b.reachTally(ctx, check)
			if err != nil {
				t.unavailable = err
			}
			tallies[id] = t
			continue
		}
		if !typed.Known(check) {
			return nil, fmt.Errorf("%s: unknown typed check %q (known: %s)", id, check, strings.Join(typed.Checks(), ", "))
		}
		typedIDs = append(typedIDs, id)
	}
	if len(typedIDs) == 0 {
		return tallies, nil
	}
	pkgs, err := typed.Load(ctx, b.root, targets)
	if err != nil {
		return nil, err
	}
	if b.describe != nil {
		b.describe(pkgs)
	}
	for _, id := range typedIDs {
		p := trussByID(b.reg, id)
		findings, err := typed.RunWithLimits(pkgs, []string{p.Control.Check}, p.Control.Limits)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", id, err)
		}
		for _, f := range findings {
			t := tallies[id]
			t.addN(f.BaselineKey(), f.File, fmt.Sprintf("%s:%d %s", f.File, f.Line, f.Message), f.Count())
			tallies[id] = t
		}
	}
	return tallies, nil
}

// reachTally answers one of the reachability checks from the shared
// analysis. Reachability is a property of whole programs, so the run's
// scope does not narrow it. Each function is its own baseline key, so one
// cannot be traded for another in the same file.
func (b bindings) reachTally(ctx context.Context, check string) (tally, error) {
	var t tally
	report, err := b.reach.get(ctx, b.root)
	if err != nil {
		return t, err
	}
	if check == reach.CheckUntested {
		for _, f := range report.Untested {
			t.add(f.File+": "+f.Func, f.File, fmt.Sprintf("%s:%d %s: public API no test reaches", f.File, f.Line, f.Func))
		}
		return t, nil
	}
	for _, f := range report.Unreachable {
		what := "nothing calls it, not even a test"
		if f.Tested {
			what = "only tests call it"
		}
		t.add(f.File+": "+f.Func, f.File, fmt.Sprintf("%s:%d %s: %s", f.File, f.Line, f.Func, what))
	}
	return t, nil
}

// coverageDefault is where a test run is expected to leave its profile.
const coverageDefault = ".overtruss/cover.out"

// errNoProfile reports that no test run left a coverage profile to read.
var errNoProfile = errors.New("no coverage profile")

// coverageCommand is how a profile is produced.
func coverageCommand(file string) string {
	return "go test -coverprofile=" + file + " ./..."
}

// notRun reports every truss as not run, for one stated cause.
func notRun(trusses []engine.Code, cause string) []engine.TrussOutcome {
	out := make([]engine.TrussOutcome, 0, len(trusses))
	for _, id := range trusses {
		out = append(out, engine.TrussOutcome{TrussCode: id, Status: engine.StatusNotRun, Detail: cause})
	}
	return out
}

// coverTallies is the coverage worker: one profile answers every assigned
// truss. The gate runs no tests; it reads what the test run recorded. A
// package below a truss's target counts its shortfall in percentage
// points, keyed by package directory, so a ratchet holds a package to the
// coverage it had and a new package to the target.
func (b bindings) coverTallies(trusses []engine.Code) (map[engine.Code]tally, error) {
	stats, profilePackages, err := b.readCoverage()
	if err != nil {
		return nil, err
	}
	return b.coverTalliesFromStats(trusses, nil, stats, profilePackages), nil
}

func (b bindings) readCoverage() (map[string]coverage.Stat, []string, error) {
	file := filepath.FromSlash(b.coverage)
	if !filepath.IsAbs(file) {
		file = filepath.Join(b.root, file)
	}
	fh, err := os.Open(filepath.Clean(file))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil, fmt.Errorf("%w at %s; write one with `%s`", errNoProfile, b.coverage, coverageCommand(b.coverage))
		}
		return nil, nil, fmt.Errorf("open coverage profile %s: %w", b.coverage, err)
	}
	defer func() { _ = fh.Close() }()
	stats, err := coverage.Parse(fh)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", b.coverage, err)
	}
	profilePackages := make([]string, 0, len(stats))
	for pkg := range stats {
		profilePackages = append(profilePackages, pkg)
	}
	sort.Strings(profilePackages)
	return stats, profilePackages, nil
}

func (b bindings) coverTalliesFromStats(trusses []engine.Code, selected map[string]bool, stats map[string]coverage.Stat, profilePackages []string) map[engine.Code]tally {
	module := scan.ModulePath(b.root)
	dirOf := func(pkg string) string {
		switch {
		case module != "" && pkg == module:
			return "."
		case module != "" && strings.HasPrefix(pkg, module+"/"):
			return strings.TrimPrefix(pkg, module+"/")
		}
		return pkg
	}
	tallies := make(map[engine.Code]tally, len(trusses))
	for _, id := range trusses {
		target := trussByID(b.reg, id).Control.Target
		t := tally{counts: map[string]int{}, sites: map[string]int{}, coveragePackages: profilePackages}
		counted := stats
		if selected != nil {
			counted = make(map[string]coverage.Stat, len(selected))
			for pkg, stat := range stats {
				if selected[pkg] {
					counted[pkg] = stat
				}
			}
		}
		t.coverageDirs = make(map[string]struct{}, len(counted))
		for pkg := range counted {
			t.coverageDirs[dirOf(pkg)] = struct{}{}
		}
		short := coverage.Shortfalls(counted, target)
		pkgs := make([]string, 0, len(short))
		for pkg := range short {
			pkgs = append(pkgs, pkg)
		}
		sort.Slice(pkgs, func(i, j int) bool {
			if short[pkgs[i]] != short[pkgs[j]] {
				return short[pkgs[i]] > short[pkgs[j]]
			}
			return pkgs[i] < pkgs[j]
		})
		for _, pkg := range pkgs {
			dir, s := dirOf(pkg), stats[pkg]
			t.counts[dir], t.sites[dir] = short[pkg], short[pkg]
			line := fmt.Sprintf("%s: %d%% of %d statements covered, target %d%%", dir, s.Percent(), s.Total, target)
			t.lines = append(t.lines, scan.Finding{Path: dir, Text: line})
			if len(t.samples) < baselineExampleLimit {
				t.samples = append(t.samples, line)
			}
		}
		tallies[id] = t
	}
	return tallies
}

type goListPackage struct {
	ImportPath string
	Dir        string
	Match      []string
	GoFiles    []string
	CgoFiles   []string
	Module     *struct {
		Main bool
	}
}

// coverageEvidence compares profile package paths with active module packages.
// Missing declaration-only packages do not make an otherwise complete profile
// partial because they have no executable statements for coverage to measure.
func (b bindings) coverageEvidence(ctx context.Context, profilePackages []string) engine.CoverageScope {
	return b.coverageEvidenceForTargets(ctx, profilePackages, []string{wholeModulePattern}, false)
}

// coverageEvidenceForTargets compares a profile with the package inventory
// selected by one go list invocation. Scoped enforcement considers profile
// packages outside the requested set irrelevant; whole-module evidence also
// rejects such packages as outside the module.
func (b bindings) coverageEvidenceForTargets(ctx context.Context, profilePackages, targets []string, scoped bool) engine.CoverageScope {
	evidence := engine.CoverageScope{}
	if scoped {
		evidence.Targets = append([]string(nil), targets...)
	}
	known := make(map[string]bool, len(profilePackages))
	for _, pkg := range profilePackages {
		known[pkg] = true
	}

	args := append([]string{"list", "-buildvcs=false", "-json", "--"}, targets...)
	// #nosec G204 -- target patterns are root-relative package scopes from scopeTargets, not executable names.
	cmd := exec.CommandContext(ctx, "go", args...)
	cmd.Dir = b.root
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	if err != nil {
		evidence.Detail = fmt.Sprintf("package inventory unavailable: go %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
		return evidence
	}
	decoder := json.NewDecoder(&stdout)
	var packages []goListPackage
	for {
		var pkg goListPackage
		if err := decoder.Decode(&pkg); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			evidence.Detail = fmt.Sprintf("package inventory unavailable: decode go list output: %v", err)
			return evidence
		}
		packages = append(packages, pkg)
	}
	if scoped {
		matched := make(map[string]bool, len(targets))
		for _, pkg := range packages {
			for _, pattern := range pkg.Match {
				matched[normalizeGoPattern(pattern)] = true
			}
		}
		var unmatched []string
		for _, pattern := range targets {
			if !matched[normalizeGoPattern(pattern)] {
				unmatched = append(unmatched, pattern)
			}
		}
		if len(unmatched) > 0 {
			evidence.Detail = "package inventory unavailable: patterns matched no packages: " + strings.Join(unmatched, ", ")
			return evidence
		}
	}
	modulePackages := make([]goListPackage, 0, len(packages))
	for _, pkg := range packages {
		if pkg.Module != nil && pkg.Module.Main {
			modulePackages = append(modulePackages, pkg)
		}
	}
	if len(modulePackages) == 0 {
		evidence.Detail = "package inventory unavailable: go list found no packages in the selected main-module scope"
		return evidence
	}
	moduleImports := make(map[string]bool, len(modulePackages))
	for _, pkg := range modulePackages {
		moduleImports[pkg.ImportPath] = true
		if known[pkg.ImportPath] {
			evidence.Packages = append(evidence.Packages, pkg.ImportPath)
			continue
		}
		if packageHasCoverageStatements(pkg) {
			evidence.Missing = append(evidence.Missing, pkg.ImportPath)
		}
	}
	if !scoped {
		for pkg := range known {
			if !moduleImports[pkg] {
				evidence.OutsideModule = append(evidence.OutsideModule, pkg)
			}
		}
	}
	sort.Strings(evidence.Packages)
	sort.Strings(evidence.Missing)
	sort.Strings(evidence.OutsideModule)
	evidence.Complete = len(evidence.Missing) == 0 && len(evidence.OutsideModule) == 0
	return evidence
}

func normalizeGoPattern(pattern string) string {
	return path.Clean(filepath.ToSlash(pattern))
}

// packageHasCoverageStatements treats parse uncertainty as executable code;
// it must not let an incomplete inventory establish coverage completeness.
func packageHasCoverageStatements(pkg goListPackage) bool {
	files := append(append([]string(nil), pkg.GoFiles...), pkg.CgoFiles...)
	for _, name := range files {
		file, err := parser.ParseFile(token.NewFileSet(), filepath.Join(pkg.Dir, name), nil, 0)
		if err != nil {
			return true
		}
		for node := range ast.Preorder(file) {
			switch node := node.(type) {
			case *ast.FuncDecl:
				if node.Body != nil {
					return true
				}
			case *ast.FuncLit:
				return true
			}
		}
	}
	return false
}

// wholeTallies counts the named trusses over the whole module with their
// own controls, one tool run per control kind. It is what baseline records.
func (b bindings) wholeTallies(ctx context.Context, ids []engine.Code) (map[engine.Code]tally, error) {
	byTool := map[engine.Tool][]engine.Code{}
	for _, id := range ids {
		p := trussByID(b.reg, id)
		if p.ID == "" {
			return nil, fmt.Errorf("%s is not in the registry", id)
		}
		byTool[p.Control.Tool] = append(byTool[p.Control.Tool], id)
	}
	whole := []string{wholeModulePattern}
	out := map[engine.Code]tally{}
	for tool, trusses := range byTool {
		var tallies map[engine.Code]tally
		var err error
		switch tool {
		case engine.ToolScan:
			tallies, err = b.scanTallies(trusses)
		case engine.ToolGoAnalysis:
			tallies, err = b.typedTallies(ctx, trusses, whole)
		case engine.ToolCoverage:
			tallies, err = b.coverTallies(trusses)
		case engine.ToolGolangciLint:
			selected := b.selectLintControls(ctx, trusses)
			if len(selected.missing) > 0 {
				missing := selected.missing[0]
				return nil, fmt.Errorf("%s: %s", missing.TrussCode, missing.Detail)
			}
			var issues []lintIssue
			if issues, err = lintIssues(ctx, b.root, b.environ, engine.LintersFor(b.reg, trusses), whole, selected.configArgs...); err == nil {
				if broken := compileErrors(issues); broken != "" {
					return nil, fmt.Errorf("the module does not compile: %s", broken)
				}
				tallies, err = lintTallies(b, trusses, issues)
			}
		case engine.ToolReviewGate:
			return nil, fmt.Errorf("%s: review verdict controls do not have countable baselines", joinCodes(trusses, ", "))
		case engine.ToolCodeQL:
			return nil, fmt.Errorf("%s: CodeQL query controls are not implemented", joinCodes(trusses, ", "))
		default:
			err = fmt.Errorf("%s: unknown control tool %q", joinCodes(trusses, ", "), tool)
		}
		if err != nil {
			return nil, err
		}
		for _, id := range trusses {
			if err := tallies[id].unavailable; err != nil {
				return nil, fmt.Errorf("%s: %w", id, err)
			}
			out[id] = tallies[id]
		}
	}
	return out, nil
}

func sortedSites(bySite map[string]int) []engine.Site {
	sites := make([]engine.Site, 0, len(bySite))
	for label, n := range bySite {
		sites = append(sites, engine.Site{Label: label, Count: n})
	}
	sort.Slice(sites, func(i, j int) bool { return sites[i].Label < sites[j].Label })
	return sites
}

func canonicalCode(reg *engine.Registry, input string) engine.Code {
	for _, check := range reg.Trusses {
		if slices.Contains(check.Aliases, input) {
			return check.ID
		}
	}
	return engine.Code(input)
}

func trussByID(reg *engine.Registry, id engine.Code) *engine.Truss {
	for i := range reg.Trusses {
		if reg.Trusses[i].ID == id {
			return &reg.Trusses[i]
		}
	}
	return &engine.Truss{}
}

func readBaseline(root, rel string) (engine.Baseline, error) {
	fh, err := os.Open(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		return nil, fmt.Errorf("baseline: %w", err)
	}
	defer func() { _ = fh.Close() }()
	return engine.ParseBaseline(fh)
}

// runReview is the review worker: it decides review trusses from recorded
// verdicts at the exact head (RFC-015). Without verdicts it reports not_run,
// which the gate reads as needs_review — never as a pass.
func runReview(b bindings, spec engine.WorkerSpec) ([]engine.TrussOutcome, error) {
	status, detail := engine.StatusNotRun, "no review verdicts presented (--verdicts)"
	if b.review.VerdictsPath != "" {
		verdicts, err := readVerdicts(b.review.VerdictsPath)
		if err != nil {
			return nil, err
		}
		status, detail = reviewStatus(verdicts, b.review)
	}
	outcomes := make([]engine.TrussOutcome, 0, len(spec.Trusses))
	for _, id := range spec.Trusses {
		outcomes = append(outcomes, engine.TrussOutcome{TrussCode: id, Status: status, Detail: detail})
	}
	return outcomes, nil
}

func readVerdicts(file string) ([]reviewverdict.Verdict, error) {
	data, err := os.ReadFile(filepath.Clean(file))
	if err != nil {
		return nil, fmt.Errorf("review verdicts: %w", err)
	}
	var verdicts []reviewverdict.Verdict
	if err := json.Unmarshal(data, &verdicts); err != nil {
		return nil, fmt.Errorf("review verdicts %s: %w", file, err)
	}
	for i, v := range verdicts {
		if err := reviewverdict.Validate(v); err != nil {
			return nil, fmt.Errorf("review verdicts %s: record %d: %w", file, i, err)
		}
	}
	return verdicts, nil
}

// reviewStatus maps the RFC-015 merge block onto an outcome status.
func reviewStatus(verdicts []reviewverdict.Verdict, in reviewInputs) (engine.OutcomeStatus, string) {
	if reviewverdict.MergeUnlocked(verdicts, in.System, in.PR, in.Head) {
		return engine.StatusPass, fmt.Sprintf("gate verdict unlocks %s#%s at %.12s", in.System, in.PR, in.Head)
	}
	for _, v := range verdicts {
		if v.System == in.System && v.PR == in.PR && v.HeadSHA == in.Head {
			return engine.StatusViolation, fmt.Sprintf("recorded verdicts do not unlock %s#%s at %.12s", in.System, in.PR, in.Head)
		}
	}
	return engine.StatusNotRun, fmt.Sprintf("no verdict recorded for %s#%s at %.12s", in.System, in.PR, in.Head)
}

func writeJSON(file string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fmt.Errorf("overtruss: encode: %w", err)
	}
	data = append(data, '\n')
	if file == "" {
		_, err = os.Stdout.Write(data)
		return err
	}
	if dir := filepath.Dir(file); dir != "." {
		if err := os.MkdirAll(dir, privateDirMode); err != nil {
			return fmt.Errorf("overtruss: create %s: %w", dir, err)
		}
	}
	if err := os.WriteFile(file, data, privateFileMode); err != nil {
		return fmt.Errorf("overtruss: write %s: %w", file, err)
	}
	return nil
}

func tail(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	return s[len(s)-n:]
}

// toolFailure picks the line of a tool's stderr that says why it failed. A
// crash prints its cause first and a long stack after, so the tail of the
// output is the least useful part; without a recognizable cause the tail is
// still better than nothing.
func toolFailure(stderr string) string {
	for line := range strings.SplitSeq(stderr, "\n") {
		line = strings.TrimSpace(line)
		for _, mark := range []string{"panic: ", "level=error ", "Error: "} {
			if strings.HasPrefix(line, mark) {
				return truncate(line, toolFailureLimit)
			}
		}
	}
	return strings.Join(strings.Fields(tail(stderr, toolOutputTailLimit)), " ")
}
