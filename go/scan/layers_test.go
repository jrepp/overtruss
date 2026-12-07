package scan

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/require"
)

// matrixPolicy is a may_import matrix over a placement, as a target supplies.
type matrixPolicy struct {
	placed    map[string]string
	mayImport map[string][]string
}

func (p matrixPolicy) LayerOf(dir string) (string, bool) {
	layer, ok := p.placed[dir]
	return layer, ok
}

func (p matrixPolicy) LayerAllows(from, to string) bool {
	return slices.Contains(p.mayImport[from], to)
}

const (
	testLayerClient = "client"
	testLayerServer = "server"
	testClientDir   = "client/sdk"
	testServerDir   = "internal/store"
	testToolingDir  = "internal/testkit"
	testModuleM     = "example.test/m"
)

func siblingPolicy() matrixPolicy {
	return matrixPolicy{
		placed: map[string]string{
			testClientDir:  testLayerClient,
			testServerDir:  testLayerServer,
			testToolingDir: "tooling",
		},
		mayImport: map[string][]string{
			testLayerClient: {testLayerClient},
			testLayerServer: {testLayerServer},
			"tooling":       {testLayerClient, testLayerServer, "tooling"},
		},
	}
}

// TestLayerEdgesReportSiblingImportsAndAllowTooling places the client in a
// nested module whose path lies under the root module's.
func TestLayerEdgesReportSiblingImportsAndAllowTooling(t *testing.T) {
	tr := &Tree{
		Module: testModuleM,
		Nested: []string{"client"},
		Files: map[string]FileFacts{
			"client/sdk/sdk.go":            {Imports: []string{testModuleM + "/internal/store"}},
			"internal/store/store.go":      {},
			"internal/testkit/kit.go":      {Imports: []string{testModuleM + "/client/sdk", testModuleM + "/internal/store"}},
			"internal/store/store_test.go": {Imports: []string{testModuleM + "/client/sdk"}},
			"loose/loose.go":               {Imports: []string{testModuleM + "/client/sdk"}},
		},
	}
	edges := tr.LayerEdges(siblingPolicy(), nil)
	require.Equal(t, []LayerEdge{{From: testClientDir, To: testServerDir, FromLayer: testLayerClient, ToLayer: testLayerServer}}, edges)
	require.Equal(t, map[string]int{"client/sdk -> internal/store": 1}, LayerEdgeCounts(edges))
	require.Equal(t, []Finding{{Path: testClientDir, Text: "client/sdk -> internal/store (layer client may not import server)"}}, LayerEdgeFindings(edges))
	require.Empty(t, tr.LayerEdges(siblingPolicy(), []string{"internal/"}))
}

func TestLayerEdgesNeedAPolicy(t *testing.T) {
	tr := &Tree{Module: testModuleM, Files: map[string]FileFacts{}}
	require.True(t, Known(CheckLayerEdges))
	_, err := tr.Count(CheckLayerEdges, nil)
	require.ErrorIs(t, err, ErrNeedsLayerPolicy)
	_, err = tr.Findings(CheckLayerEdges, nil)
	require.ErrorIs(t, err, ErrNeedsLayerPolicy)
}
