package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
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
// under the context of whichever truss asks first, and retains the loaded
// syntax and type graph so whole-module typed checks reuse it without a
// second package load.
type reachOnce struct {
	loadOnce    sync.Once
	analyzeOnce sync.Once
	loadCalls   int
	loaded      *reach.Loaded
	loadErr     error
	report      reach.Report
	err         error
}

func (r *reachOnce) load(ctx context.Context, root string) (*reach.Loaded, error) {
	r.loadOnce.Do(func() {
		r.loadCalls++
		var patterns []string
		if patterns, r.loadErr = reach.Patterns(ctx, root); r.loadErr == nil {
			r.loaded, r.loadErr = reach.Load(ctx, root, patterns)
		}
	})
	return r.loaded, r.loadErr
}

func (r *reachOnce) get(ctx context.Context, root string) (reach.Report, error) {
	loaded, err := r.load(ctx, root)
	if err != nil {
		return reach.Report{}, err
	}
	r.analyzeOnce.Do(func() {
		r.report, r.err = loaded.Analyze(reach.Options{})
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
		case engine.WorkerCommand:
			tallies, err := b.commandTallies(ctx, spec.Trusses)
			if err != nil {
				return nil, err
			}
			return b.judgeAll(spec, tallies), nil
		case engine.WorkerProducer:
			return b.runProducerWorker(ctx, spec)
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
		switch scan.SiteAggregation(p.Control.Check) {
		case scan.SitePathCount:
			for _, finding := range t.lines {
				t.sites[finding.Path]++
			}
		case scan.SitePathTotal:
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
	pkgs, err := b.loadTypedPackages(ctx, targets)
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

func (b bindings) loadTypedPackages(ctx context.Context, targets []string) ([]*typed.Package, error) {
	if len(targets) == 1 && targets[0] == wholeModulePattern && b.reach != nil && b.reach.loaded != nil {
		products, err := b.reach.loaded.ProductPackages()
		if err == nil {
			pkgs := make([]*typed.Package, 0, len(products))
			for _, p := range products {
				pkgs = append(pkgs, &typed.Package{
					ImportPath: p.ImportPath,
					Dir:        p.Dir,
					Fset:       p.Fset,
					Files:      p.Files,
					Types:      p.Types,
					Info:       p.Info,
					Module:     p.Module,
				})
			}
			return pkgs, nil
		}
	}
	return typed.Load(ctx, b.root, targets)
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
	args := append([]string{"list", "-buildvcs=false", "-json", "--"}, targets...)
	// #nosec G204 -- target patterns are root-relative package scopes from scopeTargets, not executable names.
	cmd := exec.CommandContext(ctx, "go", args...)
	cmd.Dir = b.root
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		var scope engine.CoverageScope
		if scoped {
			scope.Targets = append([]string(nil), targets...)
		}
		scope.Detail = fmt.Sprintf("package inventory unavailable: go %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
		return scope
	}
	represented := make(map[string]coverage.Stat, len(profilePackages))
	for _, pkg := range profilePackages {
		represented[pkg] = coverage.Stat{}
	}
	inv := coverage.EvaluateInventory(&stdout, represented, targets, scoped)
	return engine.CoverageScope{
		Targets:       inv.Targets,
		Packages:      inv.Packages,
		Missing:       inv.Missing,
		OutsideModule: inv.OutsideModule,
		Complete:      inv.Complete,
		Detail:        inv.Detail,
	}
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
		case engine.ToolCommand:
			tallies, err = b.commandTallies(ctx, trusses)
		case engine.ToolProducer:
			tallies, err = b.producerTallies(ctx, trusses)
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
