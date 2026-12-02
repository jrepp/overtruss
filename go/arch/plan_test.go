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
		{Kind: "create-package", Dir: "d", Layer: "go"},
		{Kind: "remove-edge", From: "a", To: "c", Review: boolPtr(false)},
		{Kind: "remove-edge", From: "b", To: "c", Review: boolPtr(false)},
		{Kind: "add-edge", From: "b", To: "d", Review: boolPtr(true)},
		{Kind: "merge-package", From: "c", Review: boolPtr(true)},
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

func TestPlanGraphEmitsMoveAndRemapsEdges(t *testing.T) {
	graph := scan.DependencyGraph{
		Schema: "overtruss/go-import-graph/v1",
		Module: "example.test/m",
		Packages: []scan.PackageDependencies{
			{Directory: "a", Imports: []string{"x"}},
			{Directory: "x"},
		},
	}
	target := &Target{
		Schema: SchemaTarget,
		Module: "example.test/m",
		Packages: map[string]Package{
			"b": {},
			"x": {},
		},
		Edges: []Edge{{From: "b", To: "x"}},
		Moves: []Relocation{{From: "a", To: "b"}},
	}
	plan := PlanGraph(graph, target)
	require.Equal(t, []Move{
		{Kind: "move-package", From: "a", To: "b"},
	}, plan.Moves)
}

func TestPlanGraphEmitsMergeWithDestination(t *testing.T) {
	graph := scan.DependencyGraph{
		Schema: "overtruss/go-import-graph/v1",
		Module: "example.test/m",
		Packages: []scan.PackageDependencies{
			{Directory: "a", Imports: []string{"x"}},
			{Directory: "b"},
			{Directory: "x"},
		},
	}
	target := &Target{
		Schema: SchemaTarget,
		Module: "example.test/m",
		Packages: map[string]Package{
			"b": {},
			"x": {},
		},
		Edges: []Edge{{From: "b", To: "x"}},
		Moves: []Relocation{{From: "a", Into: "b"}},
	}
	plan := PlanGraph(graph, target)
	require.Equal(t, []Move{
		{Kind: "merge-package", From: "a", Into: "b"},
	}, plan.Moves)
}
