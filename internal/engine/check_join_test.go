package engine

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestJoinFragmentCountsAssignedOutcomesAcrossStatuses(t *testing.T) {
	spec := WorkerSpec{Kind: WorkerScan, Trusses: []Code{blockCode, ratchetCode}}
	passOne := TrussOutcome{TrussCode: blockCode, Status: StatusPass}
	passTwo := TrussOutcome{TrussCode: ratchetCode, Status: StatusPass}
	unknownOne := TrussOutcome{TrussCode: blockCode, Status: OutcomeStatus("invalid")}

	t.Run("valid then invalid duplicate leaves that truss not run", func(t *testing.T) {
		joined, errs := joinFragment(spec, fragment{outcomes: []TrussOutcome{passOne, unknownOne, passTwo}})
		byID := outcomesByID(&Result{Outcomes: joined})
		require.Equal(t, StatusNotRun, byID[blockCode].Status)
		require.Contains(t, byID[blockCode].Detail, "more than once")
		require.Equal(t, StatusPass, byID[ratchetCode].Status, "an unrelated valid assigned outcome remains valid")
		require.ErrorContains(t, errors.Join(errs...), "unknown status")
		require.ErrorContains(t, errors.Join(errs...), "go.t.case-001 more than once")
	})

	t.Run("invalid only is not a valid outcome", func(t *testing.T) {
		joined, errs := joinFragment(spec, fragment{outcomes: []TrussOutcome{unknownOne, passTwo}})
		byID := outcomesByID(&Result{Outcomes: joined})
		require.Equal(t, StatusNotRun, byID[blockCode].Status)
		require.Equal(t, StatusPass, byID[ratchetCode].Status)
		require.ErrorContains(t, errors.Join(errs...), "unknown status")
		require.ErrorContains(t, errors.Join(errs...), "no outcome for go.t.case-001")
	})

	t.Run("missing outcome remains not run", func(t *testing.T) {
		joined, errs := joinFragment(spec, fragment{outcomes: []TrussOutcome{passTwo}})
		byID := outcomesByID(&Result{Outcomes: joined})
		require.Equal(t, StatusNotRun, byID[blockCode].Status)
		require.Equal(t, StatusPass, byID[ratchetCode].Status)
		require.ErrorContains(t, errors.Join(errs...), "no outcome for go.t.case-001")
	})

	t.Run("unassigned extra does not invalidate assigned outcomes", func(t *testing.T) {
		joined, errs := joinFragment(spec, fragment{outcomes: []TrussOutcome{
			passOne, passTwo, {TrussCode: unknownCode, Status: StatusPass},
		}})
		byID := outcomesByID(&Result{Outcomes: joined})
		require.Equal(t, StatusPass, byID[blockCode].Status)
		require.Equal(t, StatusPass, byID[ratchetCode].Status)
		require.ErrorContains(t, errors.Join(errs...), "unassigned truss go.ghost.case-001; discarded extra outcome")
	})
}

func TestRunChecksExtraOutcomePreservesCompleteAssignedAuditForPlanner(t *testing.T) {
	reg := sampleRegistry()
	reg.Digest = "audit-registry"
	run := ciRun()
	run.Kind = KindAudit
	run.Point = PointNightly
	run.Scope = Scope{Whole: true}
	runner := func(_ context.Context, spec WorkerSpec, _ Scope) ([]TrussOutcome, error) {
		outcomes := make([]TrussOutcome, 0, len(spec.Trusses)+1)
		for _, id := range spec.Trusses {
			outcomes = append(outcomes, TrussOutcome{TrussCode: id, Status: StatusPass})
		}
		if spec.Kind == WorkerGolangci {
			outcomes = append(outcomes, TrussOutcome{TrussCode: unknownCode, Status: StatusPass})
		}
		return outcomes, nil
	}

	result, err := RunChecks(context.Background(), reg, run, runner)
	require.ErrorContains(t, err, "unassigned truss go.ghost.case-001; discarded extra outcome")
	require.Len(t, result.Outcomes, 3)
	for _, outcome := range result.Outcomes {
		require.NotEqual(t, unknownCode, outcome.TrussCode)
		require.Equal(t, StatusPass, outcome.Status)
	}

	data, marshalErr := json.Marshal(result)
	require.NoError(t, marshalErr)
	var artifact Result
	require.NoError(t, json.Unmarshal(data, &artifact))
	plan, problems := PlanRemediation(reg, &artifact)
	require.Empty(t, problems, "the assigned outcomes remain complete planner evidence after artifact round-trip")
	require.True(t, plan.Complete)
}
