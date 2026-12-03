// Package arch holds the versioned target-architecture data models: the
// reviewable file that declares the packages, layers, and dependency surface a
// Go module should converge toward, and the snapshot of the current graph that
// a plan diffs against it.
package arch

import (
	"errors"
	"fmt"
	"io"

	"gopkg.in/yaml.v3"
)

// SchemaTarget names the architecture-target file format this package reads
// and writes.
const SchemaTarget = "overtruss/architecture-target/v1"

// Target is the declared architecture a module should have: its packages, the
// layers and owners they belong to, and the allowed dependency surface.
type Target struct {
	Schema   string             `yaml:"schema"`
	Module   string             `yaml:"module"`
	Layers   []string           `yaml:"layers,omitempty"`
	Packages map[string]Package `yaml:"packages,omitempty"`
	Edges    []Edge             `yaml:"edges,omitempty"`
	Moves    []Relocation       `yaml:"moves,omitempty"`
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
	var target Target
	if err := yaml.Unmarshal(data, &target); err != nil {
		return nil, fmt.Errorf("parse architecture target: %w", err)
	}
	if target.Schema != SchemaTarget {
		return nil, fmt.Errorf("architecture target schema %q, want %q", target.Schema, SchemaTarget)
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
	if err := enc.Encode(t); err != nil {
		return fmt.Errorf("encode architecture target: %w", err)
	}
	return nil
}
