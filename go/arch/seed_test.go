package arch

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/jrepp/overtruss/go/scan"
)

func TestFromGraphSeedsZeroDrift(t *testing.T) {
	graph := scan.DependencyGraph{
		Schema: "overtruss/go-import-graph/v1",
		Module: "example.test/m",
		Packages: []scan.PackageDependencies{
			{Directory: "cmd/tool", Imports: []string{"internal/core"}},
			{Directory: "internal/core"},
		},
	}
	target := FromGraph(graph)
	require.Equal(t, SchemaTarget, target.Schema)
	require.Equal(t, "example.test/m", target.Module)
	require.Empty(t, target.Layers)
	require.Equal(t, map[string]Package{
		"cmd/tool":      {},
		"internal/core": {},
	}, target.Packages)
	require.Equal(t, []Edge{{From: "cmd/tool", To: "internal/core"}}, target.Edges)
}
