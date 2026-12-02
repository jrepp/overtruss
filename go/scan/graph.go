package scan

import (
	"slices"
)

// DependencyGraph is the versioned interchange format for module-wide analyses.
// Edges point from each package directory to its direct internal imports.
type DependencyGraph struct {
	Schema   string                `json:"schema"`
	Module   string                `json:"module"`
	Packages []PackageDependencies `json:"packages"`
}

// PackageDependencies uses module-relative directories, with "." for the root.
type PackageDependencies struct {
	Directory string   `json:"directory"`
	Imports   []string `json:"imports"`
}

// DependencyGraph builds the internal import graph in deterministic order.
// Package inventory includes test-only packages. Edges omit _test.go imports.
func (t *Tree) DependencyGraph() DependencyGraph {
	edges := t.edges(false, nil)
	dirs := t.PackageDirs()
	present := make(map[string]bool, len(dirs))
	for _, dir := range dirs {
		present[dir] = true
	}
	packages := make([]PackageDependencies, 0, len(dirs))
	for _, dir := range dirs {
		imports := make([]string, 0, len(edges[dir]))
		for target := range edges[dir] {
			if present[target] {
				imports = append(imports, target)
			}
		}
		slices.Sort(imports)
		packages = append(packages, PackageDependencies{Directory: dir, Imports: imports})
	}
	return DependencyGraph{Schema: "overtruss/go-import-graph/v1", Module: t.Module, Packages: packages}
}
