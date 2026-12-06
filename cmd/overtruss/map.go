package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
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
