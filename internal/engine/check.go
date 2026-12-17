package engine

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

// RunKind is the intent of a run. An enforce run gates a change at one
// point. An audit run inventories existing debt for every mechanically
// decidable truss, whatever its mode or points.
type RunKind string

// The run kinds.
const (
	KindEnforce RunKind = "enforce"
	KindAudit   RunKind = "audit"
)

// validateRunMetadata accepts an omitted kind for legacy enforcement results.
func validateRunMetadata(point Point, kind RunKind) error {
	if !point.Valid() {
		return fmt.Errorf("unknown enforcement point %q", point)
	}
	switch kind {
	case "", KindEnforce, KindAudit:
		return nil
	default:
		return fmt.Errorf("unknown run kind %q", kind)
	}
}

// WorkerKind names the executable granularity of a check worker. One worker
// process serves every truss assigned to it, so the package graph is loaded
// once per worker instead of once per truss.
type WorkerKind string

// The check workers.
const (
	WorkerGolangci WorkerKind = "golangci-lint" // one load, all lint trusses
	WorkerAnalysis WorkerKind = "go-analysis"   // one type-check, all typed checks
	WorkerScan     WorkerKind = "scan"          // one parse per file, all counters
	WorkerQuery    WorkerKind = "codeql"        // deep queries (planned)
	WorkerReview   WorkerKind = "review-gate"   // recorded verdicts at the head
	WorkerCoverage WorkerKind = "coverage"      // one coverage profile, all targets
	WorkerCommand  WorkerKind = "command"       // repository-owned command controls
	WorkerProducer WorkerKind = "producer"      // sibling language producer CLIs
)

// workerForTool maps a registry control tool to its check worker.
func workerForTool(t Tool) (WorkerKind, bool) {
	switch t {
	case ToolGolangciLint:
		return WorkerGolangci, true
	case ToolScan:
		return WorkerScan, true
	case ToolGoAnalysis:
		return WorkerAnalysis, true
	case ToolCodeQL:
		return WorkerQuery, true
	case ToolReviewGate:
		return WorkerReview, true
	case ToolCoverage:
		return WorkerCoverage, true
	case ToolCommand:
		return WorkerCommand, true
	case ToolProducer:
		return WorkerProducer, true
	}
	return "", false
}

// WorkerSpec assigns a set of trusses to one worker process. A truss is
// owned by exactly one worker per run.
type WorkerSpec struct {
	Kind    WorkerKind
	Run     RunKind
	Trusses []Code // truss codes in registry order
}

// ErrNothingLive reports an enforce run at a point where no truss is live.
// It is an error, not a pass: a gate that checked nothing decided nothing.
var ErrNothingLive = errors.New("no truss is live at this point")

// BuildCheckPlan selects the trusses a run covers and assigns each to its
// worker. An enforce run covers the trusses enforced at point; an audit run
// covers every mechanical truss. Planned trusses never run. An audit may end
// with no truss at all — an exclusion or an inapplicable truss leaves it an
// empty inventory; an enforce run with nothing live is an error. The result is
// deterministic: workers in WorkerKind order, trusses in registry order.
func BuildCheckPlan(reg *Registry, point Point, kind RunKind, excluded ...Exclusion) ([]WorkerSpec, error) {
	if err := reg.ValidateErr(); err != nil {
		return nil, fmt.Errorf("overtruss: registry invalid: %w", err)
	}
	if err := validateRunMetadata(point, kind); err != nil {
		return nil, err
	}
	if len(excluded) > 0 && kind != KindAudit {
		return nil, errors.New("overtruss: only an audit may exclude trusses")
	}
	excludedIDs, errs := checkExclusions(reg, excluded)
	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	byKind := make(map[WorkerKind][]Code)
	for i := range reg.Trusses {
		p := &reg.Trusses[i]
		selected := p.EnforcedAt(point)
		if kind == KindAudit {
			selected = p.Mechanical()
		}
		if !selected || p.Planned != "" || excludedIDs[p.ID] {
			continue
		}
		worker, ok := workerForTool(p.Control.Tool)
		if !ok {
			return nil, fmt.Errorf("overtruss: %s: tool %q has no check worker", p.ID, p.Control.Tool)
		}
		byKind[worker] = append(byKind[worker], p.ID)
	}
	if len(byKind) == 0 && kind != KindAudit {
		return nil, fmt.Errorf("overtruss: point %s: %w", point, ErrNothingLive)
	}
	kinds := make([]WorkerKind, 0, len(byKind))
	for k := range byKind {
		kinds = append(kinds, k)
	}
	sort.Slice(kinds, func(i, j int) bool { return kinds[i] < kinds[j] })
	specs := make([]WorkerSpec, 0, len(kinds))
	for _, k := range kinds {
		specs = append(specs, WorkerSpec{Kind: k, Run: kind, Trusses: byKind[k]})
	}
	return specs, nil
}

// Keep every claimed ID for conflict detection, even if its reason is invalid.
func checkExclusions(reg *Registry, exclusions []Exclusion) (map[Code]bool, []error) {
	if len(exclusions) == 0 {
		return nil, nil
	}
	byID := reg.index()
	ids := make(map[Code]bool, len(exclusions))
	var errs []error
	for _, item := range exclusions {
		if ids[item.TrussCode] {
			errs = append(errs, fmt.Errorf("overtruss: audit excluded %s more than once", item.TrussCode))
		}
		ids[item.TrussCode] = true
		if byID[item.TrussCode] == nil {
			errs = append(errs, fmt.Errorf("overtruss: exclusion cites unregistered truss %s", item.TrussCode))
		} else if strings.TrimSpace(item.Reason) == "" {
			errs = append(errs, fmt.Errorf("overtruss: exclusion for %s has no reason", item.TrussCode))
		}
	}
	return ids, errs
}

// CheckRunner executes one worker spec and returns one outcome per assigned
// truss. A runner error means the worker did not run to completion; the
// join marks its trusses not_run so the gate can fail closed.
type CheckRunner func(ctx context.Context, spec WorkerSpec, scope Scope) ([]TrussOutcome, error)

// RunSpec is everything a run needs besides the registry and the workers.
type RunSpec struct {
	Point      Point
	Kind       RunKind
	Scope      Scope
	Producer   Producer
	HeadCommit string
	TreeDirty  bool
	Started    time.Time        // optional earlier start; defaults to the start of RunChecks
	Now        func() time.Time // concurrent-safe clock for run and worker timings; defaults to time.Now
	Limit      int              // concurrent workers; values below 1 mean 1
	// Exclude names trusses an audit leaves out, each with the reason.
	// Only an audit may exclude: an enforce run that skipped a truss
	// would be a gate deciding less than it claims.
	Exclude map[Code]string
}

type fragment struct {
	outcomes []TrussOutcome
	err      error
	ms       int64
}

// RunChecks is the fork and join: it builds the check plan, runs the workers
// concurrently under a bounded pool, and merges their fragments into one
// truss-result artifact, sorted by truss code.
//
// The join trusts no worker. Every assigned truss ends with exactly one
// outcome: a worker that fails, omits a truss, or reports it twice leaves
// that truss not_run. An outcome for a truss the worker was not assigned
// is dropped and reported as an extra result; it does not invalidate the
// assigned outcomes. The returned error joins every such problem; a non-nil
// Result alongside it is still complete and safe to gate.
func RunChecks(ctx context.Context, reg *Registry, run RunSpec, runner CheckRunner) (*Result, error) {
	if run.Now == nil {
		run.Now = time.Now
	}
	if run.Started.IsZero() {
		run.Started = run.Now()
	}
	excluded := exclusions(run.Exclude)
	specs, err := BuildCheckPlan(reg, run.Point, run.Kind, excluded...)
	if err != nil {
		return nil, err
	}
	frags := forkWorkers(ctx, specs, run, runner)

	var errs []error
	outcomes := make([]TrussOutcome, 0, len(reg.Trusses))
	timings := make([]WorkerTiming, 0, len(specs))
	for i, frag := range frags {
		joined, joinErrs := joinFragment(specs[i], frag)
		outcomes = append(outcomes, joined...)
		errs = append(errs, joinErrs...)
		findings := 0
		for _, o := range joined {
			if o.Status == StatusViolation {
				findings += o.NewCount + o.ExistingCount
			}
		}
		timings = append(timings, WorkerTiming{Kind: specs[i].Kind, MS: frag.ms, Trusses: len(specs[i].Trusses), Findings: findings})
	}
	sort.Slice(outcomes, func(i, j int) bool { return outcomes[i].TrussCode < outcomes[j].TrussCode })
	return &Result{
		Schema:         ResultSchema,
		RegistryDigest: reg.Digest,
		HeadCommit:     run.HeadCommit,
		TreeDirty:      run.TreeDirty,
		Point:          run.Point,
		Kind:           run.Kind,
		Scope:          run.Scope,
		Producer:       run.Producer,
		Outcomes:       outcomes,
		Excluded:       excluded,
		Metrics: &RunMetrics{
			StartedAt: run.Started.UTC(),
			TotalMS:   run.Now().Sub(run.Started).Milliseconds(),
			Files:     len(run.Scope.Files),
			Workers:   timings,
		},
	}, errors.Join(errs...)
}

func forkWorkers(ctx context.Context, specs []WorkerSpec, run RunSpec, runner CheckRunner) []fragment {
	limit := max(run.Limit, 1)
	frags := make([]fragment, len(specs))
	sem := make(chan struct{}, limit)
	var wg sync.WaitGroup
	for i := range specs {
		wg.Add(1)
		go func(slot int) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			begin := run.Now()
			outcomes, err := runner(ctx, specs[slot], run.Scope)
			frags[slot] = fragment{outcomes: outcomes, err: err, ms: run.Now().Sub(begin).Milliseconds()}
		}(i)
	}
	wg.Wait()
	return frags
}

// joinFragment reduces one worker's fragment to exactly one outcome per
// assigned truss.
func joinFragment(spec WorkerSpec, frag fragment) ([]TrussOutcome, []error) {
	var errs []error
	if frag.err != nil {
		errs = append(errs, fmt.Errorf("overtruss: worker %s: %w", spec.Kind, frag.err))
		out := make([]TrussOutcome, 0, len(spec.Trusses))
		for _, id := range spec.Trusses {
			out = append(out, TrussOutcome{TrussCode: id, Status: StatusNotRun, Detail: "worker failed: " + frag.err.Error()})
		}
		return out, errs
	}
	assigned := make(map[Code]bool, len(spec.Trusses))
	for _, id := range spec.Trusses {
		assigned[id] = true
	}
	byID := make(map[Code]TrussOutcome, len(frag.outcomes))
	reported := map[Code]bool{}
	twice := map[Code]bool{}
	for _, o := range frag.outcomes {
		if !assigned[o.TrussCode] {
			errs = append(errs, fmt.Errorf("overtruss: worker %s reported unassigned truss %s; discarded extra outcome", spec.Kind, o.TrussCode))
			continue
		}
		if reported[o.TrussCode] {
			twice[o.TrussCode] = true
		}
		reported[o.TrussCode] = true
		if !o.Status.Valid() {
			errs = append(errs, fmt.Errorf("overtruss: worker %s reported unknown status %q for %s", spec.Kind, o.Status, o.TrussCode))
			continue
		}
		byID[o.TrussCode] = o
	}
	out := make([]TrussOutcome, 0, len(spec.Trusses))
	for _, id := range spec.Trusses {
		o, ok := byID[id]
		switch {
		case twice[id]:
			errs = append(errs, fmt.Errorf("overtruss: worker %s reported %s more than once", spec.Kind, id))
			o = TrussOutcome{TrussCode: id, Status: StatusNotRun, Detail: "worker reported the truss more than once"}
		case !ok:
			errs = append(errs, fmt.Errorf("overtruss: worker %s produced no outcome for %s", spec.Kind, id))
			o = TrussOutcome{TrussCode: id, Status: StatusNotRun, Detail: "worker produced no outcome"}
		}
		out = append(out, o)
	}
	return out, errs
}

// exclusions renders the excluded trusses in truss-ID order.
func exclusions(exclude map[Code]string) []Exclusion {
	if len(exclude) == 0 {
		return nil
	}
	out := make([]Exclusion, 0, len(exclude))
	for id, reason := range exclude {
		out = append(out, Exclusion{TrussCode: id, Reason: reason})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].TrussCode < out[j].TrussCode })
	return out
}
