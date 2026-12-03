package arch

import "github.com/jrepp/overtruss/go/scan"

// FromGraph seeds a target that matches the current dependency graph: every
// package directory becomes a package with no layer, and every internal import
// becomes an allowed edge. The result declares zero drift and is ready to edit.
func FromGraph(graph scan.DependencyGraph) *Target {
	target := &Target{
		Schema:   SchemaTarget,
		Module:   graph.Module,
		Packages: make(map[string]Package, len(graph.Packages)),
	}
	for _, pkg := range graph.Packages {
		target.Packages[pkg.Directory] = Package{}
		for _, imp := range pkg.Imports {
			target.Edges = append(target.Edges, Edge{From: pkg.Directory, To: imp})
		}
	}
	return target
}
