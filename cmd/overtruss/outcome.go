package main

import (
	"errors"
	"fmt"
	"path"
	"strings"

	"github.com/jrepp/overtruss/go/scan"
	"github.com/jrepp/overtruss/internal/engine"
)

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
