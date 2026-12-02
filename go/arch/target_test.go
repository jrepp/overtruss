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
		Module: "example.test/m",
		Layers: []string{"cmd", "internal"},
		Packages: map[string]Package{
			"cmd/tool":      {Layer: "cmd", Owner: "cli"},
			"internal/core": {Layer: "internal"},
		},
		Edges: []Edge{{From: "cmd/tool", To: "internal/core"}},
	}
	var buf bytes.Buffer
	require.NoError(t, in.Encode(&buf))
	out, err := Parse(buf.Bytes())
	require.NoError(t, err)
	require.Equal(t, in, out)
}

func TestWriteGraphSnapshot(t *testing.T) {
	graph := scan.DependencyGraph{
		Schema: "overtruss/go-import-graph/v1",
		Module: "example.test/m",
		Packages: []scan.PackageDependencies{
			{Directory: ".", Imports: []string{"child"}},
			{Directory: "child"},
		},
	}
	var buf bytes.Buffer
	require.NoError(t, WriteGraph(&buf, graph))
	require.Contains(t, buf.String(), `"schema": "overtruss/go-import-graph/v1"`)
	require.Contains(t, buf.String(), `"directory": "child"`)
}
