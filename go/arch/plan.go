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

// MoveKind is the type of a plan move.
type MoveKind string

// Move kinds a plan can carry.
const (
	KindCreatePackage MoveKind = "create-package"
	KindMovePackage   MoveKind = "move-package"
	KindMergePackage  MoveKind = "merge-package"
	KindSplitPackage  MoveKind = "split-package"
	KindAddEdge       MoveKind = "add-edge"
	KindRemoveEdge    MoveKind = "remove-edge"
)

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
	Kind  MoveKind `json:"kind"`
	Dir   string   `json:"dir,omitempty"`
	Layer string   `json:"layer,omitempty"`
	From  string   `json:"from,omitempty"`
	To    string   `json:"to,omitempty"`
	Into  string   `json:"into,omitempty"`
	// Review marks a move that changes the declared surface and so needs
	// review before it becomes permanent.
	Review *bool `json:"review,omitempty"`
}

// PlanGraph diffs the current graph against the target and returns the moves
// that converge one into the other. The target's relocations rename or merge
// current packages; the plan remaps the current graph through them before
// diffing edges and packages, then orders moves so a tool applies them safely:
// create packages, relocate code, then adjust edges. A current package with no
// declared destination is emitted as a merge-package with an empty Into and a
// review flag.
func PlanGraph(graph scan.DependencyGraph, target *Target) *Plan {
	relocate := make(map[string]string, len(target.Moves))
	moveSource := make(map[string]bool, len(target.Moves))
	for _, move := range target.Moves {
		dest := move.To
		if dest == "" {
			dest = move.Into
		}
		relocate[move.From] = dest
		moveSource[move.From] = true
	}
	remap := func(dir string) string {
		if to, ok := relocate[dir]; ok {
			return to
		}
		return dir
	}

	originalDirs := make(map[string]bool, len(graph.Packages))
	remappedDirs := make(map[string]bool, len(graph.Packages))
	currentEdges := make(map[[2]string]bool)
	for _, pkg := range graph.Packages {
		originalDirs[pkg.Directory] = true
		remappedDirs[remap(pkg.Directory)] = true
		for _, imp := range pkg.Imports {
			currentEdges[[2]string{remap(pkg.Directory), remap(imp)}] = true
		}
	}
	targetEdges := make(map[[2]string]bool, len(target.Edges))
	for _, edge := range target.Edges {
		targetEdges[[2]string{edge.From, edge.To}] = true
	}

	plan := &Plan{Schema: SchemaPlan, Module: graph.Module}

	var creates []Move
	for dir, pkg := range target.Packages {
		if !remappedDirs[dir] {
			creates = append(creates, Move{Kind: KindCreatePackage, Dir: dir, Layer: pkg.Layer})
		}
	}
	sortMoves(creates)

	var renames, merges []Move
	for _, move := range target.Moves {
		if !originalDirs[move.From] {
			continue
		}
		if move.To != "" {
			renames = append(renames, Move{Kind: KindMovePackage, From: move.From, To: move.To})
		} else {
			merges = append(merges, Move{Kind: KindMergePackage, From: move.From, Into: move.Into})
		}
	}
	sortMoves(renames)
	sortMoves(merges)

	var removes []Move
	for edge := range currentEdges {
		if !targetEdges[edge] {
			removes = append(removes, Move{Kind: KindRemoveEdge, From: edge[0], To: edge[1], Review: boolPtr(false)})
		}
	}
	sortMoves(removes)

	var adds []Move
	for edge := range targetEdges {
		if !currentEdges[edge] {
			adds = append(adds, Move{Kind: KindAddEdge, From: edge[0], To: edge[1], Review: boolPtr(true)})
		}
	}
	sortMoves(adds)

	var unplaced []Move
	for dir := range originalDirs {
		_, inTarget := target.Packages[dir]
		if !moveSource[dir] && !inTarget {
			unplaced = append(unplaced, Move{Kind: KindMergePackage, From: dir, Review: boolPtr(true)})
		}
	}
	sortMoves(unplaced)

	plan.Moves = append(plan.Moves, creates...)
	plan.Moves = append(plan.Moves, renames...)
	plan.Moves = append(plan.Moves, merges...)
	plan.Moves = append(plan.Moves, removes...)
	plan.Moves = append(plan.Moves, adds...)
	plan.Moves = append(plan.Moves, unplaced...)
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
