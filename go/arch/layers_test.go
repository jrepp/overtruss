package arch

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/require"
)

const (
	testLayerSupport = "support"
	testLayerClient  = "client"
	testLayerServer  = "server"
	testLayerTooling = "tooling"
	testDirClient    = "client/sdk"
	testDirServer    = "internal/store"
	testDirSupport   = "internal/text"
	testDirTooling   = "internal/testkit"
)

// siblingMatrix declares client and server as siblings over a shared support
// layer, and a tooling layer that may import every layer.
func siblingMatrix() *Target {
	return &Target{
		Schema: SchemaTarget,
		Module: testModule,
		MayImport: map[string][]string{
			testLayerSupport: {testLayerSupport},
			testLayerClient:  {testLayerSupport, testLayerClient},
			testLayerServer:  {testLayerSupport, testLayerServer},
			testLayerTooling: {testLayerSupport, testLayerClient, testLayerServer, testLayerTooling},
		},
		Packages: map[string]Package{
			testDirSupport: {Layer: testLayerSupport},
			testDirClient:  {Layer: testLayerClient},
			testDirServer:  {Layer: testLayerServer},
			testDirTooling: {Layer: testLayerTooling},
		},
	}
}

func TestMayImportMatrixAllowsOnlyListedLayers(t *testing.T) {
	target := siblingMatrix()
	cases := []struct {
		from, to string
		want     bool
	}{
		{testLayerClient, testLayerSupport, true},
		{testLayerClient, testLayerServer, false},
		{testLayerServer, testLayerClient, false},
		{testLayerTooling, testLayerServer, true},
		{testLayerTooling, testLayerClient, true},
		{testLayerServer, testLayerTooling, false},
		{testLayerSupport, testLayerSupport, true},
		{"undeclared", testLayerSupport, false},
	}
	for _, c := range cases {
		require.Equalf(t, c.want, target.LayerAllows(c.from, c.to), "%s -> %s", c.from, c.to)
	}
}

func TestLayersLineKeepsInwardMeaning(t *testing.T) {
	target := &Target{Layers: []string{testLayerCmd, testLayerInternal, "go"}}
	require.True(t, target.LayerAllows(testLayerCmd, "go"))
	require.True(t, target.LayerAllows(testLayerInternal, testLayerInternal))
	require.False(t, target.LayerAllows("go", testLayerCmd))
	require.False(t, target.LayerAllows("undeclared", "go"))
}

func TestLayerOfExemptsUnplacedPackages(t *testing.T) {
	target := siblingMatrix()
	target.Packages["loose"] = Package{}
	layer, ok := target.LayerOf(testDirClient)
	require.True(t, ok)
	require.Equal(t, testLayerClient, layer)
	_, ok = target.LayerOf("loose")
	require.False(t, ok)
	_, ok = target.LayerOf("absent")
	require.False(t, ok)
}

func TestValidateReportsSiblingEdgeInMatrix(t *testing.T) {
	target := siblingMatrix()
	target.Edges = []Edge{
		{From: testDirClient, To: testDirServer},
		{From: testDirTooling, To: testDirServer},
		{From: testDirTooling, To: testDirClient},
		{From: testDirClient, To: testDirSupport},
	}
	require.Equal(t, []string{
		`edge client/sdk -> internal/store crosses layers: layer "client" may not import "server"`,
	}, target.Validate())
}

func TestLayerProblemsMakeTheRuleUnsound(t *testing.T) {
	target := siblingMatrix()
	target.Layers = []string{testLayerSupport}
	target.MayImport[testLayerClient] = append(target.MayImport[testLayerClient], "ghost")
	target.Packages["internal/odd"] = Package{Layer: "nowhere"}
	require.Equal(t, []string{
		"set layers or may_import, not both",
		`layer "client" may import undeclared layer "ghost"`,
		`package internal/odd names unknown layer "nowhere"`,
	}, target.LayerProblems())
	require.Empty(t, siblingMatrix().LayerProblems())
}

func TestMayImportRoundTripsThroughTheFile(t *testing.T) {
	data := []byte(`schema: overtruss/architecture-target/v2
module: example.test/m
may_import:
  client: [support, client]
  server: [support, server]
  support: [support]
packages:
  client/sdk: {layer: client}
  internal/store:
    layer: server
    imports: [internal/text]
  internal/text: {layer: support}
`)
	target, err := Parse(data)
	require.NoError(t, err)
	require.Equal(t, []string{testLayerSupport, testLayerClient}, target.MayImport[testLayerClient])
	require.Empty(t, target.Validate())
	var buf bytes.Buffer
	require.NoError(t, target.Encode(&buf))
	again, err := Parse(buf.Bytes())
	require.NoError(t, err)
	require.Equal(t, target, again)
}
