package arch

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/jrepp/overtruss/go/scan"
)

func TestPlanGraphDiffsEdgesAndPackages(t *testing.T) {
	graph := scan.DependencyGraph{
		Schema: "overtruss/go-import-graph/v1",
		Module: "example.test/m",
		Packages: []scan.PackageDependencies{
			{Directory: "a", Imports: []string{"b", "c"}},
			{Directory: "b", Imports: []string{"c"}},
			{Directory: "c"},
		},
	}
	target := &Target{
		Schema: SchemaTarget,
		Module: "example.test/m",
		Packages: map[string]Package{
			"a": {},
			"b": {},
			"d": {Layer: "go"},
		},
		Edges: []Edge{
			{From: "a", To: "b"},
			{From: "b", To: "d"},
		},
	}
	plan := PlanGraph(graph, target)
	require.Equal(t, SchemaPlan, plan.Schema)
	require.Equal(t, "example.test/m", plan.Module)
	require.Equal(t, []Move{
		{Kind: "remove-edge", From: "a", To: "c", Review: boolPtr(false)},
		{Kind: "remove-edge", From: "b", To: "c", Review: boolPtr(false)},
		{Kind: "add-edge", From: "b", To: "d", Review: boolPtr(true)},
		{Kind: "create-package", Dir: "d", Layer: "go"},
		{Kind: "merge-package", From: "c"},
	}, plan.Moves)
}

func TestPlanGraphZeroDrift(t *testing.T) {
	graph := scan.DependencyGraph{
		Schema: "overtruss/go-import-graph/v1",
		Module: "example.test/m",
		Packages: []scan.PackageDependencies{
			{Directory: "a", Imports: []string{"b"}},
			{Directory: "b"},
		},
	}
	plan := PlanGraph(graph, FromGraph(graph))
	require.Equal(t, SchemaPlan, plan.Schema)
	require.Empty(t, plan.Moves)
}
