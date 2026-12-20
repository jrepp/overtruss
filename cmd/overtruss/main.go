// Command overtruss is the single truss-check executable of the code
// truss method. It reads the truss registry, checks a change or inventories
// debt, and decides.
//
// The CLI is built as an affordance system: the bare command answers "what is
// enforced here and what do I do next", check infers its enforcement point
// and scope from the environment instead of demanding flags, artifacts land
// at conventional paths so journeys compose, and every hold cites the truss
// ID, the registry entry that governs it, and its waiver authority.
//
// Usage:
//
//	overtruss                     what is enforced here, and what to do next
//	overtruss check [paths]       gate a change; scope defaults to changed packages
//	overtruss audit [paths]       inventory debt for every mechanical truss
//	overtruss baseline TRUSS_CODE... record shrink-only allowances
//	overtruss plan [artifact]     audit artifact → ordered remediation groups
//
// Points: editor, hook, pre-commit, ci, nightly, review. The point is
// --point, else $OVERTRUSS_POINT — the harness hook contract — else ci.
// ci, pre-commit and review enforce (exit 1 unless the verdict is pass);
// other points advise and exit 0. Exit code 2 means a usage or environment
// error: the gate could not decide, which is never a pass.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jrepp/overtruss/internal/engine"
	"github.com/jrepp/overtruss/truss"
)

// exitCommandError is the CLI status for a usage, input, or execution error.
const exitCommandError = 2

const (
	registryDefault = "truss/registry.yml"
	artifactDir     = ".overtruss"
	artifactDefault = ".overtruss/result.json"
	auditDefault    = ".overtruss/audit.json"
	pointEnv        = "OVERTRUSS_POINT"

	architectureDir    = "truss"
	architectureTarget = "truss/architecture.yml"
	architectureGraph  = "truss/graph.json"

	flagRoot     = "--root"
	flagRegistry = "--registry"
	flagCoverage = "--coverage"
	flagOut      = "--out"

	registryMismatchDetail  = "produced under a different registry"
	coverageScopeCleanState = "clean"

	wholeModulePattern    = "./..."
	privateFileMode       = 0o600
	privateDirMode        = 0o750
	stateReasonCapacity   = 3
	checkDetailLimit      = 90
	auditSampleLimit      = 150
	auditDetailLimit      = 400
	coverageDetailLimit   = 120
	packageNameLimit      = 100
	millisecondsPerSecond = 1000
	reportLineWidth       = 80
	baselineExampleLimit  = 3
	ungovernedIssueLimit  = 5
	compileErrorLimit     = 160
	toolFailureLimit      = 300
	toolOutputTailLimit   = 400

	moduleManifestFile = "go.mod"
	goWorkFile         = "go.work"
	cargoManifestFile  = "Cargo.toml"
	noGoModuleReason   = "not applicable: no Go module here"
)

// version is set at build time via -ldflags "-X main.version=vX.Y.Z". It is
// empty for a plain go build and non-empty for a released binary.
var version string

// producerVersion records the installed version in evidence artifacts: the
// embedded build version, else the Go module version, else "(devel)".
func producerVersion() string {
	return resolveVersion(version, debug.ReadBuildInfo)
}

// resolveVersion picks the version to report from the embedded build version,
// then the Go module version, then the placeholder.
func resolveVersion(embedded string, readBuildInfo func() (*debug.BuildInfo, bool)) string {
	if embedded != "" {
		return embedded
	}
	if info, ok := readBuildInfo(); ok {
		module := &info.Main
		if module.Replace != nil {
			module = module.Replace
		}
		if module.Version != "" {
			return module.Version
		}
	}
	return "(devel)"
}

func main() {
	args := os.Args[1:]
	config := processConfig{base: os.Getenv(baseEnv), point: os.Getenv(pointEnv), environ: os.Environ()}
	command := "status"
	if len(args) > 0 {
		command, args = args[0], args[1:]
	}
	ctx := context.Background()
	var code int
	switch command {
	case "status":
		code = statusCmd(os.Stdout, os.Stderr, args, statusInputs{
			result: artifactDefault, audit: auditDefault, state: func() (string, bool, error) { return headState(gitIn(ctx, ".")) }})
	case "check":
		code = checkCmdWithConfig(ctx, args, config)
	case "audit":
		code = auditCmdWithConfig(ctx, os.Stdout, os.Stderr, args, config)
	case "report":
		code = combinedReportCmd(os.Stdout, os.Stderr, args)
	case "map":
		code = mapCmdWithConfig(ctx, os.Stdout, os.Stderr, args, config)
	case "graph":
		code = graphCmd(os.Stdout, os.Stderr, args)
	case "architecture":
		code = architectureCmd(os.Stdout, os.Stderr, args)
	case "contract":
		code = contractCmd(os.Stdout, os.Stderr, args)
	case "allowances":
		code = allowancesCmd(ctx, os.Stdout, os.Stderr, args)
	case "findings":
		code = findingsCmdWithConfig(ctx, os.Stdout, os.Stderr, args, config)
	case "llms":
		code = bootstrapCmd(os.Stdout, os.Stderr, args)
	case "manual":
		code = manualCmd(os.Stdout, os.Stderr, args)
	case "baseline":
		code = baselineCmdWithConfig(ctx, args, config)
	case "freeze":
		code = freezeCmdWithConfig(ctx, args, config)
	case "init":
		code = initCmd(os.Stdout, os.Stderr, args)
	case "plan":
		code = planCmd(os.Stdout, os.Stderr, args, auditDefault)
	case "version", "--version":
		say(os.Stdout, "overtruss %s\n", producerVersion())
		code = 0
	case "help", "-h", "--help":
		usage()
	default:
		fmt.Fprintf(os.Stderr, "overtruss: unknown command %q\n\n", command)
		usage()
		code = exitCommandError
	}
	os.Exit(code)
}

func usage() {
	fmt.Fprint(os.Stderr, `overtruss — structural checks for a codebase

  overtruss                     what is enforced here, and what to do next
  overtruss version             print the version
  overtruss init [--root DIR]   generate a project registry with default thresholds
  overtruss check [paths]       gate a change; scope defaults to changed packages
  overtruss audit [paths]       inventory debt for every mechanical truss;
                                 --root DIR audits another repository, against its
                                 own truss/registry.yml or else the built-in one;
                                 --json prints the artifact instead of the report
                                 --sample N samples history for change locality
  overtruss map [--out FILE]    audit the module and write the interactive Truss Map;
                                 keeps each run by commit in .overtruss/maps (--runs DIR),
                                 draws the previous run and each --compare PATH over it,
                                 --family NAME maps one family, --bundle FILE maps a
                                 bundle another language's CLI wrote
  overtruss report [--json] AUDIT.json ...   combine language audits into one report
  overtruss graph [--root DIR]  export a module-wide Go import graph as JSON
  overtruss architecture init [--root DIR]
                                 write truss/graph.json and seed truss/architecture.yml
  overtruss architecture validate [--root DIR]
                                 check the target is sound and name each violation
  overtruss architecture plan [--root DIR] [--out FILE]
                                 write the current→target move plan and print it
  overtruss allowances BASE_COMMIT CANDIDATE_COMMIT
                                 compare ratchet baselines and enforced policy from local commits
                                 exit 0: no growth; exit 1: baseline growth;
                                 exit 2: policy change requires approval; exit 3: invalid input
  overtruss findings TRUSS_CODE [path...]
                                 list every finding of one truss, one per line;
                                 paths keep only findings under them
  overtruss llms                print the embedded agent bootstrap guide
  overtruss manual [--out FILE]  the truss manual as one HTML page: each rule,
                                 what the gate reports, example code before and after
  overtruss baseline TRUSS_CODE... record shrink-only debt baselines (freeze alias)
  overtruss plan [artifact]     audit artifact → ordered remediation groups

points: editor, hook, pre-commit, ci, nightly, review
the point is --point, else $OVERTRUSS_POINT (the harness hook contract), else ci;
ci, pre-commit and review enforce (exit 1 unless pass), other points advise.
exit 2 means the gate could not decide; that is never a pass.
`)
}

// say prints one message to a command's output stream. A failed write to
// the terminal has no recovery and no better place to be reported, so the
// result is discarded here, once, rather than at every call.
func say(w io.Writer, format string, args ...any) {
	_, _ = fmt.Fprintf(w, format, args...)
}

func bootstrapCmd(stdout, stderr io.Writer, args []string) int {
	if len(args) != 0 {
		say(stderr, "usage: overtruss llms\n")
		return exitCommandError
	}
	if err := writeOutput(stdout, []byte(truss.Bootstrap())); err != nil {
		return outputFailure(stderr, "llms", err)
	}
	return 0
}

// manualCmd writes the truss manual carried by the binary.
func manualCmd(stdout, stderr io.Writer, args []string) int {
	fs := flag.NewFlagSet("manual", flag.ContinueOnError)
	out := fs.String("out", "", "write the page here (default: stdout)")
	if err := fs.Parse(args); err != nil {
		return exitCommandError
	}
	if fs.NArg() != 0 {
		return fail(fmt.Errorf("unexpected arguments: %s", strings.Join(fs.Args(), " ")))
	}
	if *out == "" {
		if err := writeOutput(stdout, truss.Manual()); err != nil {
			return outputFailure(stderr, "manual", err)
		}
		return 0
	}
	if err := os.WriteFile(*out, truss.Manual(), privateFileMode); err != nil {
		return fail(fmt.Errorf("write the manual: %w", err))
	}
	fmt.Printf("overtruss: manual written to %s\n", *out)
	return 0
}

// runFlags are the flags check and audit share.
type runFlags struct {
	registry, out, root, base, coverage string
	config                              processConfig
}

type processConfig struct {
	base, point string
	environ     []string
}

func (f *runFlags) register(fs *flag.FlagSet, outDefault string, config processConfig) {
	f.config = config
	fs.StringVar(&f.registry, "registry", "", "truss registry path, relative to --root (default: "+registryDefault+", then the built-in registry)")
	fs.StringVar(&f.out, "out", outDefault, "artifact path, relative to --root")
	fs.StringVar(&f.root, "root", ".", "repository root workers run in")
	fs.StringVar(&f.coverage, "coverage", coverageDefault, "coverage profile a test run wrote, relative to --root")
	fs.StringVar(&f.base, "base", config.base, "commit to diff against (default: $"+baseEnv+", then the merge base with main)")
}

// inRoot resolves a relative path against --root, so the registry a run
// reads and the artifact it writes belong to the repository it checked.
func (f *runFlags) inRoot(file string) string {
	if file == "" || filepath.IsAbs(file) {
		return file
	}
	return filepath.Join(f.root, file)
}

// registrySource is a loaded registry and where it came from.
type registrySource struct {
	reg *engine.Registry
	// label names the source for the reader: a path, or the built-in.
	label string
	// builtin is true when the repository has no registry of its own and
	// the one compiled into this binary was used.
	builtin bool
}

// loadRegistry resolves the registry for a run: the one named, else the
// repository's own, else the default this binary carries. A named registry
// that cannot be read is an error, never a fallback.
func (f *runFlags) loadRegistry() (registrySource, error) {
	src, err := resolveRegistry(f.registry, f.inRoot)
	if err == nil {
		for _, check := range src.reg.Trusses {
			if check.Control.Tool != engine.ToolCommand && check.Control.Tool != engine.ToolProducer && !strings.HasPrefix(string(check.ID), "go.") {
				return registrySource{}, fmt.Errorf("%s: this executable runs Go trusses", check.ID)
			}
		}
	}
	return src, err
}

func resolveRegistry(named string, inRoot func(string) string) (registrySource, error) {
	rel := registryDefault
	if named != "" {
		rel = named
	}
	file := inRoot(rel)
	if named == "" {
		_, err := os.Stat(file)
		if errors.Is(err, fs.ErrNotExist) {
			reg, parseErr := engine.ParseRegistry(truss.DefaultRegistry())
			return registrySource{reg: reg, label: "built-in default", builtin: true}, parseErr
		}
		if err != nil {
			return registrySource{}, fmt.Errorf("stat registry %s: %w", file, err)
		}
	}
	if err := refuseConflictedFile(file, rel); err != nil {
		return registrySource{}, err
	}
	reg, err := engine.LoadRegistry(file)
	return registrySource{reg: reg, label: file}, err
}

// errNeedsOwnRegistry refuses to gate or record a baseline against the built-in
// registry: both decide against controls the repository must own.
// bindings binds the registry to this run's root and inputs.
func (f *runFlags) bindings(ctx context.Context, reg *engine.Registry) bindings {
	b := newBindingsContext(ctx, f.root, reg, f.config.environ)
	if f.coverage != "" {
		b.coverage = f.coverage
	}
	return b
}

// withoutProfile maps each coverage truss to why an audit leaves it out,
// when no test run left a profile to read. An inventory of what the tests
// cover cannot be taken without running them, and the gate runs none.
func (f *runFlags) withoutProfile(reg *engine.Registry, exclude map[engine.Code]string) (map[engine.Code]string, error) {
	_, err := os.Stat(f.inRoot(f.coverage))
	if err == nil {
		return exclude, nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("stat coverage profile %s: %w", f.coverage, err)
	}
	for i := range reg.Trusses {
		if p := reg.Trusses[i]; p.Control.Tool == engine.ToolCoverage && p.Planned == "" {
			if exclude == nil {
				exclude = map[engine.Code]string{}
			}
			exclude[p.ID] = "it needs a coverage profile: `" + coverageCommand(f.coverage) + "`"
		}
	}
	return exclude, nil
}

func errNeedsOwnRegistry(command string) error {
	return fmt.Errorf("%s needs the repository's own %s; only `overtruss audit` runs against the built-in registry", command, registryDefault)
}

// fail reports an error the gate cannot decide past and returns exit code 2.
func fail(err error) int {
	fmt.Fprintf(os.Stderr, "overtruss: %s\n", strings.TrimPrefix(err.Error(), "overtruss: "))
	return exitCommandError
}

func checkCmdWithConfig(ctx context.Context, args []string, config processConfig) int {
	fs := flag.NewFlagSet("check", flag.ContinueOnError)
	var rf runFlags
	rf.register(fs, artifactDefault, config)
	pointFlag := fs.String("point", "", "enforcement point (default: $"+pointEnv+", then ci)")
	strict := fs.Bool("strict", false, "exit 1 on a non-pass verdict even at advisory points")
	dependents := fs.Bool("dependents", true, "also check the packages that import the packages in scope")
	var review reviewInputs
	fs.StringVar(&review.VerdictsPath, "verdicts", "", "review point: JSON array of recorded review verdicts")
	fs.StringVar(&review.System, "system", "", "review point: verdict system, such as the forge host")
	fs.StringVar(&review.PR, "pr", "", "review point: pull request the verdicts are for")
	fs.StringVar(&review.Head, "head", "", "review point: head commit the verdicts must be at (default: HEAD)")
	if err := fs.Parse(args); err != nil {
		return exitCommandError
	}
	src, err := rf.loadRegistry()
	if err != nil {
		return fail(err)
	}
	if src.builtin {
		return fail(errNeedsOwnRegistry("check"))
	}
	reg := src.reg
	if err := refuseConflicted(rf.root, trussInputs(reg)...); err != nil {
		return fail(err)
	}
	pt, err := resolvePoint(*pointFlag, config.point)
	if err != nil {
		return fail(err)
	}
	git := gitIn(ctx, rf.root)
	scope, err := resolveScope(rf.root, git, fs.Args(), rf.base, pt)
	if err != nil {
		return fail(err)
	}
	b := rf.bindings(ctx, reg)
	if *dependents && !scope.Whole && len(scope.Packages) > 0 {
		tree, err := b.tree()
		if err != nil {
			return fail(err)
		}
		scope = withDependents(scope, tree.PackageDirs(), tree.Importers)
	}
	if n := len(scope.Skipped); n > 0 {
		fmt.Fprintf(os.Stderr, "overtruss: %d changed file(s) in other Go modules are not covered (first: %s); the artifact lists them\n", n, scope.Skipped[0])
	}
	if scopeEmpty(scope) && pt != engine.PointReview {
		if len(scope.Files) > 0 && hasNonGoEnforcedTruss(reg, pt) {
			scope.Whole = true
		} else {
			fmt.Printf("overtruss: point=%s no governed Go change since %.12s; nothing to check\n", pt, scope.DiffBase)
			return 0
		}
	}
	fmt.Printf("overtruss: point=%s scope=%s\n", pt, describeScope(scope))

	head, dirty, err := headState(git)
	if err != nil {
		return fail(err)
	}
	if review.Head == "" {
		review.Head = head
	}
	run := engine.RunSpec{Point: pt, Kind: engine.KindEnforce, Scope: scope,
		Producer:   engine.Producer{Tool: "overtruss", Version: producerVersion()},
		HeadCommit: head, TreeDirty: dirty, Now: time.Now, Limit: runtime.NumCPU()}
	b.review = review
	b.scope = scope
	runner := workerRunner(b)
	res, runErr := engine.RunChecks(ctx, reg, run, runner)
	if res == nil {
		return fail(runErr)
	}
	if runErr != nil {
		fmt.Fprintln(os.Stderr, runErr)
	}
	verdict := engine.Evaluate(reg, res)
	if err := writeJSON(rf.inRoot(rf.out), res); err != nil {
		return fail(err)
	}
	printVerdict(reg, pt, rf.out, res, verdict)
	if verdict.Decision != engine.DecisionPass && (isEnforcing(pt) || *strict) {
		return 1
	}
	if !isEnforcing(pt) {
		fmt.Printf("overtruss: advisory at %s (--strict to enforce)\n", pt)
	}
	return 0
}

// resolveScope decides what a check covers. Explicit paths win. Otherwise
// the run covers the packages changed since the base.
func resolveScope(root string, git gitFunc, positional []string, base string, pt engine.Point) (engine.Scope, error) {
	if len(positional) > 0 {
		return explicitScope(root, positional)
	}
	return inferScope(root, git, base, pt)
}

// emitJSON writes v to file, or to stdout when file is empty.
func emitJSON(stdout io.Writer, file string, v any) error {
	if file != "" {
		return writeJSON(file, v)
	}
	enc := json.NewEncoder(stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return fmt.Errorf("overtruss: encode: %w", err)
	}
	return nil
}

func printVerdict(reg *engine.Registry, pt engine.Point, out string, res *engine.Result, v engine.Verdict) {
	writeVerdict(os.Stdout, reg, pt, out, res, v)
}

func writeVerdict(w io.Writer, reg *engine.Registry, pt engine.Point, out string, res *engine.Result, v engine.Verdict) {
	say(w, "overtruss: point=%s decision=%s trusses=%d requirements=%d\n",
		pt, v.Decision, len(v.Trusses), len(v.Requirements))
	if res != nil && res.Metrics != nil {
		say(w, "overtruss: gate took %d ms (%s); scope input paths: %d\n",
			res.Metrics.TotalMS, workerSummary(res.Metrics.Workers), res.Metrics.Files)
	}
	byID := map[engine.Code]engine.Truss{}
	for i := range reg.Trusses {
		byID[reg.Trusses[i].ID] = reg.Trusses[i]
	}
	outcomes := map[engine.Code]engine.TrussOutcome{}
	if res != nil {
		for _, o := range res.Outcomes {
			outcomes[o.TrussCode] = o
		}
	}
	codeWidth := 0
	for _, pd := range v.Trusses {
		codeWidth = max(codeWidth, len(pd.TrussCode))
	}
	for _, pd := range v.Trusses {
		outcome, hasOutcome := outcomes[pd.TrussCode]
		unrun := hasOutcome && outcome.Status == engine.StatusNotRun
		say(w, "  %-*s %-8s %-14s %s\n", codeWidth, pd.TrussCode, pd.Mode, pd.Decision, truncate(reportField(pd.Detail), checkDetailLimit))
		if pd.Decision == engine.DecisionHold || pd.Decision == engine.DecisionNeedsReview {
			say(w, "             → %s\n", affordance(byID, pd, unrun))
			if unrun {
				if reason := strings.TrimSpace(outcome.Detail); reason != "" {
					say(w, "             → cause: %s\n", truncate(reportField(firstLineOf(reason)), auditDetailLimit))
				}
			} else if fix := byID[pd.TrussCode].Fix; fix != "" && pd.Decision == engine.DecisionHold {
				say(w, "             → fix: %s\n", fix)
			}
		}
	}
	if out != "" {
		say(w, "overtruss: artifact written to %s\n", out)
	}
}

// affordance is the hold's next-action line: what the rule is, where it is
// governed, and who may waive it. Every hold is answerable from the registry.
func affordance(byID map[engine.Code]engine.Truss, pd engine.TrussDecision, unrun bool) string {
	p, ok := byID[pd.TrussCode]
	if !ok {
		return "not governed by " + registryDefault + " — update the registry or the runner"
	}
	line := p.Title + " · " + registryDefault + "#" + string(p.ID)
	switch {
	case p.WaiverRole != "":
		line += " · waivable only by " + p.WaiverRole
	case p.Mode == engine.ModeRatchet && unrun:
		line += " · check did not run; restore measurement before gating"
	case p.Mode == engine.ModeRatchet:
		line += " · fix unrecorded occurrences or request an allowance change"
	case p.Mode == engine.ModeObserve:
		line += " · observe mode: recorded, not blocking"
	}
	return line
}

func workerSummary(timings []engine.WorkerTiming) string {
	parts := make([]string, 0, len(timings))
	for _, w := range timings {
		parts = append(parts, fmt.Sprintf("%s %d ms/%dp", w.Kind, w.MS, w.Trusses))
	}
	sort.Strings(parts)
	return strings.Join(parts, ", ")
}

func hasNonGoEnforcedTruss(reg *engine.Registry, pt engine.Point) bool {
	for i := range reg.Trusses {
		p := &reg.Trusses[i]
		if p.EnforcedAt(pt) && (p.Control.Tool == engine.ToolProducer || p.Control.Tool == engine.ToolCommand) {
			return true
		}
	}
	return false
}

func isEnforcing(pt engine.Point) bool {
	return pt == engine.PointCI || pt == engine.PointPreCommit || pt == engine.PointReview
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func truncate(s string, n int) string {
	if n <= 0 {
		return ""
	}
	s = strings.ToValidUTF8(s, "\uFFFD")
	if len(s) <= n {
		return s
	}
	if n <= len("...") {
		return strings.Repeat(".", n)
	}
	cut := n - len("...")
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "..."
}

func firstLineOf(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	return line
}
