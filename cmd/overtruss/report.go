package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/jrepp/overtruss/internal/engine"
)

// auditContext is what the audit report says about the run besides its
// result: what was audited, against which registry, and where the artifact
// went ("" when none was written).
type auditContext struct {
	root, registry, artifact string
	// rustHint points a non-Go root at the native checker; "" says nothing.
	rustHint string
}

// rustCheckerHint points a root that has a Cargo or Python manifest but no Go
// module at the native checker, when the audit left its Go trusses out for
// want of a Go module.
func rustCheckerHint(res *engine.Result, root string) string {
	noGoExcluded := false
	for _, e := range res.Excluded {
		if e.Reason == noGoModuleReason {
			noGoExcluded = true
			break
		}
	}
	if !noGoExcluded {
		return ""
	}
	if _, err := os.Stat(filepath.Join(root, cargoManifestFile)); err == nil {
		return "the root has a Cargo.toml and no Go module, so the Go trusses do not apply here; for a Cargo workspace, run `overtruss-rust audit` (see rust/README.md)"
	}
	if _, err := os.Stat(filepath.Join(root, "pyproject.toml")); err == nil {
		return "the root has a pyproject.toml and no Go module, so the Go trusses do not apply here; for a Python project, run `overtruss-python audit .` (see rust/python/README.md)"
	}
	return ""
}

// reportSites is how many packages a finding line names before it counts
// the rest; the artifact carries all of them.
const reportSites = 4
const coveragePackageLimit = 5
const coverageSummaryLimit = 480
const (
	modeRankBlock   = 0
	modeRankRatchet = 1
	modeRankReview  = 2
	modeRankObserve = 3
	modeRankUnknown = 4
)

// modeRank orders findings by how much the registry cares: rules that
// block first, then baseline debt, then observed debt.
func modeRank(m engine.Mode) int {
	switch m {
	case engine.ModeBlock:
		return modeRankBlock
	case engine.ModeRatchet:
		return modeRankRatchet
	case engine.ModeReview:
		return modeRankReview
	case engine.ModeObserve:
		return modeRankObserve
	default:
		return modeRankUnknown
	}
}

// writeAuditReport renders an audit for a reader: a header that binds the
// numbers to a tree and a registry, one block per truss with findings
// (most enforced first, then largest), and every truss that was clean, did
// not run or was excluded, by name. Nothing audited is left unmentioned.
func writeAuditReport(w io.Writer, reg *engine.Registry, res *engine.Result, ctx auditContext) {
	var findings, notRun []engine.TrussOutcome
	var coverageScopes []engine.TrussOutcome
	var clean []engine.Code
	for _, o := range res.Outcomes {
		if o.CoverageScope != nil {
			coverageScopes = append(coverageScopes, o)
		}
		switch {
		case o.Status == engine.StatusNotRun:
			notRun = append(notRun, o)
		case o.NewCount+o.ExistingCount > 0:
			findings = append(findings, o)
		default:
			clean = append(clean, o.TrussCode)
		}
	}
	sort.SliceStable(findings, func(i, j int) bool {
		ri, rj := modeRank(trussByID(reg, findings[i].TrussCode).Mode), modeRank(trussByID(reg, findings[j].TrussCode).Mode)
		if ri != rj {
			return ri < rj
		}
		return findings[i].NewCount+findings[i].ExistingCount > findings[j].NewCount+findings[j].ExistingCount
	})

	say(w, "truss audit: %s\n", reportField(ctx.root))
	say(w, "  commit    %s\n", commitLine(res.HeadCommit, res.TreeDirty))
	say(w, "  registry  %s, %d trusses, sha256 %.12s\n", reportField(ctx.registry), len(reg.Trusses), res.RegistryDigest)
	say(w, "  scope     %s\n", describeScope(res.Scope))
	say(w, "  result    %d audited%s: %d with findings, %d clean, %d not run; %d not available here\n",
		len(res.Outcomes), took(res), len(findings), len(clean), len(notRun), len(res.Excluded))

	codeWidth := len("TRUSS")
	for _, outcome := range findings {
		codeWidth = max(codeWidth, len(outcome.TrussCode))
	}
	if len(findings) > 0 {
		say(w, "\nFINDINGS (mode is how the registry enforces the rule)\n")
		say(w, "  %-26s  %-*s %-8s %s\n", "COUNT", codeWidth, "TRUSS", "MODE", "RULE")
	}
	for _, o := range findings {
		p := trussByID(reg, o.TrussCode)
		say(w, "  %-26s  %-*s %-8s %s\n", auditFindingCount(p, o), codeWidth, o.TrussCode, p.Mode, reportField(p.Title))
		where := topSites(o.Sites)
		if isPackageFilesControl(p) {
			where = topSitesNamed(o.Sites, "package", "packages")
		}
		if where != "" {
			say(w, "  %8s  where: %s\n", "", where)
		}
		if sample, _, _ := strings.Cut(o.Detail, "; "); sample != "" {
			say(w, "  %8s  e.g.:  %s\n", "", truncate(reportField(sample), auditSampleLimit))
		}
	}
	if len(clean) > 0 {
		say(w, "\nCLEAN (%d)\n  %s\n", len(clean), wrapIDs(clean, "  "))
	}
	for _, o := range res.Outcomes {
		if o.RecordedCount > 0 {
			say(w, "  %s: %d recorded in the allowlist\n", o.TrussCode, o.RecordedCount)
		}
		if base := o.RatchetBaseline; base != nil && base.Error != "" {
			say(w, "  %s baseline unavailable: %s\n", o.TrussCode, reportField(base.Error))
		}
	}
	if len(notRun) > 0 {
		say(w, "\nNOT RUN (%d): the inventory is incomplete\n", len(notRun))
		for _, group := range groupByDetail(notRun) {
			say(w, "  %s\n    %s\n", truncate(group.Detail, auditDetailLimit), wrapIDs(group.IDs, "    "))
		}
	}
	if len(res.Excluded) > 0 {
		say(w, "\nNOT AVAILABLE HERE (%d): left out of this audit, each for the reason given\n", len(res.Excluded))
		reasons := make([]engine.TrussOutcome, 0, len(res.Excluded))
		for _, e := range res.Excluded {
			reasons = append(reasons, engine.TrussOutcome{TrussCode: e.TrussCode, Detail: e.Reason})
		}
		for _, group := range groupByDetail(reasons) {
			say(w, "  %s\n    %s\n", group.Detail, wrapIDs(group.IDs, "    "))
		}
	}
	if len(coverageScopes) > 0 {
		say(w, "\nCOVERAGE PROFILE SCOPE\n")
		for _, o := range coverageScopes {
			say(w, "  %s (%s): %s\n", o.TrussCode, coverageOutcomeLabel(o), coverageScopeSummary(o.CoverageScope))
		}
	}
	say(w, "\n")
	if ctx.artifact != "" {
		say(w, "artifact: %s\n", reportField(ctx.artifact))
	}
	if ctx.rustHint != "" {
		say(w, "%s\n", ctx.rustHint)
	}
	say(w, "next: --json prints every package count as a %s artifact\n", engine.ResultSchema)
}

func coverageOutcomeLabel(o engine.TrussOutcome) string {
	switch {
	case o.Status == engine.StatusNotRun:
		return "not run"
	case o.NewCount+o.ExistingCount > 0:
		return "findings"
	default:
		return coverageScopeCleanState
	}
}

func coverageScopeSummary(scope *engine.CoverageScope) string {
	if scope == nil {
		return "scope unavailable"
	}
	state := "partial"
	if scope.Complete {
		state = "complete"
	}
	parts := []string{fmt.Sprintf("%s profile; %d package(s) represented", state, len(scope.Packages))}
	if len(scope.Targets) > 0 {
		parts = append(parts, "requested targets: "+boundedPackageNames(scope.Targets))
	}
	if len(scope.Missing) > 0 {
		parts = append(parts, fmt.Sprintf("missing active package(s) (%d): %s", len(scope.Missing), boundedPackageNames(scope.Missing)))
	}
	if len(scope.OutsideModule) > 0 {
		parts = append(parts, fmt.Sprintf("outside-module package(s) (%d): %s", len(scope.OutsideModule), boundedPackageNames(scope.OutsideModule)))
	}
	if len(scope.Packages) > 0 {
		parts = append(parts, "packages: "+boundedPackageNames(scope.Packages))
	}
	if scope.Detail != "" {
		parts = append(parts, "detail: "+truncate(reportField(scope.Detail), coverageDetailLimit))
	}
	return truncate(strings.Join(parts, "; "), coverageSummaryLimit)
}

func boundedPackageNames(packages []string) string {
	names := append([]string(nil), packages...)
	sort.Strings(names)
	shown := make([]string, 0, min(len(names), coveragePackageLimit)+1)
	for _, name := range names[:min(len(names), coveragePackageLimit)] {
		shown = append(shown, truncate(reportField(name), packageNameLimit))
	}
	if remaining := len(names) - coveragePackageLimit; remaining > 0 {
		shown = append(shown, fmt.Sprintf("+%d more", remaining))
	}
	return strings.Join(shown, ", ")
}

// auditFindingCount labels package-files counts with their control units:
// production Go files in oversized package directories, not violations.
func auditFindingCount(p *engine.Truss, o engine.TrussOutcome) string {
	count := o.NewCount + o.ExistingCount
	if isPackageFilesControl(p) {
		return fmt.Sprintf("%d files / %d packages", count, len(o.Sites))
	}
	return strconv.Itoa(count)
}

func commitLine(head string, dirty bool) string {
	if head == "" {
		return "unknown"
	}
	if dirty {
		return fmt.Sprintf("%.12s plus uncommitted changes", head)
	}
	return fmt.Sprintf("%.12s", head)
}

func took(res *engine.Result) string {
	if res.Metrics == nil {
		return ""
	}
	return fmt.Sprintf(" in %.1f s", float64(res.Metrics.TotalMS)/millisecondsPerSecond)
}

// topSites names the packages holding the most findings.
func topSites(sites []engine.Site) string {
	return topSitesNamed(sites, "site", "sites")
}

func topSitesNamed(sites []engine.Site, singular, pluralNoun string) string {
	if len(sites) == 0 {
		return ""
	}
	ordered := append([]engine.Site(nil), sites...)
	sort.SliceStable(ordered, func(i, j int) bool { return ordered[i].Count > ordered[j].Count })
	parts := make([]string, 0, reportSites+1)
	for i, site := range ordered {
		if i == reportSites {
			more := len(ordered) - reportSites
			parts = append(parts, fmt.Sprintf("+%d other %s", more, plural(more, singular, pluralNoun)))
			break
		}
		parts = append(parts, fmt.Sprintf("%s %d", reportField(site.Label), site.Count))
	}
	return strings.Join(parts, ", ")
}

func plural(n int, singular, plural string) string {
	if n == 1 {
		return singular
	}
	return plural
}

func joinCodes(codes []engine.Code, separator string) string {
	labels := make([]string, len(codes))
	for i, code := range codes {
		labels[i] = string(code)
	}
	return strings.Join(labels, separator)
}

// wrapIDs keeps whole truss codes together within an 80-column report.
func wrapIDs(ids []engine.Code, indent string) string {
	var out strings.Builder
	width := len(indent)
	for i, id := range ids {
		if i > 0 {
			if width+1+len(id) > reportLineWidth {
				out.WriteString("\n" + indent)
				width = len(indent)
			} else {
				out.WriteByte(' ')
				width++
			}
		}
		out.WriteString(string(id))
		width += len(id)
	}
	return out.String()
}

// detailGroup is the trusses that did not run for one stated reason.
type detailGroup struct {
	Detail string
	IDs    []engine.Code
}

// groupByDetail gathers outcomes that share a reason, in first-seen order:
// one failed worker is one cause, however many trusses it carried.
func groupByDetail(outcomes []engine.TrussOutcome) []detailGroup {
	var groups []detailGroup
	at := map[string]int{}
	for _, o := range outcomes {
		detail := strings.Join(strings.Fields(o.Detail), " ")
		i, seen := at[detail]
		if !seen {
			i = len(groups)
			at[detail] = i
			groups = append(groups, detailGroup{Detail: detail})
		}
		groups[i].IDs = append(groups[i].IDs, o.TrussCode)
	}
	return groups
}

// Keep each input intact: audits can use different registries, scopes and commits.
type auditInput struct {
	Source string          `json:"source"`
	Audit  json.RawMessage `json:"audit"`
	result engine.Result
}

func loadAuditInput(path string) (auditInput, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return auditInput{}, err
	}
	in := auditInput{Source: path, Audit: data}
	if err := json.Unmarshal(data, &in.result); err != nil {
		return in, err
	}
	result := in.result
	if result.Schema != engine.ResultSchema || result.Kind != engine.KindAudit {
		return in, errors.New("expected a truss-result/v1 audit")
	}
	if result.Producer.Tool == "" || !result.Point.Valid() || result.Outcomes == nil {
		return in, errors.New("missing producer, point or outcomes")
	}
	for _, o := range result.Outcomes {
		if !o.Status.Valid() || o.TrussCode == "" || o.ExistingCount < 0 || o.NewCount < 0 {
			return in, fmt.Errorf("invalid outcome for %q", o.TrussCode)
		}
	}
	return in, nil
}

func combinedReportCmd(stdout, stderr io.Writer, args []string) int {
	flags := flag.NewFlagSet("report", flag.ContinueOnError)
	flags.SetOutput(stderr)
	asJSON := flags.Bool("json", false, "emit the combined report with all original audit evidence")
	if err := flags.Parse(args); err != nil {
		return exitCommandError
	}
	if flags.NArg() == 0 {
		say(stderr, "usage: overtruss report [--json] AUDIT.json ...\n")
		return exitCommandError
	}
	var inputs []auditInput
	exit := 0
	for _, path := range flags.Args() {
		input, err := loadAuditInput(path)
		if err != nil {
			say(stderr, "overtruss: %s: %v\n", path, err)
			return exitCommandError
		}
		inputs = append(inputs, input)
		if auditExit(&input.result) != 0 || len(input.result.Outcomes) == 0 {
			exit = 1
		}
	}
	if *asJSON {
		return emitCombinedReport(stdout, true, inputs, exit)
	}
	return emitCombinedReport(stdout, false, inputs, exit)
}

func emitCombinedReport(stdout io.Writer, asJSON bool, inputs []auditInput, exit int) int {
	if asJSON {
		report := struct {
			Schema string       `json:"schema"`
			Inputs []auditInput `json:"inputs"`
		}{"overtruss/audit-report/v1", inputs}
		if err := emitJSON(stdout, "", report); err != nil {
			return fail(err)
		}
		return exit
	}
	out := bufio.NewWriter(stdout)
	say(out, "OverTruss audit report · %d inputs\n", len(inputs))
	for _, in := range inputs {
		say(out, "\n%s · %s\n", reportField(in.Source), reportField(in.result.Producer.Tool))
		for _, o := range in.result.Outcomes {
			say(out, "  %s  %s  (%d findings)\n", reportField(string(o.TrussCode)), o.Status, o.ExistingCount+o.NewCount)
			if o.Detail != "" {
				say(out, "    %s\n", reportField(o.Detail))
			}
			for _, site := range o.Sites {
				say(out, "    %s  (%d)\n", reportField(site.Label), site.Count)
			}
		}
		for _, item := range in.result.Excluded {
			say(out, "  %s  excluded: %s\n", reportField(string(item.TrussCode)), reportField(item.Reason))
		}
	}
	if err := out.Flush(); err != nil {
		return fail(err)
	}
	return exit
}
