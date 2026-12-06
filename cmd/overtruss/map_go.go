package main

import (
	"path"
	"strings"

	"github.com/jrepp/overtruss/go/scan"
	"github.com/jrepp/overtruss/go/typed"
	"github.com/jrepp/overtruss/internal/engine"
	"github.com/jrepp/overtruss/internal/trussmap"
)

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
