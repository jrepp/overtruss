// Package trussmap is the language-neutral core of the Truss Map. It holds
// the overtruss/map/v1 bundle, joins a language's Adapter with an audit into
// one, limits a bundle to a family, records each run as a profile, keeps and
// compares runs, and fills the shared page. It names no language's types:
// units, edges, vocabulary and coverage come from an Adapter or from a bundle
// another language's CLI wrote.
package trussmap

import (
	"github.com/jrepp/overtruss/internal/engine"
)

// Schema identifies the bundle the shared pages consume. Its shape is fixed
// by truss/schema/map-v1.schema.json; every language's CLI writes it.
const Schema = "overtruss/map/v1"

// Language is the first segment of every truss code a bundle carries, such
// as "go" or "rust".
type Language string

// Noun is a term the pages print, in both numbers.
type Noun struct {
	Singular string `json:"singular"`
	Plural   string `json:"plural"`
}

// EdgeNoun names a dependency and labels its two directions.
type EdgeNoun struct {
	Noun
	Outgoing string `json:"outgoing"`
	Incoming string `json:"incoming"`
}

// Vocabulary carries a language's terms so no page hard-codes them.
type Vocabulary struct {
	Language string   `json:"language"`
	Unit     Noun     `json:"unit"`
	Group    Noun     `json:"group"`
	Edge     EdgeNoun `json:"edge"`
	// NotRunHint is language-specific advice for checks that did not run.
	NotRunHint string `json:"not_run_hint,omitempty"`
}

// Totals are the source files and physical lines a producer measured.
type Totals struct {
	Files int `json:"files"`
	Lines int `json:"lines"`
}

// Allowance is a truss's recorded baseline and how the measured keys differ
// from it.
type Allowance struct {
	Path    string   `json:"path"`
	Allowed int      `json:"allowed"`
	Growth  []string `json:"growth,omitempty"`
	Stale   []string `json:"stale,omitempty"`
	Error   string   `json:"error,omitempty"`
}

// Truss is one catalog entry as the page shows it.
type Truss struct {
	Code      engine.Code    `json:"code"`
	Family    string         `json:"family"`
	Title     string         `json:"title"`
	Rule      string         `json:"rule"`
	Fix       string         `json:"fix,omitempty"`
	Mode      engine.Mode    `json:"mode"`
	Points    []engine.Point `json:"points"`
	Control   string         `json:"control"`
	Allowance *Allowance     `json:"allowance,omitempty"`
}

// Occurrence is one measured occurrence of a truss.
type Occurrence struct {
	TrussCode engine.Code `json:"truss_code"`
	Path      string      `json:"path"`
	Text      string      `json:"text"`
}

// Preview is an inferred inventory shown beside a check that has no result.
// It is an observation, never an audit outcome.
type Preview struct {
	TrussCode engine.Code `json:"truss_code"`
	Label     string      `json:"label"`
	Detail    string      `json:"detail"`
	Count     int         `json:"count"`
	Lines     []string    `json:"lines"`
}

// File is one source file of a unit, repository-relative.
type File struct {
	Path  string   `json:"path"`
	Lines int      `json:"lines"`
	Uses  []string `json:"uses,omitempty"`
}

// Unit is a node of the dependency graph: a Go package, a Rust module, a
// Java package. DependsOn are its edges to other units.
type Unit struct {
	ID         string   `json:"id"`
	Group      string   `json:"group"`
	DependsOn  []string `json:"depends_on"`
	Files      []File   `json:"files"`
	Coverage   *int     `json:"coverage,omitempty"`
	Components []string `json:"components,omitempty"`
}

// Run says what limited this run and when its commit was made.
type Run struct {
	// Family is the one family the run counted, or empty for every family.
	Family string `json:"family,omitempty"`
	// Committed is the head commit's date (RFC 3339), which orders runs.
	Committed string `json:"committed,omitempty"`
}

// Overlay is another run's profile, with the name the page gives it.
type Overlay struct {
	Label   string  `json:"label"`
	Profile Profile `json:"profile"`
}

// Bundle is the overtruss/map/v1 artifact.
type Bundle struct {
	Schema       string         `json:"schema"`
	Language     Language       `json:"language"`
	Project      string         `json:"project"`
	Registry     string         `json:"registry"`
	Vocabulary   Vocabulary     `json:"vocabulary"`
	Totals       Totals         `json:"totals"`
	Catalog      []Truss        `json:"catalog"`
	Result       *engine.Result `json:"result"`
	Occurrences  []Occurrence   `json:"occurrences"`
	Units        []Unit         `json:"units"`
	CoverageNote string         `json:"coverage_note,omitempty"`
	// CoverageSource says where a coverage profile came from when the map made it.
	CoverageSource string    `json:"coverage_source,omitempty"`
	Previews       []Preview `json:"previews,omitempty"`
	Run            *Run      `json:"run,omitempty"`
	Overlays       []Overlay `json:"overlays,omitempty"`
}
