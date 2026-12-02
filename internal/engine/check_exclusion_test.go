package engine

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRunChecksRejectsInvalidAuditExclusionsBeforeDispatch(t *testing.T) {
	for _, tc := range []struct {
		name    string
		exclude map[Code]string
		wantErr string
	}{
		{name: "unregistered truss", exclude: map[Code]string{unknownCode: unavailableReason}, wantErr: "exclusion cites unregistered truss go.ghost.case-001"},
		{name: "empty reason", exclude: map[Code]string{ratchetCode: ""}, wantErr: "exclusion for go.t.case-002 has no reason"},
		{name: "whitespace reason", exclude: map[Code]string{ratchetCode: " \t\n "}, wantErr: "exclusion for go.t.case-002 has no reason"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			called := false
			runner := func(context.Context, WorkerSpec, Scope) ([]TrussOutcome, error) {
				called = true
				return nil, nil
			}
			result, err := RunChecks(t.Context(), sampleRegistry(), RunSpec{
				Point: PointNightly, Kind: KindAudit, Exclude: tc.exclude,
			}, runner)
			require.Nil(t, result)
			require.ErrorContains(t, err, tc.wantErr)
			require.False(t, called, "invalid exclusions must be rejected before worker dispatch")
		})
	}
}
