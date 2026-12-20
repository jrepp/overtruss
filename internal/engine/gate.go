package engine

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

// Decision is what the gate concluded.
type Decision string

// The gate decisions, in precedence order. hold dominates; needs_review
// surfaces only when nothing holds; observe and not_evaluated never block.
const (
	DecisionPass         Decision = "pass"
	DecisionHold         Decision = "hold"
	DecisionObserve      Decision = "observe"
	DecisionNeedsReview  Decision = "needs_review"
	DecisionNotEvaluated Decision = "not_evaluated"
	DecisionUnregistered Decision = "unregistered"
)

// TrussDecision is the per-truss gate outcome.
type TrussDecision struct {
	TrussCode Code     `json:"truss_code"`
	Mode      Mode     `json:"mode"`
	Decision  Decision `json:"decision"`
	Detail    string   `json:"detail,omitempty"`
}

// Verdict is the gate's answer for one result artifact: the overall decision,
// the per-truss decisions, and the evidence requirements the run produced —
// satisfied requirements map to attached evidence, holds map to missing or
// failing requirements.
type Verdict struct {
	Decision     Decision        `json:"decision"`
	Reason       string          `json:"reason,omitempty"`
	Trusses      []TrussDecision `json:"trusses"`
	Requirements []Requirement   `json:"requirements"`
}

// Evaluate is the gate: one pure function over a validated registry and a
// result artifact. It is the same function at every enforcement point; only
// the authority of its verdict differs (hook advisory, CI authoritative).
//
// Semantics per mode, where the truss is live (enforced at the result's
// point, or any mechanical truss in an audit result):
//
//	block   status pass → pass; violation or not_run → hold; absent → hold.
//	ratchet status pass or violation with NewCount == 0 → pass (debt noted);
//	        violation with NewCount > 0 → hold; not_run or absent → hold.
//	observe recorded as observe, never blocking; a not_run observe outcome
//	        in an audit is a hold, because the inventory is incomplete.
//	review  at the review point: pass (verdicts unlock the head) → pass;
//	        violation (blocking verdicts stand) → hold; not_run or absent →
//	        needs_review. Never a pass without recorded verdicts.
//
// A result produced under a different registry, or citing a truss the
// registry does not know, is a hold: results must cite governed trusses.
// A missing live outcome holds enforcement or leaves a review outstanding.
func Evaluate(reg *Registry, res *Result) Verdict {
	verdict := Verdict{Decision: DecisionPass, Trusses: []TrussDecision{}, Requirements: []Requirement{}}
	seen, err := validateGateInput(reg, res)
	if err != nil {
		verdict.Decision, verdict.Reason = DecisionHold, err.Error()
		return verdict
	}
	audit := res.Kind == KindAudit
	byID := reg.index()
	holds, reviews := 0, 0
	for _, out := range res.Outcomes {
		p, ok := byID[out.TrussCode]
		if !ok {
			verdict.Trusses = append(verdict.Trusses, TrussDecision{
				TrussCode: out.TrussCode, Decision: DecisionUnregistered,
				Detail: "result cites a truss the registry does not define"})
			holds++
			continue
		}
		pd := TrussDecision{TrussCode: p.ID, Mode: p.Mode}
		switch p.Mode {
		case ModeBlock, ModeRatchet:
			if !audit && !p.EnforcedAt(res.Point) {
				pd.Decision = DecisionNotEvaluated
				break
			}
			pd.Decision, pd.Detail = evaluateBlocking(p, out)
			if !audit && p.Control.Tool == ToolCoverage && pd.Decision == DecisionPass && !coverageSupportsScope(out.CoverageScope, res.Scope) {
				pd.Decision = DecisionHold
				pd.Detail = coverageHoldDetail(out.CoverageScope)
			}
			verdict.Requirements = append(verdict.Requirements, p.requirement())
		case ModeObserve:
			pd.Decision, pd.Detail = DecisionObserve, observeDetail(out)
			if out.Status == StatusNotRun {
				pd.Decision, pd.Detail = DecisionHold, notRunDetail("observe check did not run; the inventory is incomplete", out.Detail)
			}
		case ModeReview:
			pd.Decision, pd.Detail = evaluateReview(out)
			verdict.Requirements = append(verdict.Requirements, p.requirement())
		}
		switch pd.Decision {
		case DecisionHold, DecisionUnregistered:
			holds++
		case DecisionNeedsReview:
			reviews++
		case DecisionPass, DecisionObserve, DecisionNotEvaluated:
		}
		verdict.Trusses = append(verdict.Trusses, pd)
	}
	for i := range reg.Trusses {
		p := &reg.Trusses[i]
		if seen[p.ID] || audit || !p.EnforcedAt(res.Point) {
			continue
		}
		pd := TrussDecision{TrussCode: p.ID, Mode: p.Mode, Decision: DecisionHold,
			Detail: "truss is enforced at this point but produced no outcome"}
		if p.Mode == ModeReview {
			pd.Decision, pd.Detail = DecisionNeedsReview, "no review verdicts were presented for this head"
			reviews++
		} else {
			holds++
		}
		verdict.Trusses = append(verdict.Trusses, pd)
		verdict.Requirements = append(verdict.Requirements, p.requirement())
	}
	switch {
	case holds > 0:
		verdict.Decision = DecisionHold
		verdict.Reason = "one or more enforced trusses hold"
	case reviews > 0:
		verdict.Decision = DecisionNeedsReview
		verdict.Reason = "review trusses await recorded verdicts"
	default:
		verdict.Decision = DecisionPass
	}
	return verdict
}

// validateGateInput checks the artifact before it can satisfy any requirements
// and indexes the reported trusses for the missing-evidence check.
func validateGateInput(reg *Registry, res *Result) (map[Code]bool, error) {
	if res == nil || res.Schema != ResultSchema {
		return nil, fmt.Errorf("result artifact is not %s", ResultSchema)
	}
	if res.RegistryDigest != "" && reg.Digest != "" && res.RegistryDigest != reg.Digest {
		return nil, errors.New("result was produced under a different registry; re-run the check")
	}
	if err := validateRunMetadata(res.Point, res.Kind); err != nil {
		return nil, err
	}
	audit := res.Kind == KindAudit
	if !audit && len(res.Excluded) > 0 {
		return nil, errors.New("enforcement result cannot contain excluded trusses")
	}
	seen := make(map[Code]bool, len(res.Outcomes))
	for _, out := range res.Outcomes {
		if !audit && seen[out.TrussCode] {
			return nil, fmt.Errorf("enforcement result reports truss %s more than once", out.TrussCode)
		}
		seen[out.TrussCode] = true
	}
	return seen, nil
}

func completeCoverageEvidence(scope *CoverageScope) bool {
	return scope != nil && scope.Complete && len(scope.Missing) == 0 && len(scope.OutsideModule) == 0 && scope.Detail == ""
}

func coverageHoldDetail(profile *CoverageScope) string {
	if profile != nil && len(profile.Missing) > 0 {
		return fmt.Sprintf("coverage profile scope is missing %s; collect coverage for the requested packages", profile.Missing[0])
	}
	if profile != nil && profile.Detail != "" {
		return profile.Detail
	}
	return "coverage profile scope is incomplete or unverified; collect coverage for the requested packages and rerun"
}

// Scoped verdicts require evidence bound to the requested package patterns.
func coverageSupportsScope(profile *CoverageScope, requested Scope) bool {
	if !completeCoverageEvidence(profile) {
		return false
	}
	if requested.Whole {
		return len(profile.Targets) == 0
	}
	return len(requested.Packages) > 0 && slices.Equal(profile.Targets, requested.Packages)
}

func evaluateReview(out TrussOutcome) (Decision, string) {
	switch out.Status {
	case StatusPass:
		return DecisionPass, "a gate verdict at this head unlocks the merge"
	case StatusViolation:
		return DecisionHold, "blocking review verdicts stand at this head"
	case StatusNotRun:
		return DecisionNeedsReview, "merge block is decided by review verdicts at the head; none were presented"
	default:
		return DecisionHold, "unknown review status"
	}
}

func evaluateBlocking(p *Truss, out TrussOutcome) (Decision, string) {
	if out.NewCount < 0 || out.ExistingCount < 0 {
		return DecisionHold, "result contains a negative finding count"
	}
	switch out.Status {
	case StatusPass:
		if out.NewCount > 0 || (out.ExistingCount > 0 && p.Mode == ModeBlock) {
			return DecisionHold, "reported pass conflicts with the finding counts"
		}
		if p.Mode == ModeRatchet && out.ExistingCount > 0 {
			return DecisionPass, fmt.Sprintf("clean change; ratchet debt %d remaining", out.ExistingCount)
		}
		return DecisionPass, ""
	case StatusViolation:
		if p.Mode == ModeRatchet {
			if out.NewCount > 0 {
				return DecisionHold, fmt.Sprintf("%d new violations; baseline may not grow", out.NewCount)
			}
			if out.ExistingCount == 0 {
				return DecisionHold, "reported ratchet violation has no finding count"
			}
			return DecisionPass, "no new violations; existing debt may only shrink"
		}
		return DecisionHold, "violations at a block-mode point"
	case StatusNotRun:
		return DecisionHold, notRunDetail("check did not run; enforced points fail closed", out.Detail)
	default:
		return DecisionHold, "unknown status"
	}
}

func notRunDetail(prefix, reason string) string {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return prefix
	}
	return prefix + ": " + reason
}

func observeDetail(out TrussOutcome) string {
	if out.Status == StatusViolation {
		return fmt.Sprintf("observed %d new / %d existing", out.NewCount, out.ExistingCount)
	}
	return "clean"
}

func (p *Truss) requirement() Requirement {
	return Requirement{RequirementID: p.ID, Kind: p.KindOrDefault()}
}

func (r *Registry) index() map[Code]*Truss {
	byID := make(map[Code]*Truss, len(r.Trusses))
	for i := range r.Trusses {
		byID[r.Trusses[i].ID] = &r.Trusses[i]
	}
	return byID
}
