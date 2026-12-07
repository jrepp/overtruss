package arch

import (
	"fmt"
	"maps"
	"slices"
)

// HasLayerRule reports whether the target declares a layer rule in either
// form: an ordered layers line or a may_import matrix.
func (t *Target) HasLayerRule() bool {
	return len(t.Layers) > 0 || len(t.MayImport) > 0
}

// LayerOf returns the layer the target places dir in. A package that is not
// declared, or is declared without a layer, has none and is exempt from the
// layer rule.
func (t *Target) LayerOf(dir string) (string, bool) {
	pkg, ok := t.Packages[dir]
	if !ok || pkg.Layer == "" {
		return "", false
	}
	return pkg.Layer, true
}

// LayerAllows reports whether a package of layer from may import a package of
// layer to. With a may_import matrix, to must be listed under from. With a
// layers line, to must be from or deeper. A layer the rule does not declare
// allows nothing; LayerProblems reports it.
func (t *Target) LayerAllows(from, to string) bool {
	if len(t.MayImport) > 0 {
		return slices.Contains(t.MayImport[from], to)
	}
	i, j := slices.Index(t.Layers, from), slices.Index(t.Layers, to)
	return i >= 0 && j >= 0 && i <= j
}

// declaresLayer reports whether the target's layer rule names layer.
func (t *Target) declaresLayer(layer string) bool {
	if len(t.MayImport) > 0 {
		_, ok := t.MayImport[layer]
		return ok
	}
	return slices.Contains(t.Layers, layer)
}

// LayerProblems lists the faults that leave the layer rule without a
// meaning: both forms set, a package in an undeclared layer, and a matrix
// list that names an undeclared layer. Validate reports the rest of the
// target's soundness.
func (t *Target) LayerProblems() []string {
	var out []string
	if len(t.Layers) > 0 && len(t.MayImport) > 0 {
		out = append(out, "set layers or may_import, not both")
	}
	for _, from := range slices.Sorted(maps.Keys(t.MayImport)) {
		for _, to := range t.MayImport[from] {
			if _, ok := t.MayImport[to]; !ok {
				out = append(out, fmt.Sprintf("layer %q may import undeclared layer %q", from, to))
			}
		}
	}
	for _, dir := range slices.Sorted(maps.Keys(t.Packages)) {
		if layer := t.Packages[dir].Layer; layer != "" && !t.declaresLayer(layer) {
			out = append(out, fmt.Sprintf("package %s names unknown layer %q", dir, layer))
		}
	}
	return out
}

// layerEdgeViolation describes a declared edge the layer rule refuses, or ""
// when it is allowed or either end has no declared layer.
func (t *Target) layerEdgeViolation(edge Edge) string {
	from, fromOK := t.LayerOf(edge.From)
	to, toOK := t.LayerOf(edge.To)
	if !fromOK || !toOK || !t.declaresLayer(from) || !t.declaresLayer(to) || t.LayerAllows(from, to) {
		return ""
	}
	if len(t.MayImport) > 0 {
		return fmt.Sprintf("edge %s -> %s crosses layers: layer %q may not import %q", edge.From, edge.To, from, to)
	}
	return fmt.Sprintf("edge %s -> %s depends outward: layer %q -> %q", edge.From, edge.To, from, to)
}
