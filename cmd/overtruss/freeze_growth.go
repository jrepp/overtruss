package main

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/jrepp/overtruss/internal/engine"
)

// baselinePath is where a truss's baseline is written.
func baselinePath(p *engine.Truss) string {
	if p.Baseline != "" {
		return p.Baseline
	}
	return "truss/baselines/" + string(p.ID) + ".txt"
}

// grownNotePrefix starts the header line that records a decision to let a
// baseline grow. The lines are kept across baseline updates, so the history of every
// decision stays beside the debt it allowed.
const grownNotePrefix = "Grown at "

// allowlistPragma keeps a grow note out of the secret scanner's way.
// The note quotes the move's reason, and a moved name like replaceCheckoutKey
// makes detect-secrets call the line a secret keyword, which refuses the
// commit the baseline update was preparing. The pragma is detect-secrets' own per-line
// allowlist, so the note stays readable and every other line is still scanned.
const allowlistPragma = " # pragma: allowlist secret"

// baselineGrowth compares a new count with the recorded baseline. It
// returns the keys that would rise and the growth notes the recorded file
// already carries. A truss with no recorded baseline grows nothing: its
// first baseline update is the record. credit raises what a key is allowed by debt
// paid elsewhere in the same update (see splitCredit); nil credits nothing.
// A baseline otherwise only shrinks: an update records a rise only with a
// reviewed --grow-reason kept in its header beside the debt it allowed.
func baselineGrowth(root string, p *engine.Truss, t tally, credit map[string]int) (grown, notes []string, err error) {
	file := baselinePath(p)
	raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(file)))
	if errors.Is(err, fs.ErrNotExist) {
		return []string{}, []string{}, nil
	}
	if err != nil {
		return nil, nil, fmt.Errorf("baseline %s: %w", p.ID, err)
	}
	old, err := engine.ParseBaseline(strings.NewReader(string(raw)))
	if err != nil {
		return nil, nil, fmt.Errorf("baseline %s: %w", p.ID, err)
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if note, ok := strings.CutPrefix(line, "# "+grownNotePrefix); ok {
			notes = append(notes, grownNotePrefix+note)
		}
	}
	for key, n := range credit {
		old[key] += n
	}
	return unmoved(old, engine.BaselineOf(t.counts)), notes, nil
}

// splitCredit supports custom package-files ratchets paired with a custom
// large-file ratchet: splitting a recorded large file may add files to its
// package, and that same change pays for the new-file debt.
// Each declaration a recorded large file of the directory lost pays for
// one new file there. It credits nothing unless a large-file truss is
// recorded in the same run, so the paid debt is re-recorded beside the
// files it bought.
func splitCredit(root string, reg *engine.Registry, ids []engine.Code, tallies map[engine.Code]tally) (map[string]int, error) {
	for _, id := range ids {
		p := trussByID(reg, id)
		if p.Control.Check != "large-file" {
			continue
		}
		old, err := readBaseline(root, baselinePath(p))
		if errors.Is(err, fs.ErrNotExist) {
			return map[string]int{}, nil
		}
		if err != nil {
			return nil, fmt.Errorf("baseline %s: %w", id, err)
		}
		now := engine.BaselineOf(tallies[id].counts)
		credit := map[string]int{}
		for file, n := range old {
			if paid := n - now[file]; paid > 0 {
				credit[path.Dir(file)] += paid
			}
		}
		return credit, nil
	}
	return map[string]int{}, nil
}

// unmoved lists the keys that rose from old to now, leaving out moves. A
// new key is a move when a recorded key paid for it and the two name the
// same debt: they keep either their place or their name, or the file kept
// its name and the declaration in it was exported (see sameDebt). A key pays
// with the debt that left it - what it held and does not hold now - so a
// move that also shrinks its debt is not growth, and neither is a split
// that carried part of a file's debt to a new key: gomove rekeys a moved row
// on the same rule. A key that was recorded and rose, and an import edge,
// are always growth: one edge leaving never pays for another arriving.
func unmoved(old, now engine.Baseline) []string {
	var payers []string
	for key := range old {
		if now[key] < old[key] {
			payers = append(payers, key)
		}
	}
	sort.Strings(payers)
	var risen, added []string
	for key, n := range now {
		switch {
		case old[key] == 0:
			added = append(added, key)
		case n > old[key]:
			risen = append(risen, key)
		}
	}
	sort.Strings(added)
	var grown []string
	for _, key := range added {
		if i := slices.IndexFunc(payers, func(v string) bool { return old[v]-now[v] >= now[key] && sameDebt(v, key) }); i >= 0 {
			payers = slices.Delete(payers, i, i+1)
			continue
		}
		grown = append(grown, key)
	}
	grown = append(grown, risen...)
	out := make([]string, 0, len(grown))
	for _, key := range grown {
		out = append(out, fmt.Sprintf("%s: %d, allowed %d", key, now[key], old[key]))
	}
	sort.Strings(out)
	return out
}

// summarizeKeys names the first few grown keys and counts the rest.
// grownNote renders the one header line that records a decision to let a
// baseline grow. Every grow line this tool writes goes through here, so the
// detect-secrets pragma cannot be forgotten: the note quotes a move's reason,
// and a moved name like replaceCheckoutKey otherwise reads as a secret.
func grownNote(head, reason string, grown []string) string {
	return fmt.Sprintf("Grown at %.12s: %s (%s)%s", head, oneLine(reason), summarizeKeys(grown), allowlistPragma)
}

func summarizeKeys(keys []string) string {
	const shown = 5
	if len(keys) <= shown {
		return strings.Join(keys, "; ")
	}
	return fmt.Sprintf("%s; and %d more", strings.Join(keys[:shown], "; "), len(keys)-shown)
}

// oneLine folds a reason onto one header line.
func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// sameDebt reports whether two baseline keys can name the same debt: they
// keep either their place or their name. A move to another package keeps
// neither, but it keeps the file's name and exports the declarations it
// takes along, so a key whose file kept its name and whose declaration kept
// its letters names the same debt. Keys are "dir: Type", a file or
// directory path, or an import edge "a -> b", which is never a move.
func sameDebt(a, b string) bool {
	if strings.Contains(a, " -> ") || strings.Contains(b, " -> ") {
		return false
	}
	aPlace, aName := debtParts(a)
	bPlace, bName := debtParts(b)
	if aPlace == bPlace || aName == bName {
		return true
	}
	return path.Base(aPlace) == path.Base(bPlace) && strings.EqualFold(aName, bName)
}

func debtParts(key string) (place, name string) {
	if place, name, ok := strings.Cut(key, ": "); ok {
		return place, name
	}
	return path.Dir(key), path.Base(key)
}

// conflictMarker returns the marker a line opens, or "" for any other line.
// A marker is seven repeated characters followed by a space or the end of
// the line, the way git writes them.
func conflictMarker(line string) string {
	for _, marker := range []string{"<<<<<<<", "|||||||", "=======", ">>>>>>>"} {
		if rest, ok := strings.CutPrefix(line, marker); ok && (rest == "" || rest[0] == ' ' || rest[0] == '\t') {
			return marker
		}
	}
	return ""
}

// conflictLine returns the line of the first merge-conflict marker in a
// file, or 0 when the file is clean or absent. A rebase or merge
// that left markers in a baseline or the registry is damage the gate must
// refuse at every point: a truss reads its own baseline only at the points
// that run it, so at pre-commit the damage would stay invisible until CI.
func conflictLine(path string) (int, error) {
	fh, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	defer func() { _ = fh.Close() }()
	sc := bufio.NewScanner(fh)
	sc.Buffer(nil, 1<<30)
	for n := 1; sc.Scan(); n++ {
		if conflictMarker(sc.Text()) != "" {
			return n, nil
		}
	}
	return 0, sc.Err()
}

// refuseConflictedFile refuses a file that holds a merge-conflict marker,
// naming it as shown.
func refuseConflictedFile(path, shown string) error {
	line, err := conflictLine(path)
	if err != nil {
		return fmt.Errorf("read %s: %w", shown, err)
	}
	if line > 0 {
		return fmt.Errorf("%s:%d holds a merge-conflict marker; resolve the conflict, then run overtruss again", shown, line)
	}
	return nil
}

// refuseConflicted refuses a run when any named repository-relative file
// holds a merge-conflict marker.
func refuseConflicted(root string, files ...string) error {
	for _, rel := range files {
		if err := refuseConflictedFile(filepath.Join(root, filepath.FromSlash(rel)), rel); err != nil {
			return err
		}
	}
	return nil
}

// trussInputs are the files a run reads to decide: the registry, the
// recorded baselines and the architecture target.
func trussInputs(reg *engine.Registry) []string {
	files := make([]string, 0, len(reg.Trusses)+1)
	for i := range reg.Trusses {
		if p := &reg.Trusses[i]; p.Baseline != "" {
			files = append(files, p.Baseline)
		}
	}
	return append(files, architectureTarget)
}

// unscannableTree explains why recording a baseline over root would record
// a tree other than the one the next commit holds, or returns "". The scan
// reads the tracked and staged Go files, so an untracked file is invisible
// to it, and a file deleted without staging the deletion is still listed
// while it is gone. Outside a git checkout the scan walks the filesystem,
// so there is nothing to compare.
func unscannableTree(git gitFunc) string {
	out, err := git("status", "--porcelain", "-uall", "-z")
	if err != nil {
		return ""
	}
	var untracked, deleted int
	for entry := range strings.SplitSeq(out, "\x00") {
		if len(entry) < 4 || !strings.HasSuffix(entry, ".go") {
			continue
		}
		switch entry[:2] {
		case "??":
			untracked++
		case " D":
			deleted++
		}
	}
	switch {
	case untracked > 0 && deleted > 0:
		return fmt.Sprintf("%d untracked and %d deleted Go file(s) are not staged", untracked, deleted)
	case untracked > 0:
		return fmt.Sprintf("%d untracked Go file(s)", untracked)
	case deleted > 0:
		return fmt.Sprintf("%d deleted Go file(s) are not staged", deleted)
	}
	return ""
}

// refuseUnscannableTree refuses to record baselines over a tree the scan
// cannot read in full, and names the step that finishes the change.
func refuseUnscannableTree(git gitFunc, command string, codes []engine.Code) error {
	problem := unscannableTree(git)
	if problem == "" {
		return nil
	}
	names := make([]string, len(codes))
	for i, code := range codes {
		names[i] = string(code)
	}
	return fmt.Errorf("%s: %s, and the scan reads the index; run `git add -A` and `overtruss %s %s` again so the baseline records the tree the commit will hold",
		command, problem, command, strings.Join(names, " "))
}
