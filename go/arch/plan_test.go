package arch

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/jrepp/overtruss/go/scan"
)

// reviewPtr returns a pointer to b for building an expected move's review flag.
func reviewPtr(b bool) *bool { return &b }

func TestPlanGraphDiffsEdgesAndPackages(t *testing.T) {
	graph := scan.DependencyGraph{
		Schema: testGraphSchema,
		Module: testModule,
		Packages: []scan.PackageDependencies{
			{Directory: "a", Imports: []string{"b", "c"}},
			{Directory: "b", Imports: []string{"c"}},
			{Directory: "c"},
		},
	}
	target := &Target{
		Schema: SchemaTarget,
		Module: testModule,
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
	require.Equal(t, testModule, plan.Module)
	require.Equal(t, []Move{
		{Kind: KindCreatePackage, Dir: "d", Layer: "go"},
		{Kind: KindRemoveEdge, From: "a", To: "c", Review: reviewPtr(false)},
		{Kind: KindRemoveEdge, From: "b", To: "c", Review: reviewPtr(false)},
		{Kind: KindAddEdge, From: "b", To: "d", Review: reviewPtr(true)},
		{Kind: KindMergePackage, From: "c", Review: reviewPtr(true)},
	}, plan.Moves)
}

func TestPlanGraphZeroDrift(t *testing.T) {
	graph := scan.DependencyGraph{
		Schema: testGraphSchema,
		Module: testModule,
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
		Schema: testGraphSchema,
		Module: testModule,
		Packages: []scan.PackageDependencies{
			{Directory: "a", Imports: []string{"x"}},
			{Directory: "x"},
		},
	}
	target := &Target{
		Schema: SchemaTarget,
		Module: testModule,
		Packages: map[string]Package{
			"b": {},
			"x": {},
		},
		Edges: []Edge{{From: "b", To: "x"}},
		Moves: []Relocation{{From: "a", To: "b"}},
	}
	plan := PlanGraph(graph, target)
	require.Equal(t, []Move{
		{Kind: KindMovePackage, From: "a", To: "b"},
	}, plan.Moves)
}

func TestPlanGraphEmitsMergeWithDestination(t *testing.T) {
	graph := scan.DependencyGraph{
		Schema: testGraphSchema,
		Module: testModule,
		Packages: []scan.PackageDependencies{
			{Directory: "a", Imports: []string{"x"}},
			{Directory: "b"},
			{Directory: "x"},
		},
	}
	target := &Target{
		Schema: SchemaTarget,
		Module: testModule,
		Packages: map[string]Package{
			"b": {},
			"x": {},
		},
		Edges: []Edge{{From: "b", To: "x"}},
		Moves: []Relocation{{From: "a", Into: "b"}},
	}
	plan := PlanGraph(graph, target)
	require.Equal(t, []Move{
		{Kind: KindMergePackage, From: "a", Into: "b"},
	}, plan.Moves)
}
