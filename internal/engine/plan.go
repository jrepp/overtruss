package engine

import (
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
)

// Plan is a remediation plan derived from an audit result: ordered groups of
// proposed tasks, each with its own completion outcome, evidence bindings,
// and ordering constraints. Callers decide how to turn the plan into tasks.
type Plan struct {
	Complete        bool               `json:"complete"`
	Problems        []string           `json:"problems,omitempty"`
	RegistryDigest  string             `json:"registry_digest,omitempty"`
	RegistryBound   bool               `json:"registry_bound"`
	SourceCommit    string             `json:"source_commit,omitempty"`
	SourceTreeDirty bool               `json:"source_tree_dirty,omitempty"`
	EmptyRatchets   []EmptyRatchet     `json:"empty_ratchets,omitempty"`
	SourcePoint     Point              `json:"source_point"`
	SourceScope     Scope              `json:"source_scope"`
	Excluded        []Exclusion        `json:"excluded,omitempty"`
	Groups          []RemediationGroup `json:"groups"`
}

// EmptyRatchet identifies a whole-module clean truss with an empty recorded
// baseline. PromoteWhen is the owner's registry criterion, kept verbatim.
type EmptyRatchet struct {
	TrussCode   Code   `json:"truss_code"`
	PromoteWhen string `json:"promote_when"`
}

// RemediationGroup is one proposed task: the debt of one truss, sliced into
// bounded work items.
type RemediationGroup struct {
	Key           string             `json:"key"`
	TrussCode     Code               `json:"truss_code"`
	Phase         Phase              `json:"phase"`
	Title         string             `json:"title"`
	Outcome       string             `json:"outcome"`
	After         []string           `json:"after,omitempty"`
	Evidence      []Requirement      `json:"evidence"`
	Slices        []RemediationSlice `json:"slices,omitempty"`
	DebtCount     int                `json:"debt_count"`
	CoverageScope *CoverageScope     `json:"coverage_scope,omitempty"`
}

// RemediationSlice is a bounded cluster of violations inside one group —
// the unit an agent can finish and evidence in one pass.
type RemediationSlice struct {
	Label string   `json:"label"`
	Count int      `json:"count"`
	Files []string `json:"files,omitempty"`
}

// Phase identifies a step in the remediation plan.
type Phase string

// Phases, in execution order. Promote turns an observe truss that audits
// clean into a blocking one — the cheapest win, so it goes first. Baseline
// recording captures debt before it is burned; mechanical clears debt in a
// block truss; deep runs the expensive analyses; review collects judgment findings.
const (
	PhasePromote Phase = "promote"
	// PhaseFreeze remains the serialized plan key for the record-baseline step.
	PhaseFreeze     Phase = "freeze"
	PhaseBurn       Phase = "burn"
	PhaseMechanical Phase = "mechanical"
	PhaseDeep       Phase = "deep"
	PhaseReview     Phase = "review"
)

// PlanRemediation turns an audit result into an ordered remediation plan.
// Only an audit result plans: an enforce result counts new violations in a
// change, not standing debt. Groups are per truss: promote, then record a
// baseline so debt can no longer grow, burn, mechanical, deep,
// review. Within a phase,
// groups sort by truss code, so the plan is stable across runs. An audit
// outcome citing an unregistered truss is an error, not a hold: plans are
// computed, not enforced.
func PlanRemediation(reg *Registry, res *Result) (*Plan, []error) {
	if err := validatePlanInput(reg, res); err != nil {
		return nil, []error{err}
	}
	byID := reg.index()
	seen, duplicates := outcomeIDs(res.Outcomes)
	excluded, errs := checkExclusions(reg, res.Excluded)
	plan := &Plan{RegistryDigest: res.RegistryDigest, RegistryBound: res.RegistryDigest != "" && reg.Digest != "",
		SourceCommit: res.HeadCommit, SourceTreeDirty: res.TreeDirty, SourcePoint: res.Point, SourceScope: res.Scope, Excluded: append([]Exclusion(nil), res.Excluded...), Groups: []RemediationGroup{}}
	for _, out := range res.Outcomes {
		if duplicates[out.TrussCode] {
			continue
		}
		if excluded[out.TrussCode] {
			errs = append(errs, fmt.Errorf("overtruss: audit both excluded and reported %s", out.TrussCode))
			continue
		}
		groups, err := planOutcome(byID, out, res.Scope)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if err := plan.recordRatchetBaseline(byID[out.TrussCode], out); err != nil {
			errs = append(errs, err)
		}
		plan.Groups = append(plan.Groups, groups...)
	}
	errs = append(errs, duplicateOutcomeErrors(duplicates)...)
	errs = append(errs, missingOutcomeErrors(reg.Trusses, seen, excluded)...)
	sort.Slice(plan.EmptyRatchets, func(i, j int) bool { return plan.EmptyRatchets[i].TrussCode < plan.EmptyRatchets[j].TrussCode })
	phaseOrder := []Phase{PhasePromote, PhaseFreeze, PhaseBurn, PhaseMechanical, PhaseDeep, PhaseReview}
	sort.SliceStable(plan.Groups, func(i, j int) bool {
		if left, right := plan.Groups[i].Phase, plan.Groups[j].Phase; left != right {
			return slices.Index(phaseOrder, left) < slices.Index(phaseOrder, right)
		}
		return plan.Groups[i].TrussCode < plan.Groups[j].TrussCode
	})
	plan.Complete = len(errs) == 0
	for _, err := range errs {
		plan.Problems = append(plan.Problems, err.Error())
	}
	return plan, errs
}

// recordRatchetBaseline preserves measured debt groups even when a baseline
// cannot be inspected. A legacy audit supplies no evidence of an empty baseline.
func (plan *Plan) recordRatchetBaseline(p *Truss, out TrussOutcome) error {
	base := out.RatchetBaseline
	if p.Mode != ModeRatchet || base == nil {
		return nil
	}
	if base.Error != "" {
		return fmt.Errorf("overtruss: audit could not read baseline for %s: %s", p.ID, base.Error)
	}
	if base.Entries == nil || *base.Entries < 0 {
		return fmt.Errorf("overtruss: audit has invalid baseline entry count for %s", p.ID)
	}
	if *base.Entries != 0 || out.Status != StatusPass || !plan.SourceScope.Whole || !plan.RegistryBound {
		return nil
	}
	if p.Control.Tool == ToolCoverage && !coverageSupportsScope(out.CoverageScope, plan.SourceScope) {
		return nil
	}
	plan.EmptyRatchets = append(plan.EmptyRatchets, EmptyRatchet{TrussCode: p.ID, PromoteWhen: p.PromoteWhen})
	return nil
}

func validatePlanInput(reg *Registry, res *Result) error {
	if err := reg.ValidateErr(); err != nil {
		return fmt.Errorf("overtruss: registry invalid: %w", err)
	}
	if res == nil || res.Schema != ResultSchema {
		return fmt.Errorf("overtruss: result artifact is not %s", ResultSchema)
	}
	if res.Kind != KindAudit {
		return fmt.Errorf("overtruss: plan needs an audit result, got kind %q; run an audit first", res.Kind)
	}
	if res.RegistryDigest != "" && reg.Digest != "" && res.RegistryDigest != reg.Digest {
		return errors.New("overtruss: audit was produced under a different registry; re-run the audit")
	}
	return nil
}

func outcomeIDs(outcomes []TrussOutcome) (map[Code]bool, map[Code]bool) {
	seen, duplicates := make(map[Code]bool, len(outcomes)), make(map[Code]bool)
	for _, out := range outcomes {
		if seen[out.TrussCode] {
			duplicates[out.TrussCode] = true
		}
		seen[out.TrussCode] = true
	}
	return seen, duplicates
}

func duplicateOutcomeErrors(duplicates map[Code]bool) []error {
	ids := make([]Code, 0, len(duplicates))
	for id := range duplicates {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	errs := make([]error, 0, len(ids))
	for _, id := range ids {
		errs = append(errs, fmt.Errorf("overtruss: audit reported %s more than once", id))
	}
	return errs
}

func missingOutcomeErrors(trusses []Truss, seen, excluded map[Code]bool) []error {
	var errs []error
	for i := range trusses {
		p := &trusses[i]
		if p.Mechanical() && !seen[p.ID] && !excluded[p.ID] {
			errs = append(errs, fmt.Errorf("overtruss: audit did not report %s; its debt is unknown", p.ID))
		}
	}
	return errs
}

func planOutcome(byID map[Code]*Truss, out TrussOutcome, scope Scope) ([]RemediationGroup, error) {
	p, ok := byID[out.TrussCode]
	if !ok {
		return nil, fmt.Errorf("overtruss: audit cites unregistered truss %s", out.TrussCode)
	}
	if !out.Status.Valid() {
		return nil, fmt.Errorf("overtruss: audit reported invalid status %q for %s", out.Status, out.TrussCode)
	}
	if out.Status == StatusNotRun {
		reason := strings.TrimSpace(out.Detail)
		if reason != "" {
			return nil, fmt.Errorf("overtruss: audit did not run %s; its debt is unknown: %s", out.TrussCode, reason)
		}
		return nil, fmt.Errorf("overtruss: audit did not run %s; its debt is unknown", out.TrussCode)
	}
	if out.NewCount < 0 || out.ExistingCount < 0 ||
		(out.Status == StatusPass && out.NewCount+out.ExistingCount != 0) ||
		(out.Status == StatusViolation && out.NewCount+out.ExistingCount == 0) {
		return nil, fmt.Errorf("overtruss: audit outcome for %s has inconsistent status and counts", out.TrussCode)
	}
	if out.CoverageScope != nil && out.CoverageScope.Complete &&
		!completeCoverageEvidence(out.CoverageScope) {
		return nil, fmt.Errorf("overtruss: coverage scope for %s is marked complete but contains missing-package evidence", out.TrussCode)
	}
	wholeScope := scope.Whole
	if p.Control.Tool == ToolCoverage {
		wholeScope = wholeScope && coverageSupportsScope(out.CoverageScope, scope)
	}
	if out.NewCount+out.ExistingCount == 0 {
		if p.Mode != ModeObserve {
			return nil, nil
		}
		if !wholeScope {
			return nil, incompleteScopeError(p, out, scope, "clean")
		}
		return []RemediationGroup{promoteGroup(p, out.CoverageScope)}, nil
	}
	if p.Mode == ModeObserve && !wholeScope && ratchetable(p) {
		return nil, incompleteScopeError(p, out, scope, "baseline")
	}
	if p.Control.Tool == ToolCoverage {
		out.CoverageScope = coverageScopeForPlan(out)
	}
	return buildGroups(p, out), nil
}

func coverageScopeForPlan(out TrussOutcome) *CoverageScope {
	if out.CoverageScope != nil {
		copy := *out.CoverageScope
		return &copy
	}
	packages := make([]string, 0, len(out.Sites))
	for _, site := range out.Sites {
		packages = append(packages, site.Label)
	}
	sort.Strings(packages)
	return &CoverageScope{Packages: packages, Detail: "legacy outcome has no profile-scope evidence"}
}

func incompleteScopeError(p *Truss, out TrussOutcome, runScope Scope, action string) error {
	if !runScope.Whole {
		if action == "baseline" {
			return fmt.Errorf("overtruss: scoped audit cannot record a repository-wide baseline for %s; baseline and burn were not planned", p.ID)
		}
		return fmt.Errorf("overtruss: scoped audit cannot establish that %s is clean repository-wide; promotion was not planned", p.ID)
	}
	if p.Control.Tool == ToolCoverage {
		if out.CoverageScope == nil {
			return fmt.Errorf("overtruss: coverage outcome for %s has no profile-scope evidence; repository-wide %s was not planned", p.ID, action)
		}
		detail := out.CoverageScope.Detail
		if len(out.CoverageScope.Missing) > 0 {
			detail = "missing active packages: " + strings.Join(out.CoverageScope.Missing, ", ")
		} else if len(out.CoverageScope.OutsideModule) > 0 {
			detail = "profile includes packages outside the module: " + strings.Join(out.CoverageScope.OutsideModule, ", ")
		}
		if detail == "" {
			detail = "the profile does not represent the whole module"
		}
		return fmt.Errorf("overtruss: coverage profile for %s is incomplete (%s); repository-wide %s was not planned", p.ID, detail, action)
	}
	return fmt.Errorf("overtruss: scoped audit cannot establish that %s is clean repository-wide; %s was not planned", p.ID, action)
}

func ratchetable(p *Truss) bool {
	return p.Control.Tool == ToolScan || p.Control.Tool == ToolGolangciLint || p.Control.Tool == ToolGoAnalysis || p.Control.Tool == ToolCoverage || p.Control.Tool == ToolCommand || p.Control.Tool == ToolProducer
}

// promoteGroup proposes the registry diff for an observe truss whose audit
// is clean: nothing to burn, so it can block now.
func promoteGroup(p *Truss, coverageScope *CoverageScope) RemediationGroup {
	return RemediationGroup{
		Key: string(PhasePromote) + "-" + string(p.ID), TrussCode: p.ID, Phase: PhasePromote,
		Title:    "Promote to block: " + p.Title,
		Outcome:  fmt.Sprintf("the registry lists %s in block mode and its control is enforced at ci", p.ID),
		Evidence: []Requirement{p.requirement()}, CoverageScope: coverageScope,
	}
}

// buildGroups expands one audit outcome with debt into its remediation
// groups. An observe truss records its baseline first, and the burn group
// depends on that baseline because its debt can only shrink against it.
func buildGroups(p *Truss, out TrussOutcome) []RemediationGroup {
	id := p.ID
	debt := out.ExistingCount + out.NewCount
	cleanOutcome := fmt.Sprintf("a truss-result audit shows %s with new_count == 0 and existing_count == 0", id)
	ev := []Requirement{p.requirement()}
	slices := make([]RemediationSlice, 0, len(out.Sites))
	for _, s := range out.Sites {
		slices = append(slices, RemediationSlice(s))
	}
	group := func(phase Phase, title, outcome string, after ...string) RemediationGroup {
		return RemediationGroup{Key: string(phase) + "-" + string(id), TrussCode: id, Phase: phase, Title: title + p.Title,
			Outcome: outcome, After: after, Evidence: ev, Slices: slices, DebtCount: debt, CoverageScope: out.CoverageScope}
	}
	switch {
	case p.Mode == ModeObserve && ratchetable(p):
		baselineGroup := group(PhaseFreeze, "Record baseline: ",
			fmt.Sprintf("a shrink-only baseline for %s is checked in and the registry lists it in ratchet mode", id))
		return []RemediationGroup{baselineGroup, group(PhaseBurn, "Burn down: ", cleanOutcome, baselineGroup.Key)}
	case p.Mode == ModeRatchet:
		return []RemediationGroup{group(PhaseBurn, "Burn down: ", cleanOutcome)}
	case p.Control.Tool == ToolReviewGate:
		return []RemediationGroup{group(PhaseReview, "Review sweep: ",
			"recorded review verdicts at the head show no unresolved findings for "+string(id))}
	case p.Control.Tool == ToolCodeQL:
		return []RemediationGroup{group(PhaseDeep, "Deep remediation: ", cleanOutcome)}
	default:
		return []RemediationGroup{group(PhaseMechanical, "Clear violations: ", cleanOutcome)}
	}
}
