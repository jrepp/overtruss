// Package config hands its callers the parser it happens to use.
package config

import "gopkg.in/yaml.v3"

// Document is a YAML node: every importer now depends on the YAML library.
type Document struct {
	Root *yaml.Node
}

// Parse returns the library's own type.
func Parse(data []byte) (*yaml.Node, error) {
	var node yaml.Node
	if err := yaml.Unmarshal(data, &node); err != nil {
		return nil, err
	}
	return &node, nil
}
