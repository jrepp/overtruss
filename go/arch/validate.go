package arch

import (
	"fmt"
	"sort"
	"strings"
)

// Validate checks the target is sound and returns one line per violation, so a
// caller can name each problem. It reports unknown layers and packages, edges
// that point outward across the declared layer order, and import cycles. A
// target with no layers skips layer checks, and a package with no layer is
// exempt from layer ordering. Layers are ordered from outer to inner: an edge
// may go inward (equal or deeper) but never outward from a deeper layer to a
// shallower one. A relocation declares exactly one destination (a rename via To
// or a merge via Into), which must be a staying package, while its source is
// relocated away.
func (t *Target) Validate() []string {
	var violations []string
	layerIndex := make(map[string]int, len(t.Layers))
	for i, name := range t.Layers {
		layerIndex[name] = i
	}

	for dir, pkg := range t.Packages {
		if pkg.Layer == "" {
			continue
		}
		if _, ok := layerIndex[pkg.Layer]; !ok {
			violations = append(violations, fmt.Sprintf("package %s names unknown layer %q", dir, pkg.Layer))
		}
	}

	for _, edge := range t.Edges {
		if _, ok := t.Packages[edge.From]; !ok {
			violations = append(violations, fmt.Sprintf("edge %s -> %s names unknown package %q", edge.From, edge.To, edge.From))
		}
		if _, ok := t.Packages[edge.To]; !ok {
			violations = append(violations, fmt.Sprintf("edge %s -> %s names unknown package %q", edge.From, edge.To, edge.To))
		}
	}

	seenEdges := map[[2]string]bool{}
	for _, edge := range t.Edges {
		key := [2]string{edge.From, edge.To}
		if seenEdges[key] {
			violations = append(violations, fmt.Sprintf("duplicate edge %s -> %s", edge.From, edge.To))
		}
		seenEdges[key] = true
	}

	for _, edge := range t.Edges {
		from, fromOK := t.Packages[edge.From]
		to, toOK := t.Packages[edge.To]
		if !fromOK || !toOK || from.Layer == "" || to.Layer == "" {
			continue
		}
		if i, iOK := layerIndex[from.Layer]; iOK {
			if j, jOK := layerIndex[to.Layer]; jOK && i > j {
				violations = append(violations, fmt.Sprintf("edge %s -> %s depends outward: layer %q -> %q", edge.From, edge.To, from.Layer, to.Layer))
			}
		}
	}

	seenFrom := map[string]bool{}
	for _, move := range t.Moves {
		if (move.To == "") == (move.Into == "") {
			violations = append(violations, fmt.Sprintf("move %s: set exactly one of to or into", move.From))
			continue
		}
		if seenFrom[move.From] {
			violations = append(violations, fmt.Sprintf("move %s: duplicate source", move.From))
		}
		seenFrom[move.From] = true
		dest := move.To
		if dest == "" {
			dest = move.Into
		}
		if _, ok := t.Packages[dest]; !ok {
			violations = append(violations, fmt.Sprintf("move %s: destination %q is not a target package", move.From, dest))
		}
		if _, ok := t.Packages[move.From]; ok {
			violations = append(violations, fmt.Sprintf("move %s: source is also a target package", move.From))
		}
	}

	violations = append(violations, t.cycles()...)
	sort.Strings(violations)
	return violations
}

// cycles returns one line per import cycle among the target's edges: self-loops
// and strongly connected components of two or more packages.
func (t *Target) cycles() []string {
	adj := make(map[string][]string, len(t.Packages))
	for _, edge := range t.Edges {
		adj[edge.From] = append(adj[edge.From], edge.To)
	}

	var out []string
	for _, edge := range t.Edges {
		if edge.From == edge.To {
			out = append(out, fmt.Sprintf("import cycle: %s", edge.From))
		}
	}

	nodes := make(map[string]bool, len(t.Packages)+2*len(t.Edges))
	for dir := range t.Packages {
		nodes[dir] = true
	}
	for _, edge := range t.Edges {
		nodes[edge.From] = true
		nodes[edge.To] = true
	}
	ordered := make([]string, 0, len(nodes))
	for dir := range nodes {
		ordered = append(ordered, dir)
	}
	sort.Strings(ordered)

	index := 0
	stack := make([]string, 0, len(nodes))
	onStack := make(map[string]bool, len(nodes))
	idx := make(map[string]int, len(nodes))
	low := make(map[string]int, len(nodes))
	var strongconnect func(string)
	strongconnect = func(v string) {
		idx[v], low[v] = index, index
		index++
		stack = append(stack, v)
		onStack[v] = true
		for _, w := range adj[v] {
			if _, seen := idx[w]; !seen {
				strongconnect(w)
				if low[w] < low[v] {
					low[v] = low[w]
				}
			} else if onStack[w] && idx[w] < low[v] {
				low[v] = idx[w]
			}
		}
		if low[v] != idx[v] {
			return
		}
		var component []string
		for {
			w := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			onStack[w] = false
			component = append(component, w)
			if w == v {
				break
			}
		}
		if len(component) > 1 {
			sort.Strings(component)
			out = append(out, fmt.Sprintf("import cycle: %s", strings.Join(component, ", ")))
		}
	}
	for _, dir := range ordered {
		if _, seen := idx[dir]; !seen {
			strongconnect(dir)
		}
	}
	return out
}
