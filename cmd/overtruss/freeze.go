package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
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
