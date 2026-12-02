// Package config keeps its parser behind a type it owns.
package config

import (
	"fmt"

	"gopkg.in/yaml.v3"
)

// Document is the package's own type; what it holds is not its callers'
// business.
type Document struct {
	root *yaml.Node
}

// Parse returns the package's type.
func Parse(data []byte) (Document, error) {
	var node yaml.Node
	if err := yaml.Unmarshal(data, &node); err != nil {
		return Document{}, fmt.Errorf("parse config: %w", err)
	}
	return Document{root: &node}, nil
}

// Empty reports whether the document holds nothing.
func (d Document) Empty() bool { return d.root == nil || d.root.Kind == 0 }
