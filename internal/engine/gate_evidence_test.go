package engine

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestEvaluateRejectsMalformedEnforcementEvidence(t *testing.T) {
	reg := sampleRegistry()
	passing := []TrussOutcome{
		{TrussCode: blockCode, Status: StatusPass},
		{TrussCode: ratchetCode, Status: StatusPass},
	}

	t.Run("exclusions are forbidden", func(t *testing.T) {
		res := &Result{Schema: ResultSchema, Point: PointCI, Kind: KindEnforce, Outcomes: passing,
			Excluded: []Exclusion{{TrussCode: blockCode, Reason: unavailableReason}}}
		verdict := Evaluate(reg, res)
		require.Equal(t, DecisionHold, verdict.Decision)
		require.Contains(t, verdict.Reason, "cannot contain excluded trusses")
		require.Empty(t, verdict.Requirements)
	})

	t.Run("duplicate truss outcome is rejected", func(t *testing.T) {
		res := &Result{Schema: ResultSchema, Point: PointCI, Kind: KindEnforce, Outcomes: append(
			append([]TrussOutcome(nil), passing...), passing[0])}
		verdict := Evaluate(reg, res)
		require.Equal(t, DecisionHold, verdict.Decision)
		require.Contains(t, verdict.Reason, "go.t.case-001 more than once")
		require.Empty(t, verdict.Requirements, "a rejected artifact cannot present duplicate satisfied requirements")
	})

	t.Run("legacy enforcement remains accepted", func(t *testing.T) {
		res := &Result{Schema: ResultSchema, Point: PointCI, Outcomes: passing}
		verdict := Evaluate(reg, res)
		require.Equal(t, DecisionPass, verdict.Decision)
		require.Len(t, verdict.Requirements, 2)
	})

	t.Run("audit exclusions remain valid", func(t *testing.T) {
		res := &Result{Schema: ResultSchema, Point: PointNightly, Kind: KindAudit,
			Outcomes: []TrussOutcome{{TrussCode: ratchetCode, Status: StatusPass}},
			Excluded: []Exclusion{{TrussCode: blockCode, Reason: "control unavailable"}}}
		verdict := Evaluate(reg, res)
		require.Equal(t, DecisionPass, verdict.Decision)
	})
}
