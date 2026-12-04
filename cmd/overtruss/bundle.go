package main

import (
	"path"
	"strings"

	"github.com/jrepp/overtruss/internal/engine"
)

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
