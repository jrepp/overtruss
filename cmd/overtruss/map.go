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

// mapBundleSchema identifies the bundle the shared pages consume. Its shape
// is fixed by truss/schema/map-v1.schema.json; every language's CLI writes it.
const mapBundleSchema = "overtruss/map/v1"

// bundleLanguage is the first segment of every truss code this CLI reports.
const bundleLanguage = "go"

// moduleRootDir is the directory go list reports for the module root.
const moduleRootDir = "."

// bundleNoun is a term the pages print, in both numbers.
type bundleNoun struct {
	Singular string `json:"singular"`
	Plural   string `json:"plural"`
}

// bundleEdge names a dependency and labels its two directions.
type bundleEdge struct {
	bundleNoun
	Outgoing string `json:"outgoing"`
	Incoming string `json:"incoming"`
}

// bundleVocabulary carries the language's terms so no page hard-codes them.
type bundleVocabulary struct {
	Language string     `json:"language"`
	Unit     bundleNoun `json:"unit"`
	Group    bundleNoun `json:"group"`
	Edge     bundleEdge `json:"edge"`
	// NotRunHint is language-specific advice for checks that did not run.
	NotRunHint string `json:"not_run_hint,omitempty"`
}

// goVocabulary is what the pages call the parts of a Go module.
func goVocabulary() bundleVocabulary {
	return bundleVocabulary{
		Language:   "Go",
		Unit:       bundleNoun{Singular: "package", Plural: "packages"},
		Group:      bundleNoun{Singular: "directory", Plural: "directories"},
		Edge:       bundleEdge{bundleNoun: bundleNoun{Singular: "import", Plural: "imports"}, Outgoing: "Imports", Incoming: "Imported by"},
		NotRunHint: "For Go dependency or compilation errors, run `go list -deps ./...` from the module root and check dependency access and `go env GOPROXY GOPRIVATE GONOPROXY`.",
	}
}

type bundleTotals struct {
	Files int `json:"files"`
	Lines int `json:"lines"`
}

// bundleAllowance is a truss's recorded baseline and how the measured keys
// differ from it.
type bundleAllowance struct {
	Path    string   `json:"path"`
	Allowed int      `json:"allowed"`
	Growth  []string `json:"growth,omitempty"`
	Stale   []string `json:"stale,omitempty"`
	Error   string   `json:"error,omitempty"`
}

type bundleTruss struct {
	Code      engine.Code      `json:"code"`
	Family    string           `json:"family"`
	Title     string           `json:"title"`
	Rule      string           `json:"rule"`
	Fix       string           `json:"fix,omitempty"`
	Mode      engine.Mode      `json:"mode"`
	Points    []engine.Point   `json:"points"`
	Control   string           `json:"control"`
	Allowance *bundleAllowance `json:"allowance,omitempty"`
}

type bundleOccurrence struct {
	TrussCode engine.Code `json:"truss_code"`
	Path      string      `json:"path"`
	Text      string      `json:"text"`
}

// bundlePreview is an inferred inventory shown beside a check that has no
// result. It is an observation, never an audit outcome.
type bundlePreview struct {
	TrussCode engine.Code `json:"truss_code"`
	Label     string      `json:"label"`
	Detail    string      `json:"detail"`
	Count     int         `json:"count"`
	Lines     []string    `json:"lines"`
}

type bundleFile struct {
	Path  string   `json:"path"`
	Lines int      `json:"lines"`
	Uses  []string `json:"uses,omitempty"`
}

type bundleUnit struct {
	ID         string       `json:"id"`
	Group      string       `json:"group"`
	DependsOn  []string     `json:"depends_on"`
	Files      []bundleFile `json:"files"`
	Coverage   *int         `json:"coverage,omitempty"`
	Components []string     `json:"components,omitempty"`
}

// mapBundle is the overtruss/map/v1 artifact.
type mapBundle struct {
	Schema       string             `json:"schema"`
	Language     string             `json:"language"`
	Project      string             `json:"project"`
	Registry     string             `json:"registry"`
	Vocabulary   bundleVocabulary   `json:"vocabulary"`
	Totals       bundleTotals       `json:"totals"`
	Catalog      []bundleTruss      `json:"catalog"`
	Result       *engine.Result     `json:"result"`
	Occurrences  []bundleOccurrence `json:"occurrences"`
	Units        []bundleUnit       `json:"units"`
	CoverageNote string             `json:"coverage_note,omitempty"`
	// CoverageSource says where a coverage profile came from when the map made it.
	CoverageSource string          `json:"coverage_source,omitempty"`
	Previews       []bundlePreview `json:"previews,omitempty"`
}

// bundle projects the audited page onto the language-neutral contract.
func (page *mapPage) bundle() mapBundle {
	result := mapBundle{
		Schema: mapBundleSchema, Language: bundleLanguage, Project: page.Graph.Module, Registry: page.Registry,
		Vocabulary: goVocabulary(), Totals: page.Totals,
		Catalog: make([]bundleTruss, 0, len(page.Rules)), Result: page.Audit,
		Occurrences: []bundleOccurrence{}, Units: make([]bundleUnit, 0, len(page.Graph.Packages)),
		CoverageNote: page.CoverageNote, CoverageSource: page.CoverageSource,
	}
	for i := range page.Rules {
		rule := &page.Rules[i]
		result.Catalog = append(result.Catalog, rule.bundleTruss())
		for _, line := range rule.Lines {
			result.Occurrences = append(result.Occurrences, bundleOccurrence{TrussCode: rule.ID, Path: line.Path, Text: line.Text})
		}
	}
	for _, preview := range page.Previews {
		lines := make([]string, 0, len(preview.Lines))
		for _, line := range preview.Lines {
			lines = append(lines, line.Text)
		}
		result.Previews = append(result.Previews, bundlePreview{TrussCode: preview.Code, Label: preview.Label, Detail: preview.Detail, Count: preview.Count, Lines: lines})
	}
	for _, pkg := range page.Graph.Packages {
		result.Units = append(result.Units, page.bundleUnit(pkg.Directory, pkg.Imports))
	}
	return result
}

func (r *mapRule) bundleTruss() bundleTruss {
	control := append([]string{string(r.Control.Tool), r.Control.Check}, r.Control.Linters...)
	entry := bundleTruss{
		Code: r.ID, Family: r.Family, Title: r.Title, Rule: r.Rule, Fix: r.Fix, Mode: r.Mode,
		Points: append([]engine.Point{}, r.Points...), Control: strings.Join(strings.Fields(strings.Join(control, " ")), " "),
	}
	if baseline := r.Outcome.RatchetBaseline; baseline != nil {
		entry.Allowance = &bundleAllowance{Path: r.Baseline, Allowed: r.Allowed, Growth: r.Growth, Stale: r.Stale, Error: baseline.Error}
	}
	return entry
}

func (page *mapPage) bundleUnit(dir string, imports []string) bundleUnit {
	group, _, _ := strings.Cut(dir, "/")
	unit := bundleUnit{ID: dir, Group: group, DependsOn: append([]string{}, imports...), Files: []bundleFile{}}
	if percent, measured := page.PackageCoverage[dir]; measured {
		unit.Coverage = &percent
	}
	structure := page.Structure[dir]
	unit.Components = structure.Components
	for _, file := range structure.Files {
		entry := bundleFile{Path: inUnit(dir, file.Name), Lines: file.Lines}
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
