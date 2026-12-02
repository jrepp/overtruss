package arch

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestValidateAcceptsSoundTarget(t *testing.T) {
	target := &Target{
		Schema: SchemaTarget,
		Module: "example.test/m",
		Layers: []string{"cmd", "internal", "go"},
		Packages: map[string]Package{
			"cmd/tool":      {Layer: "cmd"},
			"internal/core": {Layer: "internal"},
			"go/base":       {Layer: "go"},
		},
		Edges: []Edge{
			{From: "cmd/tool", To: "internal/core"},
			{From: "cmd/tool", To: "go/base"},
			{From: "internal/core", To: "go/base"},
		},
	}
	require.Empty(t, target.Validate())
}

func TestValidateReportsUnknownLayerAndPackage(t *testing.T) {
	target := &Target{
		Schema: SchemaTarget,
		Module: "example.test/m",
		Layers: []string{"cmd"},
		Packages: map[string]Package{
			"cmd/tool": {Layer: "nope"},
		},
		Edges: []Edge{
			{From: "cmd/tool", To: "missing"},
		},
	}
	require.ElementsMatch(t, []string{
		`package cmd/tool names unknown layer "nope"`,
		`edge cmd/tool -> missing names unknown package "missing"`,
	}, target.Validate())
}

func TestValidateReportsOutwardLayerEdge(t *testing.T) {
	target := &Target{
		Schema: SchemaTarget,
		Module: "example.test/m",
		Layers: []string{"cmd", "go"},
		Packages: map[string]Package{
			"cmd/tool": {Layer: "cmd"},
			"go/base":  {Layer: "go"},
		},
		Edges: []Edge{
			{From: "go/base", To: "cmd/tool"},
		},
	}
	require.ElementsMatch(t, []string{
		`edge go/base -> cmd/tool depends outward: layer "go" -> "cmd"`,
	}, target.Validate())
}

func TestValidateReportsDuplicateEdge(t *testing.T) {
	target := &Target{
		Schema: SchemaTarget,
		Module: "example.test/m",
		Packages: map[string]Package{
			"a": {}, "b": {},
		},
		Edges: []Edge{
			{From: "a", To: "b"},
			{From: "a", To: "b"},
		},
	}
	require.ElementsMatch(t, []string{"duplicate edge a -> b"}, target.Validate())
}

func TestValidateReportsCycles(t *testing.T) {
	target := &Target{
		Schema: SchemaTarget,
		Module: "example.test/m",
		Packages: map[string]Package{
			"a": {}, "b": {}, "c": {},
		},
		Edges: []Edge{
			{From: "a", To: "b"},
			{From: "b", To: "a"},
			{From: "c", To: "c"},
		},
	}
	require.ElementsMatch(t, []string{
		"import cycle: a, b",
		"import cycle: c",
	}, target.Validate())
}

func TestValidateReportsRelocationProblems(t *testing.T) {
	target := &Target{
		Schema: SchemaTarget,
		Module: "example.test/m",
		Packages: map[string]Package{
			"b":  {},
			"b2": {},
		},
		Moves: []Relocation{
			{From: "a", To: "b"},
			{From: "c"},
			{From: "d", Into: "missing"},
			{From: "b", To: "b2"},
		},
	}
	require.ElementsMatch(t, []string{
		"move c: set exactly one of to or into",
		`move d: destination "missing" is not a target package`,
		"move b: source is also a target package",
	}, target.Validate())
}

func TestValidateSkipsLayerChecksWithoutLayers(t *testing.T) {
	target := &Target{
		Schema: SchemaTarget,
		Module: "example.test/m",
		Packages: map[string]Package{
			"a": {}, "b": {},
		},
		Edges: []Edge{
			{From: "a", To: "b"},
			{From: "b", To: "a"},
		},
	}
	require.ElementsMatch(t, []string{
		"import cycle: a, b",
	}, target.Validate())
}
