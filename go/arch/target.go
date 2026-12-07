// Package arch holds the versioned target-architecture data models: the
// reviewable file that declares the packages, layers, and dependency surface a
// Go module should converge toward, and the snapshot of the current graph that
// a plan diffs against it.
package arch

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"

	"gopkg.in/yaml.v3"
)

// SchemaTarget names the architecture-target file format this package reads
// and writes.
const SchemaTarget = "overtruss/architecture-target/v2"

const legacyTarget = "overtruss/architecture-target/v1"

type packageDeclaration struct {
	Package `yaml:",inline"`
	Imports []string `yaml:"imports,omitempty"`
}

type targetFile struct {
	Schema    string                        `yaml:"schema"`
	Module    string                        `yaml:"module"`
	Layers    []string                      `yaml:"layers,omitempty"`
	MayImport map[string][]string           `yaml:"may_import,omitempty"`
	Packages  map[string]packageDeclaration `yaml:"packages,omitempty"`
	Moves     []Relocation                  `yaml:"moves,omitempty"`
}

// Target is the declared architecture a module should have: its packages, the
// layers and owners they belong to, and the allowed dependency surface. The
// layer rule is either Layers, ordered from outer to inner, or MayImport,
// which lists for each layer every layer it may import.
type Target struct {
	Schema    string              `yaml:"schema"`
	Module    string              `yaml:"module"`
	Layers    []string            `yaml:"layers,omitempty"`
	MayImport map[string][]string `yaml:"may_import,omitempty"`
	Packages  map[string]Package  `yaml:"packages,omitempty"`
	Edges     []Edge              `yaml:"edges,omitempty"`
	Moves     []Relocation        `yaml:"moves,omitempty"`
}

// Package places one package directory in a layer and names its owner.
type Package struct {
	Layer string `yaml:"layer,omitempty"`
	Owner string `yaml:"owner,omitempty"`
}

// Edge is one allowed dependency from the package in From to the package in To.
type Edge struct {
	From string `yaml:"from"`
	To   string `yaml:"to"`
}

// Relocation declares how one current package reaches its target location: a
// rename when To is set, or a merge when Into is set. Exactly one is set.
type Relocation struct {
	From string `yaml:"from"`
	To   string `yaml:"to,omitempty"`
	Into string `yaml:"into,omitempty"`
}

// Parse reads a target file. It rejects a missing or unexpected schema and a
// missing module path; soundness of the layers and edges is a later step.
func Parse(data []byte) (*Target, error) {
	var header struct{ Schema string }
	if err := yaml.Unmarshal(data, &header); err != nil {
		return nil, fmt.Errorf("parse architecture target: %w", err)
	}
	var target Target
	switch header.Schema {
	case legacyTarget:
		if err := yaml.Unmarshal(data, &target); err != nil {
			return nil, fmt.Errorf("parse architecture target: %w", err)
		}
	case SchemaTarget:
		var file targetFile
		decoder := yaml.NewDecoder(bytes.NewReader(data))
		decoder.KnownFields(true)
		if err := decoder.Decode(&file); err != nil {
			return nil, fmt.Errorf("parse architecture target: %w", err)
		}
		target = Target{Schema: file.Schema, Module: file.Module, Layers: file.Layers, MayImport: file.MayImport, Moves: file.Moves}
		if file.Packages != nil {
			target.Packages = make(map[string]Package, len(file.Packages))
		}
		for _, from := range slices.Sorted(maps.Keys(file.Packages)) {
			pkg := file.Packages[from]
			target.Packages[from] = pkg.Package
			for _, to := range pkg.Imports {
				target.Edges = append(target.Edges, Edge{From: from, To: to})
			}
		}
	default:
		return nil, fmt.Errorf("architecture target schema %q, want %q or %q", header.Schema, legacyTarget, SchemaTarget)
	}
	if target.Module == "" {
		return nil, errors.New("architecture target: module is required")
	}
	return &target, nil
}

// yamlIndent is the indentation of the canonical YAML form.
const yamlIndent = 2

// Encode writes the target in its canonical YAML form.
func (t *Target) Encode(w io.Writer) error {
	enc := yaml.NewEncoder(w)
	enc.SetIndent(yamlIndent)
	file := targetFile{Schema: SchemaTarget, Module: t.Module, Layers: t.Layers, MayImport: t.MayImport, Moves: t.Moves,
		Packages: make(map[string]packageDeclaration, len(t.Packages))}
	for name, pkg := range t.Packages {
		file.Packages[name] = packageDeclaration{Package: pkg}
	}
	for _, edge := range t.Edges {
		pkg, ok := file.Packages[edge.From]
		if !ok {
			return fmt.Errorf("encode architecture target: unknown importing package %q", edge.From)
		}
		pkg.Imports = append(pkg.Imports, edge.To)
		file.Packages[edge.From] = pkg
	}
	for _, pkg := range file.Packages {
		slices.Sort(pkg.Imports)
	}
	if err := enc.Encode(file); err != nil {
		return fmt.Errorf("encode architecture target: %w", err)
	}
	return nil
}
