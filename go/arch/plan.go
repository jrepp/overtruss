package arch

import (
	"encoding/json"
	"fmt"
	"io"
	"sort"

	"github.com/jrepp/overtruss/go/scan"
)

// SchemaPlan names the machine-readable move-list format the plan command
// writes and a move tool consumes.
const SchemaPlan = "overtruss/architecture-plan/v1"

// Plan is an ordered, risk-labeled list of moves that transform the current
// dependency graph into the declared target.
type Plan struct {
	Schema string `json:"schema"`
	Module string `json:"module"`
	Moves  []Move `json:"moves"`
}

// Move is one structural change. Only add-edge and remove-edge carry a review
// flag: removing an edge is safe decoupling, adding one changes the declared
// dependency surface.
type Move struct {
	Kind  string `json:"kind"`
	Dir   string `json:"dir,omitempty"`
	Layer string `json:"layer,omitempty"`
	From  string `json:"from,omitempty"`
	To    string `json:"to,omitempty"`
	Into  string `json:"into,omitempty"`
	// Review marks a move that changes the declared surface and so needs
	// review before it becomes permanent.
	Review *bool `json:"review,omitempty"`
}

// PlanGraph diffs the current graph against the target and returns the moves
// that converge one into the other, ordered safe-first: remove edges, add
// edges, create packages, then merge the current packages the target no longer
// places.
func PlanGraph(graph scan.DependencyGraph, target *Target) *Plan {
	currentPackages := make(map[string]bool, len(graph.Packages))
	currentEdges := make(map[[2]string]bool)
	for _, pkg := range graph.Packages {
		currentPackages[pkg.Directory] = true
		for _, imp := range pkg.Imports {
			currentEdges[[2]string{pkg.Directory, imp}] = true
		}
	}
	targetEdges := make(map[[2]string]bool, len(target.Edges))
	for _, edge := range target.Edges {
		targetEdges[[2]string{edge.From, edge.To}] = true
	}

	plan := &Plan{Schema: SchemaPlan, Module: graph.Module}

	var removes []Move
	for edge := range currentEdges {
		if !targetEdges[edge] {
			removes = append(removes, Move{Kind: "remove-edge", From: edge[0], To: edge[1], Review: boolPtr(false)})
		}
	}
	sortMoves(removes)

	var adds []Move
	for edge := range targetEdges {
		if !currentEdges[edge] {
			adds = append(adds, Move{Kind: "add-edge", From: edge[0], To: edge[1], Review: boolPtr(true)})
		}
	}
	sortMoves(adds)

	var creates []Move
	for dir, pkg := range target.Packages {
		if !currentPackages[dir] {
			creates = append(creates, Move{Kind: "create-package", Dir: dir, Layer: pkg.Layer})
		}
	}
	sortMoves(creates)

	// A current package the target no longer places must be merged elsewhere,
	// but the destination is not derivable from the target yet: Into is left
	// empty until a richer target declares it.
	var merges []Move
	for dir := range currentPackages {
		if _, ok := target.Packages[dir]; !ok {
			merges = append(merges, Move{Kind: "merge-package", From: dir})
		}
	}
	sortMoves(merges)

	plan.Moves = append(plan.Moves, removes...)
	plan.Moves = append(plan.Moves, adds...)
	plan.Moves = append(plan.Moves, creates...)
	plan.Moves = append(plan.Moves, merges...)
	return plan
}

// Write encodes the plan in its canonical JSON form.
func (p *Plan) Write(w io.Writer) error {
	encoder := json.NewEncoder(w)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(p); err != nil {
		return fmt.Errorf("encode architecture plan: %w", err)
	}
	return nil
}

// boolPtr returns a pointer to a fixed bool, so each move owns its flag.
func boolPtr(b bool) *bool { return &b }

// sortMoves orders moves deterministically by their subject.
func sortMoves(moves []Move) {
	sort.Slice(moves, func(i, j int) bool {
		a, b := moves[i], moves[j]
		switch {
		case a.From != b.From:
			return a.From < b.From
		case a.To != b.To:
			return a.To < b.To
		case a.Dir != b.Dir:
			return a.Dir < b.Dir
		default:
			return a.Kind < b.Kind
		}
	})
}
