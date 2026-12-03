package main

import (
	"fmt"
	"path/filepath"

	"github.com/spf13/afero"

	"github.com/jrepp/overtruss/go/arch"
	"github.com/jrepp/overtruss/internal/move"
)

// dirMode is the permission for a created package directory.
const dirMode = 0o755

// applyPlan applies the plan's moves in order against the module at root. A
// move flagged review:true stops the run unless force is set. The engine is
// idempotent, so a plan can be replayed after a partial run.
func applyPlan(fsys afero.Fs, root string, plan *arch.Plan, force bool) ([]string, error) {
	var notes []string
	for _, m := range plan.Moves {
		if m.Review != nil && *m.Review && !force {
			return notes, fmt.Errorf("%s %s needs review; re-run with --force to apply it", m.Kind, describe(m))
		}
		switch m.Kind {
		case arch.KindCreatePackage:
			dir := filepath.Join(root, filepath.FromSlash(m.Dir))
			if err := fsys.MkdirAll(dir, dirMode); err != nil {
				return notes, fmt.Errorf("create-package %s: %w", m.Dir, err)
			}
			notes = append(notes, "created "+m.Dir)
		case arch.KindMovePackage:
			if _, err := move.MovePackage(fsys, root, m.From, m.To); err != nil {
				return notes, fmt.Errorf("move-package %s -> %s: %w", m.From, m.To, err)
			}
			notes = append(notes, "moved "+m.From+" -> "+m.To)
		case arch.KindMergePackage:
			if m.Into == "" {
				return notes, fmt.Errorf("merge-package %s has no destination; declare moves[].into in the target", m.From)
			}
			if _, err := move.MergePackage(fsys, root, m.From, m.Into); err != nil {
				return notes, fmt.Errorf("merge-package %s into %s: %w", m.From, m.Into, err)
			}
			notes = append(notes, "merged "+m.From+" into "+m.Into)
		case arch.KindAddEdge, arch.KindRemoveEdge:
			notes = append(notes, string(m.Kind)+" "+m.From+" -> "+m.To+" (intent recorded; edit imports by hand)")
		default:
			return notes, fmt.Errorf("unknown move kind %q", m.Kind)
		}
	}
	return notes, nil
}

// describe names the subject of a move for an error.
func describe(m arch.Move) string {
	switch m.Kind {
	case arch.KindCreatePackage:
		return m.Dir
	case arch.KindMergePackage:
		return m.From + " into " + m.Into
	default:
		if m.To != "" {
			return m.From + " -> " + m.To
		}
		return m.From
	}
}
