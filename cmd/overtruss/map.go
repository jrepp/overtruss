package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"io"
	"math"
	"os"
	"path"
	"path/filepath"
	"sync"

	"github.com/jrepp/overtruss/go/scan"
	"github.com/jrepp/overtruss/go/typed"
	"github.com/jrepp/overtruss/internal/engine"
	"github.com/jrepp/overtruss/truss"
)

type mapRule struct {
	engine.Truss
	Status        string
	Outcome       engine.TrussOutcome
	Lines         []scan.Finding
	Allowed       int
	Growth, Stale []string
	Preview       *mapPreview
}

type packageFinding struct {
	Code  engine.Code
	Title string
	Count int
}

type packageNode struct {
	X, Y int
}

// mapFile is one file's tile data for the client-side map visualizations.
type mapFile struct {
	Name  string `json:"name"`
	Lines int    `json:"lines"`
}

// mapPackage carries a package's directory, internal imports and files for
// the client-side heatmap and import graph.
type mapPackage struct {
	Dir     string    `json:"dir"`
	Imports []string  `json:"imports,omitempty"`
	Files   []mapFile `json:"files,omitempty"`
}

// mapData is the JSON payload the client draws the heatmap and import graph
// from at each zoom level.
type mapData struct {
	Module   string       `json:"module"`
	Packages []mapPackage `json:"packages"`
}

type projectOverview struct {
	Importers                 map[string][]string
	Nodes                     map[string]packageNode
	Files, Lines, Connections int
	MaxImports, MaxImporters  int
}

// summarizeProject measures the same root-module directories shown in the map.
// Connections count distinct directed imports between those directories.
func summarizeProject(tree *scan.Tree, graph scan.DependencyGraph) projectOverview {
	result := projectOverview{Importers: make(map[string][]string), Nodes: make(map[string]packageNode, len(graph.Packages))}
	radius := 108.0
	if len(graph.Packages) == 1 {
		radius = 0
	}
	for i, pkg := range graph.Packages {
		angle := 2 * math.Pi * float64(i) / float64(len(graph.Packages))
		result.Nodes[pkg.Directory] = packageNode{
			X: int(math.Round(radius * math.Sin(angle))),
			Y: -int(math.Round(radius * math.Cos(angle))),
		}
		result.Connections += len(pkg.Imports)
		result.MaxImports = max(result.MaxImports, len(pkg.Imports))
		for _, target := range pkg.Imports {
			result.Importers[target] = append(result.Importers[target], pkg.Directory)
			result.MaxImporters = max(result.MaxImporters, len(result.Importers[target]))
		}
	}
	for file, facts := range tree.Files {
		if _, included := result.Nodes[path.Dir(file)]; included {
			result.Files++
			result.Lines += facts.PhysicalLines
		}
	}
	return result
}

type mapPage struct {
	PackageCoverage        map[string]int
	CoverageNote           string
	Overview               projectOverview
	Sites                  map[string][]packageFinding
	Graph                  scan.DependencyGraph
	Structure              map[string]typed.PackageStructure
	Rules                  []mapRule
	Audit                  *engine.Result
	Manual                 string
	Registry               string
	MapData                mapData
	NotRun, Excluded       []detailGroup
	Previews               []mapPreview
	CoverageSource         string
	Clean, Findings, Other int
}

func mapCmdWithConfig(ctx context.Context, stdout, stderr io.Writer, args []string, config processConfig) int {
	flags := flag.NewFlagSet("map", flag.ContinueOnError)
	flags.SetOutput(stderr)
	var rf runFlags
	rf.register(flags, ".overtruss/map.html", config)
	generateCoverage := flags.Bool("generate-coverage", true, "run go test to generate a temporary profile when the default profile is missing")
	if err := flags.Parse(args); err != nil {
		return exitCommandError
	}
	if flags.NArg() != 0 || rf.out == "" {
		say(stderr, "usage: overtruss map [--root DIR] [--registry FILE] [--coverage FILE] [--generate-coverage=false] [--out FILE]\n")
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
	page := mapPage{Graph: tree.DependencyGraph(), Registry: src.label, Structure: map[string]typed.PackageStructure{}, Manual: string(truss.Manual())}
	page.Overview = summarizeProject(tree, page.Graph)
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
	var notRun, excluded []engine.TrussOutcome
	for _, outcome := range res.Outcomes {
		if outcome.Status == engine.StatusNotRun {
			notRun = append(notRun, outcome)
		}
	}
	for _, exclusion := range res.Excluded {
		excluded = append(excluded, engine.TrussOutcome{TrussCode: exclusion.TrussCode, Detail: exclusion.Reason})
	}
	page.NotRun, page.Excluded = groupByDetail(notRun), groupByDetail(excluded)
	page.buildMapData()
	file := rf.inRoot(rf.out)
	if err := page.write(file); err != nil {
		return fail(err)
	}
	say(stdout, "overtruss: %d trusses, %d with findings, %d clean, %d not run, %d excluded; Truss Map written to %s\n", len(page.Rules), page.Findings, page.Clean, len(notRun), len(res.Excluded), file)
	if len(notRun)+len(res.Excluded) > 0 {
		say(stdout, "overtruss: see Measurement gaps in the map for reasons; run overtruss audit --root %q for a text inventory\n", rf.root)
	}
	if coverageFailure != nil {
		return 1
	}
	return auditExit(res)
}

func (page *mapPage) collectRules(root string, reg *engine.Registry, tallies map[engine.Code]tally) {
	page.Sites = make(map[string][]packageFinding)
	outcomes := map[engine.Code]engine.TrussOutcome{}
	reasons := map[engine.Code]string{}
	for _, o := range page.Audit.Outcomes {
		outcomes[o.TrussCode] = o
	}
	for _, e := range page.Audit.Excluded {
		reasons[e.TrussCode] = e.Reason
	}
	for _, p := range reg.Trusses {
		o, measured := outcomes[p.ID]
		if !measured {
			o.Status = engine.StatusNotRun
		}
		t := tallies[p.ID]
		r := mapRule{Truss: p, Outcome: o, Lines: t.lines}
		switch o.Status {
		case engine.StatusPass:
			r.Status = "Clean"
			page.Clean++
		case engine.StatusViolation:
			r.Status = "Findings"
			page.Findings++
		case engine.StatusNotRun:
			r.Status = "Not measured"
			if p.Mode == engine.ModeReview {
				r.Status = "Review required"
			}
			if reason := reasons[p.ID]; reason != "" {
				r.Outcome.Detail = reason
			}
			page.Other++
		default:
			r.Status = "Not measured"
			r.Outcome.Detail = "unknown outcome status: " + string(o.Status)
			page.Other++
		}
		if o.RatchetBaseline != nil && o.RatchetBaseline.Error == "" {
			base, err := readBaseline(root, p.Baseline)
			if err != nil {
				r.Outcome.RatchetBaseline.Error = err.Error()
			} else {
				r.Allowed, r.Growth, r.Stale = base.Total(), base.Grown(t.counts), base.Stale(t.counts)
			}
		}
		for _, site := range o.Sites {
			page.Sites[site.Label] = append(page.Sites[site.Label], packageFinding{Code: p.ID, Title: p.Title, Count: site.Count})
		}
		page.Rules = append(page.Rules, r)
	}
}

// buildMapData assembles the client-side payload for the heatmap and import
// graph. Package order matches Graph.Packages so layouts stay deterministic.
func (page *mapPage) buildMapData() {
	data := mapData{Module: page.Graph.Module}
	for _, pkg := range page.Graph.Packages {
		entry := mapPackage{Dir: pkg.Directory, Imports: pkg.Imports}
		if structure, ok := page.Structure[pkg.Directory]; ok {
			for _, file := range structure.Files {
				entry.Files = append(entry.Files, mapFile{Name: file.Name, Lines: file.Lines})
			}
		}
		data.Packages = append(data.Packages, entry)
	}
	page.MapData = data
}

func (page *mapPage) write(file string) error {
	t, err := reportTemplate(nil, "pages/map.html", "pages/map.css", "pages/map.js")
	if err != nil {
		return err
	}
	var buf bytes.Buffer
	if err = t.Execute(&buf, page); err != nil {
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
	_, writeErr := buf.WriteTo(tmp)
	closeErr := tmp.Close()
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(tmp.Name(), file)
}
