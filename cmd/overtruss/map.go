package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"

	"github.com/jrepp/overtruss/go/scan"
	"github.com/jrepp/overtruss/go/typed"
	"github.com/jrepp/overtruss/internal/engine"
	"github.com/jrepp/overtruss/truss"
)

// The viewer holds one empty script element per slot; renderMap fills them.
const (
	bundleSlot = `<script type="application/json" id="overtruss-map">`
	manualSlot = `<script type="application/json" id="overtruss-manual">`
	slotClose  = `</script>`
)

// mapRule is one truss of the catalog with what the audit measured for it.
type mapRule struct {
	engine.Truss
	Outcome       engine.TrussOutcome
	Lines         []scan.Finding
	Allowed       int
	Growth, Stale []string
}

// measureTotals counts the files and physical lines of the directories the
// map draws as units.
func measureTotals(tree *scan.Tree, graph scan.DependencyGraph) bundleTotals {
	units := make(map[string]bool, len(graph.Packages))
	for _, pkg := range graph.Packages {
		units[pkg.Directory] = true
	}
	var result bundleTotals
	for file, facts := range tree.Files {
		if units[path.Dir(file)] {
			result.Files++
			result.Lines += facts.PhysicalLines
		}
	}
	return result
}

// mapPage is everything one whole-project audit measured, before it is
// projected onto the overtruss/map/v1 bundle.
type mapPage struct {
	PackageCoverage map[string]int
	CoverageNote    string
	// CoverageSource says where a generated profile came from.
	CoverageSource string
	Totals         bundleTotals
	Graph          scan.DependencyGraph
	Structure      map[string]typed.PackageStructure
	Rules          []mapRule
	Previews       []mapPreview
	Audit          *engine.Result
	Registry       string
	Findings       int
	Clean          int
}

func mapCmdWithConfig(ctx context.Context, stdout, stderr io.Writer, args []string, config processConfig) int {
	flags := flag.NewFlagSet("map", flag.ContinueOnError)
	flags.SetOutput(stderr)
	var rf runFlags
	rf.register(flags, ".overtruss/map.html", config)
	generateCoverage := flags.Bool("generate-coverage", true, "run go test to generate a temporary profile when the default profile is missing")
	data := flags.String("data", "", "also write the overtruss/map/v1 bundle to this path, relative to --root")
	if err := flags.Parse(args); err != nil {
		return exitCommandError
	}
	if flags.NArg() != 0 || rf.out == "" {
		say(stderr, "usage: overtruss map [--root DIR] [--registry FILE] [--coverage FILE] [--generate-coverage=false] [--out FILE] [--data FILE]\n")
		return exitCommandError
	}
	src, err := rf.loadRegistry()
	if err != nil {
		return fail(err)
	}
	b := rf.bindings(ctx, src.reg)
	tree, err := b.tree()
	if err != nil {
		return fail(err)
	}
	if tree.Module == "" {
		return fail(errors.New("map requires a Go module root"))
	}
	page := mapPage{Graph: tree.DependencyGraph(), Registry: src.label, Structure: map[string]typed.PackageStructure{}}
	page.Totals = measureTotals(tree, page.Graph)
	cleanup, coverageFailure := page.prepareCoverage(ctx, stdout, stderr, flags, *generateCoverage, &rf, &b)
	defer cleanup()
	stats, _, profileErr := b.readCoverage()
	if profileErr != nil {
		page.CoverageNote = profileErr.Error()
	} else {
		page.PackageCoverage = make(map[string]int)
		for _, pkg := range page.Graph.Packages {
			if stat, ok := stats[path.Join(tree.Module, pkg.Directory)]; ok && stat.Total > 0 {
				page.PackageCoverage[pkg.Directory] = stat.Percent()
			}
		}
	}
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
	res, err := runAudit(ctx, stderr, rf, src, engine.Scope{Whole: true}, b)
	if res == nil {
		return fail(err)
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
	if *data != "" {
		if err := writeJSON(rf.inRoot(*data), bundle); err != nil {
			return fail(err)
		}
	}
	file := rf.inRoot(rf.out)
	if err := writeMapPage(file, bundle); err != nil {
		return fail(err)
	}
	say(stdout, "overtruss: %d trusses, %d with findings, %d clean, %d not run, %d excluded; Truss Map written to %s\n", len(page.Rules), page.Findings, page.Clean, notRun, len(res.Excluded), file)
	if notRun+len(res.Excluded) > 0 {
		say(stdout, "overtruss: see Measurement gaps in the map for reasons; run overtruss audit --root %q for a text inventory\n", rf.root)
	}
	if coverageFailure != nil {
		return 1
	}
	return auditExit(res)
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

// renderMap fills the viewer's two slots: the bundle, and the manual as a
// JSON string. encoding/json escapes "<" as \u003c, so no text in either can
// close the script element it sits in.
func renderMap(bundle mapBundle, manual []byte) ([]byte, error) {
	data, err := json.Marshal(bundle)
	if err != nil {
		return nil, err
	}
	examples, err := json.Marshal(string(manual))
	if err != nil {
		return nil, err
	}
	page := string(truss.MapPage())
	for open, content := range map[string][]byte{bundleSlot: data, manualSlot: examples} {
		if strings.Count(page, open+slotClose) != 1 {
			return nil, fmt.Errorf("the map viewer must hold exactly one empty %s", open)
		}
		page = strings.Replace(page, open+slotClose, open+string(content)+slotClose, 1)
	}
	return []byte(page), nil
}

// writeMapPage renders the viewer for a bundle and replaces file with it.
func writeMapPage(file string, bundle mapBundle) error {
	page, err := renderMap(bundle, truss.Manual())
	if err != nil {
		return err
	}
	dir := filepath.Dir(file)
	if err = os.MkdirAll(dir, privateDirMode); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".map-*.html")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	_, writeErr := tmp.Write(page)
	closeErr := tmp.Close()
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(tmp.Name(), file)
}
