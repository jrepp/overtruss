package arch

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/jrepp/overtruss/go/scan"
)

func TestFromGraphSeedsZeroDrift(t *testing.T) {
	graph := scan.DependencyGraph{
		Schema: testGraphSchema,
		Module: testModule,
		Packages: []scan.PackageDependencies{
			{Directory: testDirTool, Imports: []string{testDirCore}},
			{Directory: testDirCore},
		},
	}
	target := FromGraph(graph)
	require.Equal(t, SchemaTarget, target.Schema)
	require.Equal(t, testModule, target.Module)
	require.Empty(t, target.Layers)
	require.Equal(t, map[string]Package{
		testDirTool: {},
		testDirCore: {},
	}, target.Packages)
	require.Equal(t, []Edge{{From: testDirTool, To: testDirCore}}, target.Edges)
}
