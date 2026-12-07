package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/jrepp/overtruss/go/scan"
	"github.com/jrepp/overtruss/internal/engine"
)

// findingsCmd lists every finding of one truss over the whole module, one
// per line on stdout, so the list can be read, grepped or piped. Paths
// after the truss code keep only the findings under them. It decides
// nothing and writes nothing, so it also runs against the built-in
// registry.
func findingsCmdWithConfig(ctx context.Context, stdout, stderr io.Writer, args []string, config processConfig) int {
	fs := flag.NewFlagSet("findings", flag.ContinueOnError)
	var rf runFlags
	rf.register(fs, "", config)
	if err := fs.Parse(args); err != nil {
		return exitCommandError
	}
	if fs.NArg() == 0 {
		return fail(errors.New("findings needs a truss code: overtruss findings TRUSS_CODE [path...]"))
	}
	src, err := rf.loadRegistry()
	if err != nil {
		return fail(err)
	}
	id, under := canonicalCode(src.reg, fs.Arg(0)), fs.Args()[1:]
	p := trussByID(src.reg, id)
	if p.ID == "" {
		return fail(fmt.Errorf("%s is not in the registry (%s)", id, src.label))
	}
	if p.Planned != "" {
		return findingsUnavailable(stderr, id, "the control is planned: "+p.Planned)
	}
	if p.Mode == engine.ModeReview {
		return findingsUnavailable(stderr, id, "review controls are decided by recorded verdicts, not mechanical findings")
	}
	if !p.Mechanical() {
		return findingsUnavailable(stderr, id, fmt.Sprintf("the %s control does not produce mechanical findings", p.Control.Tool))
	}
	if src.builtin {
		if reason := p.RepositoryBound(); reason != "" {
			return findingsUnavailable(stderr, id, "the built-in registry cannot run this repository-bound control in a foreign repository: "+reason)
		}
	}
	excluded, err := rf.withoutProfile(src.reg, nil)
	if err != nil {
		say(stderr, "overtruss: %v\n", err)
		return exitCommandError
	}
	excluded = withoutLayerRule(rf.root, src.reg, excluded)
	if excluded != nil {
		if reason := excluded[id]; reason != "" {
			return findingsUnavailable(stderr, id, reason)
		}
	}
	resolvedUnder, err := resolveExplicitPaths(rf.root, under, "findings")
	if err != nil {
		say(stderr, "overtruss: %v\n", err)
		return exitCommandError
	}
	tallies, err := rf.bindings(ctx, src.reg).wholeTallies(ctx, []engine.Code{id})
	if err != nil {
		return fail(err)
	}
	t := tallies[id]
	var lines []string
	var summary string
	if p.Control.Tool == engine.ToolCoverage {
		if len(t.coveragePackages) == 0 {
			return findingsUnavailable(stderr, id, fmt.Sprintf("coverage profile contains no package data; write one with `%s`", coverageCommand(rf.coverage)))
		}
		var represented int
		lines, represented, err = coverageFindingsScope(resolvedUnder, t)
		if err != nil {
			return findingsUnavailable(stderr, id, err.Error())
		}
		summary = fmt.Sprintf("%d package(s) below target; profile represents %d package(s)", len(lines), represented)
		if len(under) > 0 {
			summary += " in the requested scope"
		}
	} else {
		selected := findingsUnder(t.lines, resolvedUnder)
		lines = scan.FindingTexts(selected)
		summary = fmt.Sprintf("%d finding line(s)", len(lines))
		if isPackageFilesControl(p) {
			files := 0
			for _, finding := range selected {
				files += t.counts[finding.Path]
			}
			summary = fmt.Sprintf("%d oversized package directories; %d production Go files total", len(lines), files)
		}
	}
	for _, line := range lines {
		if err := writeOutput(stdout, []byte(reportField(line)+"\n")); err != nil {
			return outputFailure(stderr, "findings", err)
		}
	}
	say(stderr, "overtruss: %s %s (%s, %s): %s\n", p.ID, p.Title, p.Mode, p.Control.Tool, summary)
	say(stderr, "  rule:    %s\n  fix:     %s\n  gate:    %s\n  example: `overtruss manual --out manual.html`, section #%s\n", p.Rule, p.Fix, resolution(p), p.ID)
	return 0
}

// reportField makes line breaks and significant outer whitespace visible in text reports.
func reportField(text string) string {
	if strings.TrimSpace(text) != text || strings.ContainsAny(text, "\r\n") {
		return strconv.Quote(text)
	}
	return text
}

func isPackageFilesControl(p *engine.Truss) bool {
	return p != nil && p.Control.Tool == engine.ToolScan && p.Control.Check == "package-files"
}

func findingsUnavailable(stderr io.Writer, id engine.Code, reason string) int {
	say(stderr, "overtruss: %s: findings unavailable: %s\n", id, reason)
	return exitCommandError
}

// resolution says what the gate does with a finding of the truss, by the
// truss's mode. What to change in the code is the truss's own fix.
func resolution(p *engine.Truss) string {
	switch p.Mode {
	case engine.ModeBlock:
		waiver := "there is no waiver"
		if p.WaiverRole != "" {
			waiver = "only the " + p.WaiverRole + " role may waive it"
		}
		return "Any finding fails the gate, and " + waiver + "."
	case engine.ModeRatchet:
		return "A finding outside the recorded baseline fails the gate. Recorded debt is allowed and may only shrink; debt taken on deliberately is re-recorded with `overtruss baseline " + string(p.ID) + "` in the same reviewed change."
	case engine.ModeReview:
		return "An unresolved blocking review verdict holds the gate; a gate verdict recorded at the head commit passes it."
	case engine.ModeObserve:
		return "Nothing fails yet: findings are counted as debt. `overtruss baseline " + string(p.ID) + "` records the current allowance and stops it growing."
	default:
		return "Unknown mode " + string(p.Mode) + "; validate the registry before interpreting this truss."
	}
}

func writeOutput(w io.Writer, data []byte) error {
	n, err := w.Write(data)
	if err != nil {
		return err
	}
	if n != len(data) {
		return io.ErrShortWrite
	}
	return nil
}

func outputFailure(stderr io.Writer, item string, err error) int {
	_, _ = fmt.Fprintf(stderr, "overtruss: write %s to stdout: %v\n", item, err)
	return exitCommandError
}

// findingsUnder preserves the worker's order and emits each matching row once.
func findingsUnder(findings []scan.Finding, under []resolvedPath) []scan.Finding {
	if len(under) == 0 {
		return findings
	}
	var selected []scan.Finding
	for _, finding := range findings {
		for _, operand := range under {
			if finding.Path == operand.Path || operand.IsDir && (operand.Path == "." || strings.HasPrefix(finding.Path, operand.Path+"/")) {
				selected = append(selected, finding)
				break
			}
		}
	}
	return selected
}
