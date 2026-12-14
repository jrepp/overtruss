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

// statusInputs are the things the status command reads, injected so the
// command is testable without a repository or a git binary.
type statusInputs struct {
	registry string                                      // truss registry path; "" is the directory's own, else the built-in
	result   string                                      // last check artifact path
	audit    string                                      // audit artifact path
	state    func() (head string, dirty bool, err error) // current HEAD and working-tree state, read together
}

// statusCmd answers "what is enforced here and what do I do next". It runs
// no workers. A recorded artifact is reported as a current verdict only when
// it describes the current HEAD and registry and both the recorded and
// current trees are clean; otherwise its verdict is identified as recorded.
func statusCmd(stdout, stderr io.Writer, args []string, in statusInputs) int {
	if len(args) > 0 {
		say(stderr, "overtruss: status takes no arguments, got %q\n", args)
		return exitCommandError
	}
	src, err := resolveRegistry(in.registry, func(file string) string { return file })
	if err != nil {
		say(stderr, "overtruss: %v\nnext: run `overtruss init` to create %s (see docs/dev/trusses.md)\n", err, registryDefault)
		return exitCommandError
	}
	reg := src.reg
	counts := map[engine.Mode]int{}
	for i := range reg.Trusses {
		counts[reg.Trusses[i].Mode]++
	}
	say(stdout, "overtruss: %d trusses in %s\n", len(reg.Trusses), src.label)
	say(stdout, "  block %d · ratchet %d · review %d · observe %d\n",
		counts[engine.ModeBlock], counts[engine.ModeRatchet],
		counts[engine.ModeReview], counts[engine.ModeObserve])
	head := ""
	currentDirty := false
	if fileExists(in.audit) || fileExists(in.result) {
		var stateErr error
		head, currentDirty, stateErr = in.state()
		if stateErr != nil {
			head, currentDirty = "", false
		}
	}
	if res, ok := readResult(in.audit); ok && res.Kind == engine.KindAudit {
		line := auditLine(&res, in.audit, staleness(&res, reg.Digest, head), currentDirty)
		say(stdout, "%s\n", line+auditPlanSuffix(reg, &res))
	}
	if res, verdict, ok := lastRun(reg, in.result); ok {
		say(stdout, "%s\n", checkLine(&res, verdict, in.result, staleness(&res, reg.Digest, head), currentDirty))
	}
	say(stdout, "next:\n  overtruss map               explore this module in the offline Truss Map\n")
	if src.builtin {
		say(stdout, "  this directory has no %s; the registry built into overtruss applies\n", registryDefault)
		say(stdout, "  overtruss audit             inventory what the built-in trusses find here\n")
		say(stdout, "  overtruss audit --json      the same, as a %s artifact\n", engine.ResultSchema)
		return 0
	}
	say(stdout, "  overtruss check [paths]     gate a change\n")
	say(stdout, "  overtruss audit             inventory debt for every mechanical truss\n")
	say(stdout, "  overtruss plan [artifact]   audit artifact → ordered remediation groups\n")
	return 0
}

// staleness reports why an artifact does not describe the current state, or
// "" when it does. An artifact that records no head or registry digest, and
// a HEAD that cannot be read, are stale: currency that cannot be confirmed
// is not currency.
func staleness(res *engine.Result, registryDigest, head string) string {
	switch {
	case res.RegistryDigest == "" || res.RegistryDigest != registryDigest:
		return registryMismatchDetail
	case head == "":
		return "current HEAD cannot be read"
	case res.HeadCommit == "":
		return "records no head commit"
	case res.HeadCommit != head:
		return fmt.Sprintf("HEAD is now %.12s", head)
	}
	return ""
}

// provenance states what an artifact describes: its point, its head commit
// and whether the tree it ran on had uncommitted changes.
func provenance(res *engine.Result) string {
	head, tree := "unknown", "clean tree"
	if res.HeadCommit != "" {
		head = fmt.Sprintf("%.12s", res.HeadCommit)
	}
	if res.TreeDirty {
		tree = "dirty tree"
	}
	return fmt.Sprintf("point=%s head=%s %s", res.Point, head, tree)
}

func checkLine(res *engine.Result, verdict engine.Verdict, path, stale string, currentDirty bool) string {
	if stale != "" {
		return fmt.Sprintf("  last check: STALE, no current verdict (%s; %s) — %s; re-run `overtruss check`",
			provenance(res), stale, path)
	}
	if currentDirty || res.TreeDirty {
		reasons := make([]string, 0, stateReasonCapacity)
		if currentDirty {
			reasons = append(reasons, "current working tree has uncommitted changes")
		}
		if res.TreeDirty {
			reasons = append(reasons, "recorded run used uncommitted changes")
		}
		if verdict.Reason != "" {
			reasons = append(reasons, verdict.Reason)
		}
		return fmt.Sprintf("  last check: recorded-only; current verdict unconfirmed (%s; recorded %s, %s, %d ms, %d trusses) — %s",
			strings.Join(reasons, "; "), verdict.Decision, provenance(res), runMS(res), len(verdict.Trusses), path)
	}
	if verdict.Decision == engine.DecisionHold && len(verdict.Trusses) == 0 {
		return fmt.Sprintf("  last check: hold (%s): %s — %s", provenance(res), verdict.Reason, path)
	}
	return fmt.Sprintf("  last check: %s (%s) in %d ms (%d trusses) — %s",
		verdict.Decision, provenance(res), runMS(res), len(verdict.Trusses), path)
}

func auditLine(res *engine.Result, path, stale string, currentDirty bool) string {
	counts := auditCounts(res)
	status := fmt.Sprintf("%d trusses with findings; %d clean; %d not run; %d excluded", counts.findings, counts.clean, counts.notRun, counts.excluded)
	context := fmt.Sprintf("scope=%s; %s", auditScope(res.Scope), provenance(res))
	if stale != "" {
		return fmt.Sprintf("  recorded audit: STALE (%s; %s; %s) — %s; re-run `overtruss audit`", status, context, stale, path)
	}
	if currentDirty || res.TreeDirty {
		reasons := make([]string, 0, stateReasonCapacity)
		if currentDirty {
			reasons = append(reasons, "current working tree has uncommitted changes")
		}
		if res.TreeDirty {
			reasons = append(reasons, "recorded audit used uncommitted changes")
		}
		return fmt.Sprintf("  recorded audit: current state unconfirmed (%s; %s; %s) — %s", status, context, strings.Join(reasons, "; "), path)
	}
	return fmt.Sprintf("  recorded audit: %s (%s) — %s", status, context, path)
}

const (
	statusPlanProblemLimit  = 3
	statusPlanProblemLength = 180
)

// auditPlanSuffix summarizes what the pure planner can derive from an audit
// bound to the currently loaded registry. It intentionally runs no workers.
func auditPlanSuffix(reg *engine.Registry, res *engine.Result) string {
	if res.RegistryDigest == "" || reg.Digest == "" || res.RegistryDigest != reg.Digest {
		return ""
	}
	plan, _ := engine.PlanRemediation(reg, res)
	if plan == nil {
		return "\n    recorded remediation planning unavailable"
	}
	if plan.Complete {
		return "\n    recorded remediation planning: complete for " + auditScope(res.Scope)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "\n    recorded remediation planning: incomplete (%d issue(s)); counts above are raw recorded outcomes", len(plan.Problems))
	for _, problem := range plan.Problems[:min(len(plan.Problems), statusPlanProblemLimit)] {
		fmt.Fprintf(&b, "\n      planning issue: %s", truncate(problem, statusPlanProblemLength))
	}
	if remaining := len(plan.Problems) - statusPlanProblemLimit; remaining > 0 {
		fmt.Fprintf(&b, "\n      and %d more planning issue(s)", remaining)
	}
	return b.String()
}

func auditScope(scope engine.Scope) string {
	if !scope.Whole && scope.DiffBase == "" && len(scope.Files) == 0 && len(scope.Packages) == 0 {
		return "unspecified"
	}
	if !scope.Whole && scope.DiffBase == "" && len(scope.Files) == 0 && len(scope.Packages) > 0 {
		return fmt.Sprintf("%d package(s)", len(scope.Packages))
	}
	return describeScope(scope)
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
			if !strings.HasPrefix(string(check.ID), "go.") {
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
		fmt.Printf("overtruss: point=%s no governed Go change since %.12s; nothing to check\n", pt, scope.DiffBase)
		return 0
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

// runAudit inventories a scope without making a Git commit a prerequisite. A
// directory outside a repository is still auditable, with its commit unknown.
func runAudit(ctx context.Context, stderr io.Writer, rf runFlags, src registrySource, scope engine.Scope, b bindings) (*engine.Result, error) {
	reg := src.reg
	head, dirty, err := headState(gitIn(ctx, rf.root))
	if err != nil {
		say(stderr, "overtruss: no git commit to bind the audit to (%s); auditing the files as they are\n", firstLineOf(err.Error()))
		head, dirty = "", false
	}
	run := engine.RunSpec{Point: engine.PointNightly, Kind: engine.KindAudit, Scope: scope,
		Producer:   engine.Producer{Tool: "overtruss", Version: producerVersion()},
		HeadCommit: head, TreeDirty: dirty, Now: time.Now, Limit: runtime.NumCPU()}
	if src.builtin {
		run.Exclude = repositoryBound(reg)
	}
	run.Exclude, err = rf.withoutProfile(reg, run.Exclude)
	if err != nil {
		return nil, err
	}
	run.Exclude = withoutLayerRule(rf.root, reg, run.Exclude)
	run.Exclude = withoutGoModule(rf.root, reg, run.Exclude)
	b.scope = scope
	return engine.RunChecks(ctx, reg, run, workerRunner(b))
}

// withoutGoModule excludes every Go truss when the root holds no Go module:
// the trusses do not apply there, and their workers would only fail. The
// reason is an exclusion, not a worker failure, so the audit stays an
// inventory of what applies instead of a list of broken workers.
func withoutGoModule(root string, reg *engine.Registry, exclude map[engine.Code]string) map[engine.Code]string {
	if !noGoModuleAt(root) {
		return exclude
	}
	for i := range reg.Trusses {
		id := reg.Trusses[i].ID
		if !strings.HasPrefix(string(id), "go.") {
			continue
		}
		if exclude == nil {
			exclude = map[engine.Code]string{}
		}
		exclude[id] = noGoModuleReason
	}
	return exclude
}

// noGoModuleAt reports whether the root holds no Go module the go tool could
// resolve: neither a go.mod nor a go.work at the root.
func noGoModuleAt(root string) bool {
	for _, name := range []string{moduleManifestFile, goWorkFile} {
		if _, err := os.Stat(filepath.Join(root, name)); err == nil {
			return false
		}
	}
	return true
}

// repositoryBound maps each truss the built-in registry cannot run in a
// foreign repository to the reason.
func repositoryBound(reg *engine.Registry) map[engine.Code]string {
	bound := map[engine.Code]string{}
	for i := range reg.Trusses {
		if usesAllowlist(&reg.Trusses[i]) {
			bound[reg.Trusses[i].ID] = "it needs the repository’s recorded allowlist"
			continue
		}
		if why := reg.Trusses[i].RepositoryBound(); why != "" {
			bound[reg.Trusses[i].ID] = why
		}
	}
	return bound
}

// planCmd turns an audit artifact into an ordered remediation plan. Exit 0
// is a complete plan; 1 is a plan that could not account for every audit
// outcome; 2 is no plan at all.
func planCmd(stdout, stderr io.Writer, args []string, auditPath string) int {
	fs := flag.NewFlagSet("plan", flag.ContinueOnError)
	fs.SetOutput(stderr)
	registryPath := fs.String("registry", "", "truss registry path (default: "+registryDefault+", then the built-in registry)")
	out := fs.String("out", "", "write the plan JSON here (default: stdout)")
	if err := fs.Parse(args); err != nil {
		return exitCommandError
	}
	if fs.NArg() > 1 {
		say(stderr, "overtruss: plan takes at most one artifact path, got %q\n", fs.Args())
		return exitCommandError
	}
	src, err := resolveRegistry(*registryPath, func(file string) string { return file })
	if err != nil {
		say(stderr, "%v\n", err)
		return exitCommandError
	}
	reg := src.reg
	path, err := resolveAuditArtifact(fs.Arg(0), auditPath)
	if err != nil {
		say(stderr, "overtruss: %v\n", err)
		return exitCommandError
	}
	data, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		say(stderr, "overtruss: %v\n", err)
		return exitCommandError
	}
	var res engine.Result
	if err := json.Unmarshal(data, &res); err != nil {
		say(stderr, "overtruss: %s is not a truss-result artifact: %v\n", path, err)
		return exitCommandError
	}
	plan, planErrs := engine.PlanRemediation(reg, &res)
	for _, perr := range planErrs {
		say(stderr, "%v\n", perr)
	}
	if plan == nil {
		return exitCommandError
	}
	if err := emitJSON(stdout, *out, plan); err != nil {
		say(stderr, "%v\n", err)
		return exitCommandError
	}
	if *out == "" {
		printPlan(stderr, plan)
	} else {
		printPlan(stdout, plan)
	}
	if len(planErrs) > 0 {
		say(stderr, "overtruss: the plan is incomplete: %d audit outcome(s) could not be planned\n", len(planErrs))
		return 1
	}
	return 0
}

// resolveAuditArtifact implements the plan affordance: an explicit path,
// else the conventional audit artifact. Only an audit plans, so there is no
// fallback to a check artifact.
func resolveAuditArtifact(explicit, auditPath string) (string, error) {
	if explicit != "" {
		return explicit, nil
	}
	if fileExists(auditPath) {
		return auditPath, nil
	}
	return "", fmt.Errorf("no audit artifact at %s; run `overtruss audit` to produce one, or pass a path: overtruss plan <artifact>", auditPath)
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
	fmt.Printf("overtruss: point=%s decision=%s trusses=%d requirements=%d\n",
		pt, v.Decision, len(v.Trusses), len(v.Requirements))
	if res != nil && res.Metrics != nil {
		fmt.Printf("overtruss: gate took %d ms (%s); scope input paths: %d\n",
			res.Metrics.TotalMS, workerSummary(res.Metrics.Workers), res.Metrics.Files)
	}
	byID := map[engine.Code]engine.Truss{}
	for i := range reg.Trusses {
		byID[reg.Trusses[i].ID] = reg.Trusses[i]
	}
	codeWidth := 0
	for _, pd := range v.Trusses {
		codeWidth = max(codeWidth, len(pd.TrussCode))
	}
	for _, pd := range v.Trusses {
		fmt.Printf("  %-*s %-8s %-14s %s\n", codeWidth, pd.TrussCode, pd.Mode, pd.Decision, truncate(reportField(pd.Detail), checkDetailLimit))
		if pd.Decision == engine.DecisionHold || pd.Decision == engine.DecisionNeedsReview {
			fmt.Printf("             → %s\n", affordance(byID, pd))
			if fix := byID[pd.TrussCode].Fix; fix != "" && pd.Decision == engine.DecisionHold {
				fmt.Printf("             → fix: %s\n", fix)
			}
		}
	}
	if out != "" {
		fmt.Printf("overtruss: artifact written to %s\n", out)
	}
}

// affordance is the hold's next-action line: what the rule is, where it is
// governed, and who may waive it. Every hold is answerable from the registry.
func affordance(byID map[engine.Code]engine.Truss, pd engine.TrussDecision) string {
	p, ok := byID[pd.TrussCode]
	if !ok {
		return "not governed by " + registryDefault + " — update the registry or the runner"
	}
	line := p.Title + " · " + registryDefault + "#" + string(p.ID)
	switch {
	case p.WaiverRole != "":
		line += " · waivable only by " + p.WaiverRole
	case p.Mode == engine.ModeRatchet:
		line += " · fix unrecorded occurrences or request an allowance change"
	case p.Mode == engine.ModeObserve:
		line += " · observe mode: recorded, not blocking"
	}
	return line
}

func printPlan(w io.Writer, p *engine.Plan) {
	digest := p.RegistryDigest
	if digest == "" {
		digest = "unrecorded"
	}
	say(w, "overtruss: plan from registry %.12s (%d groups)\n", digest, len(p.Groups))
	if !p.RegistryBound {
		say(w, "  registry match unverified: a digest was unavailable\n")
	}
	say(w, "  audit commit: %s\n", commitLine(p.SourceCommit, p.SourceTreeDirty))
	say(w, "  audit scope: %s\n", auditScope(p.SourceScope))
	for _, ratchet := range p.EmptyRatchets {
		say(w, "  %s was clean with an empty baseline at audit time. Registry promotion criterion: %s\n", ratchet.TrussCode, reportField(ratchet.PromoteWhen))
	}
	for _, e := range p.Excluded {
		say(w, "  excluded %s: %s\n", e.TrussCode, reportField(e.Reason))
	}
	for _, g := range p.Groups {
		after := ""
		if len(g.After) > 0 {
			after = " after=[" + strings.Join(g.After, ",") + "]"
		}
		say(w, "  %-16s %-10s debt=%-4d %s%s\n", g.Key, g.Phase, g.DebtCount, reportField(g.Title), after)
		if g.CoverageScope != nil {
			say(w, "    coverage: %s\n", coverageScopeSummary(g.CoverageScope))
		}
	}
}

type auditTrussCounts struct {
	findings int
	clean    int
	notRun   int
	excluded int
}

// auditCounts reports truss outcome categories without adding counts whose
// units differ by control. Exclusions have no outcome and are counted apart.
func auditCounts(res *engine.Result) auditTrussCounts {
	var counts auditTrussCounts
	for _, o := range res.Outcomes {
		switch {
		case o.Status == engine.StatusNotRun:
			counts.notRun++
		case o.NewCount+o.ExistingCount > 0:
			counts.findings++
		default:
			counts.clean++
		}
	}
	counts.excluded = len(res.Excluded)
	return counts
}

// lastRun reads the last check artifact and judges it against the registry.
// An audit artifact at that path is not a check and is not reported as one.
func lastRun(reg *engine.Registry, path string) (engine.Result, engine.Verdict, bool) {
	res, ok := readResult(path)
	if !ok || res.Kind == engine.KindAudit {
		return engine.Result{}, engine.Verdict{}, false
	}
	return res, engine.Evaluate(reg, &res), true
}

func runMS(res *engine.Result) int64 {
	if res == nil || res.Metrics == nil {
		return 0
	}
	return res.Metrics.TotalMS
}

func workerSummary(timings []engine.WorkerTiming) string {
	parts := make([]string, 0, len(timings))
	for _, w := range timings {
		parts = append(parts, fmt.Sprintf("%s %d ms/%dp", w.Kind, w.MS, w.Trusses))
	}
	sort.Strings(parts)
	return strings.Join(parts, ", ")
}

// readResult reads a truss-result artifact. A missing, unreadable or
// foreign file reads as "no artifact".
func readResult(path string) (engine.Result, bool) {
	data, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		return engine.Result{}, false
	}
	var res engine.Result
	if json.Unmarshal(data, &res) != nil || res.Schema != engine.ResultSchema {
		return engine.Result{}, false
	}
	return res, true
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
