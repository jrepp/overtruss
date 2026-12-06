package arch

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/jrepp/overtruss/go/scan"
)

func TestParseRejectsUnknownSchema(t *testing.T) {
	_, err := Parse([]byte("schema: overtruss/architecture-target/v99\nmodule: example.test/m\n"))
	require.Error(t, err)
	require.Contains(t, err.Error(), `schema "overtruss/architecture-target/v99"`)
}

func TestParseRejectsMissingModule(t *testing.T) {
	_, err := Parse([]byte("schema: overtruss/architecture-target/v1\n"))
	require.Error(t, err)
	require.Contains(t, err.Error(), "module is required")
}

func TestTargetRoundTrip(t *testing.T) {
	in := &Target{
		Schema: SchemaTarget,
		Module: testModule,
		Layers: []string{testLayerCmd, testLayerInternal},
		Packages: map[string]Package{
			testDirTool: {Layer: testLayerCmd, Owner: "cli"},
			testDirCore: {Layer: testLayerInternal},
		},
		Edges: []Edge{{From: testDirTool, To: testDirCore}},
	}
	var buf bytes.Buffer
	require.NoError(t, in.Encode(&buf))
	out, err := Parse(buf.Bytes())
	require.NoError(t, err)
	require.Equal(t, in, out)
}

func TestLegacyImportDecisionHasSameMeaningInPackageList(t *testing.T) {
	legacy := []byte("schema: overtruss/architecture-target/v1\nmodule: example.test/m\npackages:\n  app: {}\n  core: {}\nedges:\n  - {from: app, to: core}\n")
	before, err := Parse(legacy)
	require.NoError(t, err)
	var buf bytes.Buffer
	require.NoError(t, before.Encode(&buf))
	require.Contains(t, buf.String(), "  app:\n    imports:\n      - core\n  core: {}")
	after, err := Parse(buf.Bytes())
	require.NoError(t, err)
	require.Equal(t, before.Edges, after.Edges)
	require.Equal(t, before.Packages, after.Packages)
	_, err = Parse(bytes.Replace(buf.Bytes(), []byte("imports:"), []byte("import:"), 1))
	require.ErrorContains(t, err, "field import not found")
}

func TestWriteGraphSnapshot(t *testing.T) {
	graph := scan.DependencyGraph{
		Schema: testGraphSchema,
		Module: testModule,
		Packages: []scan.PackageDependencies{
			{Directory: ".", Imports: []string{"child"}},
			{Directory: "child"},
		},
	}
	var buf bytes.Buffer
	require.NoError(t, WriteGraph(&buf, graph))
	require.Contains(t, buf.String(), `"schema": "`+testGraphSchema+`"`)
	require.Contains(t, buf.String(), `"directory": "child"`)
}
