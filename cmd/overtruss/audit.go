package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math/rand"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/jrepp/overtruss/internal/engine"
)

// auditCmd inventories standing debt: every mechanical truss runs over the
// whole module (or the given paths), whatever its mode. Stdout is a report a
// person or an agent can read; --json makes it the artifact instead. An
// audit exits 1 only when a check did not run; debt itself is the expected
// content of an inventory.
//
// A repository with no registry of its own is audited against the built-in
// one. Trusses whose control only exists in the owning repository are
// excluded and listed, and nothing is written into the audited tree unless
// --out asks for it.
func auditCmdWithConfig(ctx context.Context, stdout, stderr io.Writer, args []string, config processConfig) int {
	fs := flag.NewFlagSet("audit", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var rf runFlags
	rf.register(fs, "", config)
	asJSON := fs.Bool("json", false, "print the truss-result artifact as JSON instead of the report")
	polyglot := fs.Bool("polyglot", false, "discover and run installed language producers across the root")
	sampleCount := fs.Int("sample", 0, "sample N eligible commits for a change-locality report")
	sampleSeed := fs.Int64("sample-seed", 1, "reproducible random seed for history sampling")
	sampleOut := fs.String("sample-out", "", "write detailed change-locality report to this path (relative to --root)")
	if err := fs.Parse(args); err != nil {
		return exitCommandError
	}
	if *sampleCount < 0 || (*sampleCount == 0 && *sampleOut != "") || (*sampleCount > 0 && *asJSON) {
		say(stderr, "overtruss: --sample must be positive with --sample-out; --sample cannot be combined with --json\n")
		return exitCommandError
	}
	if *polyglot {
		if *sampleCount > 0 || fs.NArg() > 0 {
			say(stderr, "overtruss: --polyglot audits the whole root and cannot be combined with paths or --sample\n")
			return exitCommandError
		}
		return polyglotAuditCmd(ctx, stdout, stderr, rf, *asJSON)
	}
	var sample localitySample
	if *sampleCount > 0 {
		git := gitIn(ctx, rf.root)
		head, err := git("rev-parse", "--verify", "HEAD^{commit}")
		if err != nil {
			say(stderr, "overtruss: sampling requires a Git HEAD: %v\n", err)
			return exitCommandError
		}
		sample, err = sampleHistory(git, strings.TrimSpace(head), *sampleCount, *sampleSeed)
		if err != nil {
			say(stderr, "overtruss: sample history: %v\n", err)
			return exitCommandError
		}
	}
	src, err := rf.loadRegistry()
	if err != nil {
		return fail(err)
	}
	reg := src.reg
	if rf.out == "" && !src.builtin {
		rf.out = auditDefault
	}
	if err := validateAuditOutputs(rf, *sampleOut); err != nil {
		say(stderr, "overtruss: %v\n", err)
		return exitCommandError
	}
	scope := engine.Scope{Whole: true}
	if fs.NArg() > 0 {
		if scope, err = explicitScope(rf.root, fs.Args()); err != nil {
			say(stderr, "overtruss: %v\n", err)
			return exitCommandError
		}
	}
	res, runErr := runAudit(ctx, stderr, rf, src, scope, rf.bindings(ctx, reg))
	if res == nil {
		return fail(runErr)
	}
	if runErr != nil {
		say(stderr, "%v\n", runErr)
	}
	if rf.out != "" {
		if err := writeJSON(rf.inRoot(rf.out), res); err != nil {
			return fail(err)
		}
	}
	if *asJSON {
		if err := emitJSON(stdout, "", res); err != nil {
			return fail(err)
		}
	} else {
		root, absErr := filepath.Abs(rf.root)
		if absErr != nil {
			root = rf.root
		}
		report := bufio.NewWriter(stdout)
		writeAuditReport(report, reg, res, auditContext{root: root, registry: src.label, artifact: rf.out, rustHint: rustCheckerHint(res, root)})
		if err := report.Flush(); err != nil {
			say(stderr, "overtruss: write audit report: %v\n", err)
			return exitCommandError
		}
	}
	if *sampleCount > 0 {
		if code := writeAuditSample(stdout, stderr, rf, *sampleOut, sample); code != 0 {
			return code
		}
	}
	return auditExit(res)
}

func writeAuditSample(stdout, stderr io.Writer, rf runFlags, sampleOut string, sample localitySample) int {
	var detail strings.Builder
	writeLocalitySample(&detail, sample, true)
	var output strings.Builder
	if sampleOut != "" {
		if err := os.WriteFile(rf.inRoot(sampleOut), []byte(detail.String()), privateFileMode); err != nil {
			say(stderr, "overtruss: write sample report: %v\n", err)
			return exitCommandError
		}
		writeLocalitySample(&output, sample, false)
		say(&output, "  detailed report: %s\n", reportField(sampleOut))
	} else {
		output.WriteString(detail.String())
	}
	if _, err := io.WriteString(stdout, output.String()); err != nil {
		say(stderr, "overtruss: write sample report: %v\n", err)
		return exitCommandError
	}
	return 0
}

func auditExit(res *engine.Result) int {
	for _, o := range res.Outcomes {
		if o.Status == engine.StatusNotRun {
			return 1
		}
	}
	return 0
}

func validateAuditOutputs(rf runFlags, sampleOut string) error {
	if sampleOut != "" && rf.out != "" {
		samplePath, err1 := filepath.Abs(rf.inRoot(sampleOut))
		auditPath, err2 := filepath.Abs(rf.inRoot(rf.out))
		if err1 != nil || err2 != nil {
			return errors.New("cannot resolve report paths")
		}
		sampleInfo, sampleErr := os.Stat(samplePath)
		auditInfo, auditErr := os.Stat(auditPath)
		if samplePath == auditPath || (sampleErr == nil && auditErr == nil && os.SameFile(sampleInfo, auditInfo)) {
			return errors.New("--sample-out and --out must name different files")
		}
	}
	return nil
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

func polyglotAuditCmd(ctx context.Context, stdout, stderr io.Writer, rf runFlags, asJSON bool) int {
	src, err := rf.loadRegistry()
	if err != nil {
		return fail(err)
	}
	b := rf.bindings(ctx, src.reg)
	var inputs []auditInput
	exit := 0
	if !noGoModuleAt(rf.root) {
		res, runErr := runAudit(ctx, stderr, rf, src, engine.Scope{Whole: true}, b)
		if res == nil {
			return fail(runErr)
		}
		raw, marshalErr := json.Marshal(res)
		if marshalErr != nil {
			return fail(marshalErr)
		}
		inputs = append(inputs, auditInput{Source: "go", Audit: raw, result: *res})
		if auditExit(res) != 0 {
			exit = 1
		}
	}
	for _, candidate := range []struct {
		marker   string
		producer string
		label    string
	}{
		{cargoManifestFile, "overtruss-rust", "rust"},
		{"overtruss-web.json", "overtruss-web", "web"},
		{"overtruss-node.json", "overtruss-node", "node"},
		{"package.json", "overtruss-node", "node"},
		{"overtruss-python.json", "overtruss-python", "python"},
		{"pyproject.toml", "overtruss-python", "python"},
	} {
		if _, statErr := os.Stat(filepath.Join(rf.root, candidate.marker)); statErr != nil {
			continue
		}
		alreadyRan := false
		for _, existing := range inputs {
			if existing.Source == candidate.label {
				alreadyRan = true
				break
			}
		}
		if alreadyRan {
			continue
		}
		res, raw, prodErr := b.execProducerAudit(ctx, candidate.producer)
		if prodErr != nil {
			say(stderr, "overtruss: skipping %s (%v)\n", candidate.producer, prodErr)
			continue
		}
		inputs = append(inputs, auditInput{Source: candidate.label, Audit: raw, result: res})
		if auditExit(&res) != 0 {
			exit = 1
		}
	}
	if len(inputs) == 0 {
		say(stderr, "overtruss: no supported project manifests or installed producers found at %s\n", rf.root)
		return exitCommandError
	}
	return emitCombinedReport(stdout, asJSON, inputs, exit)
}

type sampledCommit struct {
	sha, subject      string
	production, tests []string
}

type localitySample struct {
	head       string
	seed       int64
	population int
	commits    []sampledCommit
}

// sampleHistory samples commits, not logical changes. Git's NUL-delimited
// output preserves path names including whitespace and newlines. Git places
// an empty field and newline between formatted commit metadata and paths; an
// empty field also marks the next commit or the final terminator.
func sampleHistory(git gitFunc, head string, count int, seed int64) (localitySample, error) {
	result := localitySample{head: head, seed: seed}
	out, err := git("log", "--no-merges", "--topo-order", "--format=%x00%H%x00%s%x00", "--name-only", "-z", "--no-renames", head, "--")
	if err != nil {
		return result, err
	}
	parts := strings.Split(out, "\x00")
	var eligible []sampledCommit
	for i := 0; i < len(parts); {
		if parts[i] != "" || i+2 >= len(parts) || parts[i+1] == "" {
			return result, errors.New("unexpected git log output")
		}
		c := sampledCommit{sha: parts[i+1], subject: parts[i+2]}
		i += 3
		if i >= len(parts) || parts[i] != "" {
			return result, errors.New("unexpected git log path separator")
		}
		i++
		if i < len(parts) {
			parts[i] = strings.TrimPrefix(parts[i], "\n")
		}
		for i < len(parts) && parts[i] != "" {
			p := parts[i]
			if sourcePath(p) {
				if testPath(p) {
					c.tests = append(c.tests, p)
				} else {
					c.production = append(c.production, p)
				}
			}
			i++
		}
		if len(c.production)+len(c.tests) > 0 {
			eligible = append(eligible, c)
		}
		if i == len(parts)-1 {
			break
		}
	}
	result.population = len(eligible)
	if count > len(eligible) {
		return result, fmt.Errorf("requested %d samples but only %d commits are eligible", count, len(eligible))
	}
	rng := rand.New(rand.NewSource(seed))
	for _, idx := range rng.Perm(len(eligible))[:count] {
		result.commits = append(result.commits, eligible[idx])
	}
	return result, nil
}

func sourcePath(p string) bool {
	switch strings.ToLower(path.Ext(p)) {
	case ".go", ".c", ".h", ".cc", ".cpp", ".hpp", ".rs", ".py", ".js", ".jsx", ".ts", ".tsx", ".java", ".kt", ".swift", ".rb", ".sh", ".sql":
		return true
	}
	return false
}

func testPath(p string) bool {
	p = strings.ToLower(p)
	for _, component := range strings.Split(p, "/") {
		switch component {
		case "test", "tests", "testdata", "fixtures", "__tests__":
			return true
		}
	}
	base := path.Base(p)
	return strings.Contains(base, "_test.") || strings.Contains(base, ".test.") || strings.Contains(base, ".spec.") || strings.HasPrefix(base, "test_")
}

func units(paths []string) []string {
	set := make(map[string]bool)
	for _, p := range paths {
		set[path.Dir(p)] = true
	}
	result := make([]string, 0, len(set))
	for p := range set {
		result = append(result, p)
	}
	sort.Strings(result)
	return result
}

func writeLocalitySample(w io.Writer, s localitySample, details bool) {
	say(w, "\nCHANGE LOCALITY SAMPLE\n  HEAD: %s\n  seed: %d; sampled: %d of %d eligible commits\n", s.head, s.seed, len(s.commits), s.population)
	say(w, "  population: non-merge commits in locally available history reachable from HEAD that change at least one recognized source path (including tests); renames count as deletion and addition.\n")
	say(w, "  source extensions: .go .c .h .cc .cpp .hpp .rs .py .js .jsx .ts .tsx .java .kt .swift .rb .sh .sql\n")
	say(w, "  units are path directories; test-like paths use test/testdata/fixture directory or test filename conventions.\n")
	say(w, "  commits approximate changes; directory grouping does not trace semantic ownership. This descriptive sample cannot establish a blocking threshold.\n")
	hist := make(map[int]int)
	for _, c := range s.commits {
		hist[len(units(c.production))]++
	}
	keys := make([]int, 0, len(hist))
	for k := range hist {
		keys = append(keys, k)
	}
	sort.Ints(keys)
	say(w, "  histogram: distinct production directories -> commits\n")
	for _, k := range keys {
		say(w, "    %d -> %d\n", k, hist[k])
	}
	if !details {
		return
	}
	for _, c := range s.commits {
		say(w, "\n  %s %s\n", c.sha, reportField(c.subject))
		for _, group := range []struct {
			name  string
			paths []string
		}{{"production", c.production}, {"test-like", c.tests}} {
			say(w, "    %s: %d paths, %d directories\n", group.name, len(group.paths), len(units(group.paths)))
			for _, unit := range units(group.paths) {
				say(w, "      %s/\n", reportField(unit))
				for _, p := range group.paths {
					if path.Dir(p) == unit {
						say(w, "        %q\n", p)
					}
				}
			}
		}
	}
}
