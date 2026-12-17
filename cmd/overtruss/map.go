package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jrepp/overtruss/go/scan"
	"github.com/jrepp/overtruss/go/typed"
	"github.com/jrepp/overtruss/internal/engine"
	"github.com/jrepp/overtruss/internal/trussmap"
	"github.com/jrepp/overtruss/truss"
)

const mapUsage = "usage: overtruss map [--root DIR] [--registry FILE] [--coverage FILE] [--generate-coverage=false] [--out FILE] [--data FILE] [--family NAME] [--compare PATH]... [--runs DIR] [--bundle FILE]\n"

// stringList is a flag that may be given more than once.
type stringList []string

func (l *stringList) String() string     { return strings.Join(*l, ",") }
func (l *stringList) Set(s string) error { *l = append(*l, s); return nil }

// mapRule is one truss of the catalog with what the audit measured for it.
type mapRule struct {
	engine.Truss
	Outcome       engine.TrussOutcome
	Lines         []scan.Finding
	Allowed       int
	Growth, Stale []string
}

// mapFlags are the map's own flags, beside the shared run flags.
type mapFlags struct {
	generateCoverage *bool
	data, family     *string
	runs, bundle     *string
	compare          stringList
}

func (f *mapFlags) register(flags *flag.FlagSet) {
	f.generateCoverage = flags.Bool("generate-coverage", true, "run go test to generate a temporary profile when the default profile is missing")
	f.data = flags.String("data", "", "also write the overtruss/map/v1 bundle to this path, relative to --root")
	f.family = flags.String("family", "", "map one truss family, such as architecture (default: every family)")
	flags.Var(&f.compare, "compare", "lay another map run over this one: a run directory, a directory of runs, or a repository where the map has run (repeatable)")
	f.runs = flags.String("runs", trussmap.RunsDir, "keep this run, named after its commit, under this directory relative to --root; empty keeps none")
	f.bundle = flags.String("bundle", "", "map an overtruss/map/v1 bundle another CLI wrote, such as `overtruss-rust map`, instead of auditing a Go module")
}

func mapCmdWithConfig(ctx context.Context, stdout, stderr io.Writer, args []string, config processConfig) int {
	flags := flag.NewFlagSet("map", flag.ContinueOnError)
	flags.SetOutput(stderr)
	var rf runFlags
	rf.register(flags, ".overtruss/map.html", config)
	var mf mapFlags
	mf.register(flags)
	if err := flags.Parse(args); err != nil {
		return exitCommandError
	}
	if flags.NArg() != 0 || rf.out == "" {
		say(stderr, mapUsage)
		return exitCommandError
	}
	var (
		bundle trussmap.Bundle
		exit   int
		err    error
	)
	if *mf.bundle != "" {
		bundle, exit, err = mapFromBundle(rf.inRoot(*mf.bundle), *mf.family)
	} else {
		bundle, exit, err = auditGoMap(ctx, stdout, stderr, flags, &rf, &mf)
	}
	if err != nil {
		return fail(err)
	}
	if err := keepMap(ctx, stdout, stderr, rf, mf, &bundle); err != nil {
		return fail(err)
	}
	return exit
}

// mapFromBundle reads a bundle another language's CLI wrote. Its exit is the
// audit's: 1 when a check could not run.
func mapFromBundle(file, family string) (trussmap.Bundle, int, error) {
	bundle, err := trussmap.ReadBundle(file)
	if err != nil {
		return bundle, exitCommandError, err
	}
	if family != "" {
		if bundle, err = trussmap.ForFamily(bundle, family); err != nil {
			return bundle, exitCommandError, err
		}
	}
	return bundle, auditExit(bundle.Result), nil
}

// auditGoMap audits the Go module at --root and projects it through the Go
// adapter onto a bundle.
func auditGoMap(ctx context.Context, stdout, stderr io.Writer, flags *flag.FlagSet, rf *runFlags, mf *mapFlags) (trussmap.Bundle, int, error) {
	src, err := rf.loadRegistry()
	if err != nil {
		return trussmap.Bundle{}, exitCommandError, err
	}
	if *mf.family != "" {
		if err := keepFamily(src.reg, *mf.family); err != nil {
			return trussmap.Bundle{}, exitCommandError, err
		}
	}
	b := rf.bindings(ctx, src.reg)
	tree, err := b.tree()
	if err != nil {
		return trussmap.Bundle{}, exitCommandError, err
	}
	if tree.Module == "" {
		return trussmap.Bundle{}, exitCommandError, errors.New("map requires a Go module root; give --bundle FILE to map another language's bundle")
	}
	page := mapPage{Graph: tree.DependencyGraph(), Registry: src.label, Structure: map[string]typed.PackageStructure{}}
	page.Measured = measureTotals(tree, page.Graph)
	cleanup, coverageFailure := page.prepareCoverage(ctx, stdout, stderr, flags, *mf.generateCoverage, rf, &b)
	defer cleanup()
	page.readCoverage(b, tree.Module)
	tallies := map[engine.Code]tally{}
	var mu sync.Mutex
	b.record = func(id engine.Code, t tally) {
		mu.Lock()
		defer mu.Unlock()
		tallies[id] = t
	}
	b.describe = func(pkgs []*typed.Package) {
		for _, pkg := range pkgs {
			page.Structure[pkg.Dir] = typed.Structure(pkg)
		}
	}
	res, err := runAudit(ctx, stderr, *rf, src, engine.Scope{Whole: true}, b)
	if res == nil {
		return trussmap.Bundle{}, exitCommandError, err
	}
	if err != nil {
		say(stderr, "%v\n", err)
	}
	page.Audit = res
	page.recordCoverageResult(src.reg, coverageFailure)
	page.collectRules(rf.root, src.reg, tallies)
	page.collectPreviews(b, src.builtin, tree)
	notRun := 0
	for _, outcome := range res.Outcomes {
		if outcome.Status == engine.StatusNotRun {
			notRun++
		}
	}
	bundle := page.bundle()
	if *mf.family != "" {
		bundle.Run = &trussmap.Run{Family: src.reg.Trusses[0].Family}
	}
	say(stdout, "overtruss: %d trusses, %d with findings, %d clean, %d not run, %d excluded\n", len(page.Rules), page.Findings, page.Clean, notRun, len(res.Excluded))
	if notRun+len(res.Excluded) > 0 {
		say(stdout, "overtruss: see Measurement gaps in the map for reasons; run overtruss audit --root %q for a text inventory\n", rf.root)
	}
	if coverageFailure != nil {
		return bundle, 1, nil
	}
	return bundle, auditExit(res), nil
}

// keepFamily limits the registry to one family before the audit, so the map
// runs only that family's checks. The registry's digest is unchanged.
func keepFamily(reg *engine.Registry, family string) error {
	var kept []engine.Truss
	var families []string
	seen := map[string]bool{}
	for _, t := range reg.Trusses {
		if strings.EqualFold(t.Family, family) {
			kept = append(kept, t)
		}
		if !seen[t.Family] {
			seen[t.Family] = true
			families = append(families, t.Family)
		}
	}
	if len(kept) == 0 {
		return fmt.Errorf("no truss of family %q in the registry; families are %s", family, strings.Join(families, ", "))
	}
	reg.Trusses = kept
	return nil
}

// keepMap dates the run, lays the previous run and every compared run over
// it, and writes the page, the bundle and the kept run.
func keepMap(ctx context.Context, stdout, stderr io.Writer, rf runFlags, mf mapFlags, bundle *trussmap.Bundle) error {
	if bundle.Result.HeadCommit != "" {
		if day, err := commitDate(gitIn(ctx, rf.root), bundle.Result.HeadCommit); err == nil {
			if bundle.Run == nil {
				bundle.Run = &trussmap.Run{}
			}
			bundle.Run.Committed = day
		}
	}
	profile := trussmap.ProfileOf(*bundle)
	runsDir, runDir := "", ""
	if *mf.runs != "" {
		runsDir = rf.inRoot(*mf.runs)
		runDir = filepath.Join(runsDir, trussmap.RunName(profile))
		if prev, ok := trussmap.Previous(runsDir, runDir, profile); ok {
			bundle.Overlays = append(bundle.Overlays, trussmap.OverlayOf(prev, profile, "previous: "))
		}
	}
	for _, path := range mf.compare {
		r, err := trussmap.Resolve(rf.inRoot(path))
		if err != nil {
			return err
		}
		bundle.Overlays = append(bundle.Overlays, trussmap.OverlayOf(r, profile, ""))
	}
	if *mf.data != "" {
		if err := writeJSON(rf.inRoot(*mf.data), bundle); err != nil {
			return err
		}
	}
	page, err := trussmap.Render(*bundle, truss.Manual())
	if err != nil {
		return err
	}
	file := rf.inRoot(rf.out)
	if err := trussmap.WritePage(file, page); err != nil {
		return err
	}
	say(stdout, "overtruss: Truss Map written to %s\n", file)
	if runDir != "" {
		if err := trussmap.WriteRun(runDir, page, profile); err != nil {
			return err
		}
		say(stdout, "overtruss: run kept in %s\n", runDir)
	}
	for _, o := range bundle.Overlays {
		say(stdout, "  compared with %s\n", o.Label)
		if strings.HasSuffix(o.Label, "different registry") {
			say(stderr, "  %s was counted under a different registry; its families may hold different rules\n", o.Label)
		}
	}
	return nil
}

// commitDate is a commit's committer date in UTC, RFC 3339.
func commitDate(git gitFunc, commit string) (string, error) {
	out, err := git("show", "-s", "--format=%ct", commit)
	if err != nil {
		return "", err
	}
	secs, err := strconv.ParseInt(strings.TrimSpace(out), 10, 64)
	if err != nil {
		return "", fmt.Errorf("read the commit date: %w", err)
	}
	return time.Unix(secs, 0).UTC().Format(time.RFC3339), nil
}

func (page *mapPage) collectRules(root string, reg *engine.Registry, tallies map[engine.Code]tally) {
	outcomes := map[engine.Code]engine.TrussOutcome{}
	for _, o := range page.Audit.Outcomes {
		outcomes[o.TrussCode] = o
	}
	for _, p := range reg.Trusses {
		o := outcomes[p.ID]
		t := tallies[p.ID]
		r := mapRule{Truss: p, Outcome: o, Lines: t.lines}
		switch o.Status {
		case engine.StatusViolation:
			page.Findings++
		case engine.StatusPass:
			page.Clean++
		}
		if o.RatchetBaseline != nil && o.RatchetBaseline.Error == "" {
			base, err := readBaseline(root, p.Baseline)
			if err != nil {
				r.Outcome.RatchetBaseline.Error = err.Error()
			} else {
				r.Allowed, r.Growth, r.Stale = base.Total(), base.Grown(t.counts), base.Stale(t.counts)
			}
		}
		page.Rules = append(page.Rules, r)
	}
}

// goLanguage is the first segment of every truss code this CLI reports.
const goLanguage trussmap.Language = "go"

// moduleRootDir is the directory go list reports for the module root.
const moduleRootDir = "."

// mapPage is everything one whole-module audit measured, before it is
// projected onto the overtruss/map/v1 bundle. It is the Go adapter: units are
// packages, groups are first directory segments, edges are imports.
type mapPage struct {
	PackageCoverage map[string]int
	CoverageNote    string
	// CoverageSource says where a generated profile came from.
	CoverageSource string
	Measured       trussmap.Totals
	Graph          scan.DependencyGraph
	Structure      map[string]typed.PackageStructure
	Rules          []mapRule
	Previews       []mapPreview
	Audit          *engine.Result
	Registry       string
	Findings       int
	Clean          int
}

var _ trussmap.Adapter = (*mapPage)(nil)

// Language is Go.
func (page *mapPage) Language() trussmap.Language { return goLanguage }

// Vocabulary is what the pages call the parts of a Go module.
func (page *mapPage) Vocabulary() trussmap.Vocabulary { return goVocabulary() }

// Project is the module path.
func (page *mapPage) Project() string { return page.Graph.Module }

// Totals are the files and lines of the directories drawn as units.
func (page *mapPage) Totals() trussmap.Totals { return page.Measured }

// Coverage says why package coverage is absent and where a generated
// profile came from.
func (page *mapPage) Coverage() trussmap.Coverage {
	return trussmap.Coverage{Note: page.CoverageNote, Source: page.CoverageSource}
}

// Units are the module's packages, with their imports, files and coverage.
func (page *mapPage) Units() []trussmap.Unit {
	units := make([]trussmap.Unit, 0, len(page.Graph.Packages))
	for _, pkg := range page.Graph.Packages {
		units = append(units, page.bundleUnit(pkg.Directory, pkg.Imports))
	}
	return units
}

func goVocabulary() trussmap.Vocabulary {
	return trussmap.Vocabulary{
		Language:   "Go",
		Unit:       trussmap.Noun{Singular: "package", Plural: "packages"},
		Group:      trussmap.Noun{Singular: "directory", Plural: "directories"},
		Edge:       trussmap.EdgeNoun{Noun: trussmap.Noun{Singular: "import", Plural: "imports"}, Outgoing: "Imports", Incoming: "Imported by"},
		NotRunHint: "For Go dependency or compilation errors, run `go list -deps ./...` from the module root and check dependency access and `go env GOPROXY GOPRIVATE GONOPROXY`.",
	}
}

// measureTotals counts the files and physical lines of the directories the
// map draws as units.
func measureTotals(tree *scan.Tree, graph scan.DependencyGraph) trussmap.Totals {
	units := make(map[string]bool, len(graph.Packages))
	for _, pkg := range graph.Packages {
		units[pkg.Directory] = true
	}
	var result trussmap.Totals
	for file, facts := range tree.Files {
		if units[path.Dir(file)] {
			result.Files++
			result.Lines += facts.PhysicalLines
		}
	}
	return result
}

// readCoverage attaches each package's statement coverage from the profile,
// or says why there is none.
func (page *mapPage) readCoverage(b bindings, module string) {
	stats, _, err := b.readCoverage()
	if err != nil {
		page.CoverageNote = err.Error()
		return
	}
	page.PackageCoverage = make(map[string]int)
	for _, pkg := range page.Graph.Packages {
		if stat, ok := stats[path.Join(module, pkg.Directory)]; ok && stat.Total > 0 {
			page.PackageCoverage[pkg.Directory] = stat.Percent()
		}
	}
}

// bundle joins the Go adapter with the audit it measured.
func (page *mapPage) bundle() trussmap.Bundle {
	audit := trussmap.Audit{Registry: page.Registry, Catalog: make([]trussmap.Truss, 0, len(page.Rules)), Result: page.Audit,
		Occurrences: []trussmap.Occurrence{}}
	for i := range page.Rules {
		rule := &page.Rules[i]
		audit.Catalog = append(audit.Catalog, rule.bundleTruss())
		for _, line := range rule.Lines {
			audit.Occurrences = append(audit.Occurrences, trussmap.Occurrence{TrussCode: rule.ID, Path: line.Path, Text: line.Text})
		}
	}
	for _, preview := range page.Previews {
		lines := make([]string, 0, len(preview.Lines))
		for _, line := range preview.Lines {
			lines = append(lines, line.Text)
		}
		audit.Previews = append(audit.Previews, trussmap.Preview{TrussCode: preview.Code, Label: preview.Label, Detail: preview.Detail, Count: preview.Count, Lines: lines})
	}
	return trussmap.Assemble(page, audit)
}

func (r *mapRule) bundleTruss() trussmap.Truss {
	control := append([]string{string(r.Control.Tool), r.Control.Check}, r.Control.Linters...)
	if len(r.Control.Command) > 0 {
		control = append(control, r.Control.Command[0])
	}
	entry := trussmap.Truss{
		Code: r.ID, Family: r.Family, Title: r.Title, Rule: r.Rule, Fix: r.Fix, Mode: r.Mode,
		Points: append([]engine.Point{}, r.Points...), Control: strings.Join(strings.Fields(strings.Join(control, " ")), " "),
	}
	if baseline := r.Outcome.RatchetBaseline; baseline != nil {
		entry.Allowance = &trussmap.Allowance{Path: r.Baseline, Allowed: r.Allowed, Growth: r.Growth, Stale: r.Stale, Error: baseline.Error}
	}
	return entry
}

func (page *mapPage) bundleUnit(dir string, imports []string) trussmap.Unit {
	group, _, _ := strings.Cut(dir, "/")
	unit := trussmap.Unit{ID: dir, Group: group, DependsOn: append([]string{}, imports...), Files: []trussmap.File{}}
	if percent, measured := page.PackageCoverage[dir]; measured {
		unit.Coverage = &percent
	}
	structure := page.Structure[dir]
	unit.Components = structure.Components
	for _, file := range structure.Files {
		entry := trussmap.File{Path: inUnit(dir, file.Name), Lines: file.Lines}
		for _, used := range file.Uses {
			entry.Uses = append(entry.Uses, inUnit(dir, used))
		}
		unit.Files = append(unit.Files, entry)
	}
	return unit
}

// inUnit is a unit file's repository-relative path.
func inUnit(dir, name string) string {
	if dir == moduleRootDir {
		return name
	}
	return path.Join(dir, name)
}
