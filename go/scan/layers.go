package scan

import (
	"errors"
	"fmt"
	"path"
	"sort"
	"strings"
)

// CheckLayerEdges names the check that reports imports the declared layer
// rule refuses. It needs a LayerPolicy, so Count and Findings reject it; use
// LayerEdges.
const CheckLayerEdges = "layer-edges"

// ErrNeedsLayerPolicy reports a layer-edges measurement requested without the
// layer policy it is judged against.
var ErrNeedsLayerPolicy = errors.New("trussscan: layer-edges needs a declared layer rule; measure it with LayerEdges")

// LayerPolicy places package directories in layers and says which layer may
// import which. A package it does not place is exempt.
type LayerPolicy interface {
	LayerOf(dir string) (layer string, ok bool)
	LayerAllows(from, to string) bool
}

// LayerEdge is one import between two placed packages that the policy
// refuses.
type LayerEdge struct {
	From, To, FromLayer, ToLayer string
}

// Key is the baseline key of the edge, the same key import-edges uses.
func (e LayerEdge) Key() string { return e.From + " -> " + e.To }

// Finding is the reader-facing row of the edge, attributed to the importer.
func (e LayerEdge) Finding() Finding {
	return Finding{Path: e.From, Text: fmt.Sprintf("%s -> %s (layer %s may not import %s)", e.From, e.To, e.FromLayer, e.ToLayer)}
}

// LayerEdges lists, sorted, each import between two placed packages that the
// policy refuses. Test files are left out. Modules nested below the root
// count when their import paths lie under the root module's, keyed by their
// directory under the root, so one layer rule can separate them.
func (t *Tree) LayerEdges(policy LayerPolicy, include []string) []LayerEdge {
	var out []LayerEdge
	for from, tos := range t.edgesAcrossModules(include) {
		fromLayer, ok := policy.LayerOf(from)
		if !ok {
			continue
		}
		for to := range tos {
			toLayer, ok := policy.LayerOf(to)
			if !ok || policy.LayerAllows(fromLayer, toLayer) {
				continue
			}
			out = append(out, LayerEdge{From: from, To: to, FromLayer: fromLayer, ToLayer: toLayer})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key() < out[j].Key() })
	return out
}

// LayerEdgeCounts is the layer-edges measurement: one count per refused
// import, keyed like import-edges.
func LayerEdgeCounts(edges []LayerEdge) map[string]int {
	out := make(map[string]int, len(edges))
	for _, e := range edges {
		out[e.Key()] = 1
	}
	return out
}

// LayerEdgeFindings returns the reader-facing rows of the edges in order.
func LayerEdgeFindings(edges []LayerEdge) []Finding {
	out := make([]Finding, 0, len(edges))
	for _, e := range edges {
		out = append(out, e.Finding())
	}
	return out
}

// edgesAcrossModules is edges over production files of the root module and of
// every nested module: an import of <root module>/x names directory x
// whichever module holds it.
func (t *Tree) edgesAcrossModules(include []string) map[string]map[string]bool {
	out := map[string]map[string]bool{}
	if t.Module == "" {
		return out
	}
	for rel, facts := range t.Files {
		if isTest(rel) {
			continue
		}
		from := path.Dir(rel)
		if !included(from+"/", include) && !included(from, include) {
			continue
		}
		for _, imp := range facts.Imports {
			to, ok := t.dirUnderRoot(imp)
			if !ok || to == from {
				continue
			}
			if out[from] == nil {
				out[from] = map[string]bool{}
			}
			out[from][to] = true
		}
	}
	return out
}

// dirUnderRoot maps an import path to a directory under the root, whether the
// root module or a nested one holds it.
func (t *Tree) dirUnderRoot(importPath string) (string, bool) {
	if importPath == t.Module {
		return ".", true
	}
	return strings.CutPrefix(importPath, t.Module+"/")
}
