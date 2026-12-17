package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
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

// freezeCmdWithConfig is the compatibility spelling of baselineCmdWithConfig.
func freezeCmdWithConfig(ctx context.Context, args []string, config processConfig) int {
	return recordBaselineCmdWithConfig(ctx, args, config, "freeze")
}

func baselineCmdWithConfig(ctx context.Context, args []string, config processConfig) int {
	return recordBaselineCmdWithConfig(ctx, args, config, "baseline")
}

// recordBaselineCmdWithConfig measures named trusses over the whole module
// and records shrink-only allowances. It does not edit the registry: a mode
// change is a reviewed project-policy diff.
func recordBaselineCmdWithConfig(ctx context.Context, args []string, config processConfig, command string) int {
	fs := flag.NewFlagSet(command, flag.ContinueOnError)
	var rf runFlags
	rf.register(fs, "", config)
	growReason := fs.String("grow-reason", "", "why recorded debt may grow, and who decided it; written into the baseline for review (required when a count would rise)")
	args, err := parseInterspersed(fs, args)
	if err != nil {
		return exitCommandError
	}
	if len(args) == 0 {
		return fail(fmt.Errorf("%s needs at least one truss code: overtruss %s TRUSS_CODE", command, command))
	}
	src, err := rf.loadRegistry()
	if err != nil {
		return fail(err)
	}
	if src.builtin {
		return fail(errNeedsOwnRegistry(command))
	}
	reg := src.reg
	if err := refuseConflicted(rf.root, trussInputs(reg)...); err != nil {
		return fail(err)
	}
	codes := make([]engine.Code, 0, len(args))
	for _, arg := range args {
		code := canonicalCode(reg, arg)
		p := trussByID(reg, code)
		if p.ID == "" {
			return fail(fmt.Errorf("%s: unknown truss code %q", command, arg))
		}
		if p.Mode == engine.ModeBlock || p.Mode == engine.ModeReview {
			return fail(fmt.Errorf("%s %s: mode %s has no baseline; baseline recording supports observe and ratchet trusses", command, code, p.Mode))
		}
		if !slices.Contains(codes, code) {
			codes = append(codes, code)
		}
	}
	git := gitIn(ctx, rf.root)
	if err := refuseUnscannableTree(git, command, codes); err != nil {
		return fail(err)
	}
	head, _, err := headState(git)
	if err != nil {
		return fail(err)
	}
	b := rf.bindings(ctx, reg)
	tallies, err := b.wholeTallies(ctx, codes)
	if err != nil {
		return fail(err)
	}
	for _, id := range codes {
		if trussByID(reg, id).Control.Tool == engine.ToolCoverage {
			if err := requireCompleteProfile(b.coverageEvidence(ctx, tallies[id].coveragePackages)); err != nil {
				return fail(err)
			}
		}
	}
	credit, err := splitCredit(rf.root, reg, codes, tallies)
	if err != nil {
		return fail(err)
	}
	notes := make(map[engine.Code][]string, len(codes))
	var refused []string
	for _, id := range codes {
		p := trussByID(reg, id)
		var paid map[string]int
		if isPackageFilesControl(p) {
			paid = credit
		}
		grown, kept, err := baselineGrowth(rf.root, p, tallies[id], paid)
		if err != nil {
			return fail(err)
		}
		notes[id] = kept
		switch {
		case len(grown) == 0:
		case strings.TrimSpace(*growReason) == "":
			refusal := fmt.Sprintf("%s would grow at %d keys: %s", id, len(grown), summarizeKeys(grown))
			if isPackageFilesControl(p) && credit == nil {
				refusal += " (for a custom package-files ratchet, record its paired large-file baseline when new files split a recorded large file)"
			}
			refused = append(refused, refusal)
		default:
			notes[id] = append(notes[id], grownNote(head, *growReason, grown))
		}
	}
	if len(refused) > 0 {
		return fail(fmt.Errorf("baseline recording only accepts shrinkage unless growth is explained; nothing was written:\n  %s\n"+
			"Change the code so the count does not rise (each truss's fix says how). If the owner decided to take the debt, "+
			"rerun with --grow-reason \"<why, and who decided>\"; the reason is written into the baseline for review",
			strings.Join(refused, "\n  ")))
	}
	for _, id := range codes {
		file, err := writeBaseline(rf.root, trussByID(reg, id), tallies[id], head, notes[id])
		if err != nil {
			return fail(err)
		}
		fmt.Printf("overtruss: recorded baseline for %s at %d → %s\n", id, tallies[id].total(), file)
		if trussByID(reg, id).Mode == engine.ModeObserve {
			fmt.Printf("  next: in %s set %s to `mode: ratchet` with `baseline: %s`\n", registryDefault, id, file)
		}
	}
	return 0
}

// parseInterspersed parses flags wherever they appear among the
// positional arguments, which it returns in order. The standard flag
// package stops at the first positional argument, so `baseline CODE
// --grow-reason TEXT` would read the flag as a truss code. A "--"
// argument ends flag parsing.
func parseInterspersed(fs *flag.FlagSet, args []string) ([]string, error) {
	var positional []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		rest := fs.Args()
		if len(rest) == 0 {
			return positional, nil
		}
		if consumed := len(args) - len(rest); consumed > 0 && args[consumed-1] == "--" {
			return append(positional, rest...), nil
		}
		positional = append(positional, rest[0])
		args = rest[1:]
	}
}

// writeBaseline writes one truss's counts as its baseline under root and
// returns the root-relative path.
func writeBaseline(root string, p *engine.Truss, t tally, head string, notes []string) (string, error) {
	file := baselinePath(p)
	header := fmt.Sprintf("%s: %s\n%s\nRecorded at %.12s by `overtruss baseline %s`. This list may only shrink.\nFormat: <count> <key> or quoted <count> <Go double-quoted key>",
		p.ID, p.Title, p.Rule, head, p.ID)
	if len(notes) > 0 {
		header += "\n" + strings.Join(notes, "\n")
	}
	abs := filepath.Join(root, filepath.FromSlash(file))
	if err := os.MkdirAll(filepath.Dir(abs), privateDirMode); err != nil {
		return "", fmt.Errorf("baseline %s: %w", p.ID, err)
	}
	if err := os.WriteFile(abs, []byte(engine.FormatBaseline(header, engine.BaselineOf(t.counts))), privateFileMode); err != nil {
		return "", fmt.Errorf("baseline %s: %w", p.ID, err)
	}
	return file, nil
}

func requireCompleteProfile(evidence engine.CoverageScope) error {
	var reason string
	switch {
	case len(evidence.Missing) > 0:
		reason = "missing active packages: " + strings.Join(evidence.Missing, ", ")
	case len(evidence.OutsideModule) > 0:
		reason = "profile includes packages outside the module: " + strings.Join(evidence.OutsideModule, ", ")
	case evidence.Detail != "":
		reason = evidence.Detail
	case !evidence.Complete:
		reason = "profile does not cover every active package with executable statements"
	default:
		return nil
	}
	return fmt.Errorf("coverage baseline requires a complete module profile: %s", reason)
}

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
