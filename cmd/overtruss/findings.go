package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/jrepp/overtruss/go/scan"
	"github.com/jrepp/overtruss/internal/engine"
	"github.com/jrepp/overtruss/internal/reviewverdict"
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

// Coverage is measured per package. A file selects its own package, while
// a directory selects the represented packages in that subtree.
func coverageFindingsScope(under []resolvedPath, measured tally) ([]string, int, error) {
	if len(under) == 0 {
		return scan.FindingTexts(measured.lines), len(measured.coveragePackages), nil
	}
	selected := make(map[string]bool)
	for _, operand := range under {
		dir := operand.Path
		if !operand.IsDir {
			dir = path.Dir(operand.Path)
		}
		found := false
		for pkg := range measured.coverageDirs {
			if pkg == dir || (operand.IsDir && (dir == "." || strings.HasPrefix(pkg, dir+"/"))) {
				selected[pkg] = true
				found = true
			}
		}
		if !found {
			return nil, 0, fmt.Errorf("coverage profile contains no package data for %q", operand.Path)
		}
	}

	var lines []string
	for _, finding := range measured.lines {
		if selected[finding.Path] {
			lines = append(lines, finding.Text)
		}
	}
	return lines, len(selected), nil
}

func (b bindings) judgeAll(spec engine.WorkerSpec, tallies map[engine.Code]tally) []engine.TrussOutcome {
	outcomes := make([]engine.TrussOutcome, 0, len(spec.Trusses))
	for _, id := range spec.Trusses {
		outcomes = append(outcomes, b.judge(spec.Run, id, tallies[id]))
	}
	return outcomes
}

// judge preserves the raw tally for findings and baseline recording. Debt audits measure
// every occurrence. A declaration or waiver inventory measures only entries
// missing from its allowlist and reports the recorded occurrences separately.
func (b bindings) judge(run engine.RunKind, id engine.Code, t tally) engine.TrussOutcome {
	if t.unavailable != nil {
		return engine.TrussOutcome{TrussCode: id, Status: engine.StatusNotRun, Detail: t.unavailable.Error()}
	}
	if b.record != nil {
		b.record(id, t)
	}
	out := engine.TrussOutcome{TrussCode: id, Status: engine.StatusPass, Sites: sortedSites(t.sites), Detail: strings.Join(t.samples, "; "), CoverageScope: t.coverageScope}
	p := trussByID(b.reg, id)
	switch {
	case p.Mode == engine.ModeRatchet:
		base, err := b.allowlistBaseline(p)
		inventory := usesAllowlist(p)
		if run == engine.KindAudit {
			out.RatchetBaseline = base.Evidence(err)
		}
		if err != nil && (run != engine.KindAudit || inventory) {
			out.Status = engine.StatusNotRun
			if p.Control.Check == scan.CheckImportEdges {
				out.Detail = fmt.Sprintf("unreadable import-edge allowlist (truss/architecture.yml or baseline): %v", err)
			} else {
				out.Detail = fmt.Sprintf("no readable baseline at %s; record one with `overtruss baseline %s`", p.Baseline, id)
			}
			return out
		}
		if run == engine.KindAudit && !inventory {
			out.ExistingCount = t.total()
			break
		}
		out.NewCount, out.ExistingCount = base.Split(t.counts)
		if inventory {
			out.RecordedCount, out.ExistingCount = out.ExistingCount, 0
			out.Detail = ""
			out.Sites = inventoryGrowthSites(base, t.counts, p.Control.Check)
		}
		if grown := base.Grown(t.counts); len(grown) > 0 {
			out.Detail = "over the baseline: " + strings.Join(grown[:min(baselineExampleLimit, len(grown))], "; ")
		}
		if b.scope.Whole {
			if stale := base.Stale(t.counts); len(stale) > 0 {
				out.StaleCount = len(stale)
				out.Detail = strings.TrimPrefix(out.Detail+"; stale baseline rows: "+strings.Join(stale[:min(baselineExampleLimit, len(stale))], "; "), "; ")
			}
		}
	case run == engine.KindAudit:
		out.ExistingCount = t.total()
	default:
		out.NewCount = t.total()
	}
	if out.NewCount+out.ExistingCount > 0 {
		out.Status = engine.StatusViolation
	}
	return out
}

// allowlistBaseline returns the allowlist a ratchet is held against: the
// target's declared edges for import-edges when a target exists, else the
// truss's baseline file.
func (b bindings) allowlistBaseline(p *engine.Truss) (engine.Baseline, error) {
	if p.Control.Check == scan.CheckImportEdges {
		allowed, err := targetEdgeAllowlist(b.root)
		if err != nil && !errors.Is(err, errNoTarget) {
			return nil, err
		}
		if allowed != nil {
			return allowed, nil
		}
	}
	return readBaseline(b.root, p.Baseline)
}

// usesAllowlist identifies ratchets whose recorded rows declare permitted occurrences.
func usesAllowlist(p *engine.Truss) bool {
	return p.Mode == engine.ModeRatchet && p.Control.Tool == engine.ToolScan && (p.Control.Check == scan.CheckImportEdges || p.Control.Check == "suppressions")
}

// inventoryGrowthSites attributes each undeclared edge to its importer and
// each unrecorded suppression to the package containing its source file.
func inventoryGrowthSites(base engine.Baseline, counts map[string]int, check string) []engine.Site {
	sites := map[string]int{}
	for key, n := range counts {
		if over := n - base[key]; over > 0 {
			site, _, _ := strings.Cut(key, " -> ")
			if check == "suppressions" {
				if file, ok := scan.SuppressionSourceFile(key); ok {
					site = path.Dir(file)
				}
			}
			sites[site] += over
		}
	}
	return sortedSites(sites)
}

// runReview is the review worker: it decides review trusses from recorded
// verdicts at the exact head (RFC-015). Without verdicts it reports not_run,
// which the gate reads as needs_review — never as a pass.
func runReview(b bindings, spec engine.WorkerSpec) ([]engine.TrussOutcome, error) {
	status, detail := engine.StatusNotRun, "no review verdicts presented (--verdicts)"
	if b.review.VerdictsPath != "" {
		verdicts, err := readVerdicts(b.review.VerdictsPath)
		if err != nil {
			return nil, err
		}
		status, detail = reviewStatus(verdicts, b.review)
	}
	outcomes := make([]engine.TrussOutcome, 0, len(spec.Trusses))
	for _, id := range spec.Trusses {
		outcomes = append(outcomes, engine.TrussOutcome{TrussCode: id, Status: status, Detail: detail})
	}
	return outcomes, nil
}

func readVerdicts(file string) ([]reviewverdict.Verdict, error) {
	data, err := os.ReadFile(filepath.Clean(file))
	if err != nil {
		return nil, fmt.Errorf("review verdicts: %w", err)
	}
	var verdicts []reviewverdict.Verdict
	if err := json.Unmarshal(data, &verdicts); err != nil {
		return nil, fmt.Errorf("review verdicts %s: %w", file, err)
	}
	for i, v := range verdicts {
		if err := reviewverdict.Validate(v); err != nil {
			return nil, fmt.Errorf("review verdicts %s: record %d: %w", file, i, err)
		}
	}
	return verdicts, nil
}

// reviewStatus maps the RFC-015 merge block onto an outcome status.
func reviewStatus(verdicts []reviewverdict.Verdict, in reviewInputs) (engine.OutcomeStatus, string) {
	if reviewverdict.MergeUnlocked(verdicts, in.System, in.PR, in.Head) {
		return engine.StatusPass, fmt.Sprintf("gate verdict unlocks %s#%s at %.12s", in.System, in.PR, in.Head)
	}
	for _, v := range verdicts {
		if v.System == in.System && v.PR == in.PR && v.HeadSHA == in.Head {
			return engine.StatusViolation, fmt.Sprintf("recorded verdicts do not unlock %s#%s at %.12s", in.System, in.PR, in.Head)
		}
	}
	return engine.StatusNotRun, fmt.Sprintf("no verdict recorded for %s#%s at %.12s", in.System, in.PR, in.Head)
}
