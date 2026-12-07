package trussmap

import "github.com/jrepp/overtruss/internal/engine"

// Adapter is what one language contributes to a map: the parts of a bundle
// the gate does not know. The Go CLI implements it for Go modules. A language
// whose own CLI writes a bundle needs no Adapter; ReadBundle takes its file.
type Adapter interface {
	// Language is the first segment of every truss code: "go", "rust", "java".
	Language() Language
	// Vocabulary is the nouns the page prints for units, groups and edges.
	Vocabulary() Vocabulary
	// Project names the project: a Go module path, a Cargo workspace.
	Project() string
	// Totals are the source files and physical lines measured.
	Totals() Totals
	// Units are each unit with its files, its depends_on edges and coverage,
	// in a stable order.
	Units() []Unit
	// Coverage says why coverage is absent or partial, and where a profile
	// the adapter generated came from.
	Coverage() Coverage
}

// Coverage is what an adapter says about the coverage it attached to units.
type Coverage struct {
	Note   string
	Source string
}

// Audit is the half of a bundle every language shares: what the gate knows
// and measured.
type Audit struct {
	Registry    string
	Catalog     []Truss
	Result      *engine.Result
	Occurrences []Occurrence
	Previews    []Preview
}

// Assemble joins an adapter's units with an audit into one bundle.
func Assemble(a Adapter, audit Audit) Bundle {
	coverage := a.Coverage()
	b := Bundle{
		Schema: Schema, Language: a.Language(), Project: a.Project(), Registry: audit.Registry,
		Vocabulary: a.Vocabulary(), Totals: a.Totals(), Catalog: audit.Catalog, Result: audit.Result,
		Occurrences: audit.Occurrences, Units: a.Units(), CoverageNote: coverage.Note,
		CoverageSource: coverage.Source, Previews: audit.Previews,
	}
	if b.Catalog == nil {
		b.Catalog = []Truss{}
	}
	if b.Occurrences == nil {
		b.Occurrences = []Occurrence{}
	}
	if b.Units == nil {
		b.Units = []Unit{}
	}
	return b
}
