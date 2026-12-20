package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/jrepp/overtruss/go/arch"
	"github.com/jrepp/overtruss/internal/engine"
	"github.com/jrepp/overtruss/internal/testgit"
)

func TestArchitectureInitWritesSnapshotAndSeedsTarget(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.test/m\n\ngo 1.24\n"), 0o600))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "cmd", "tool"), 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(root, "cmd", "tool", "main.go"), []byte("package main\n\nimport \"example.test/m/internal/core\"\n\nvar _ = core.Value\n"), 0o600))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "internal", "core"), 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(root, "internal", "core", "core.go"), []byte("package core\n\nconst Value = 1\n"), 0o600))

	var stdout, stderr bytes.Buffer
	require.Zerof(t, architectureInit(&stdout, &stderr, []string{flagRoot, root}), "%s", stderr.String())

	graphBytes, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(architectureGraph)))
	require.NoError(t, err)
	require.Contains(t, string(graphBytes), `"schema": "overtruss/go-import-graph/v1"`)
	require.Contains(t, string(graphBytes), `"directory": "cmd/tool"`)

	targetBytes, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(architectureTarget)))
	require.NoError(t, err)
	target, err := arch.Parse(targetBytes)
	require.NoError(t, err)
	require.Equal(t, testModule, target.Module)
	require.Contains(t, target.Packages, testDirTool)
	require.Equal(t, []arch.Edge{{From: testDirTool, To: testDirCore}}, target.Edges)
}

func TestArchitectureInitDoesNotOverwriteTarget(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.test/m\n\ngo 1.24\n"), 0o600))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "internal"), 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(root, "internal", "core.go"), []byte("package core\n"), 0o600))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "truss"), 0o750))
	targetPath := filepath.Join(root, filepath.FromSlash(architectureTarget))
	require.NoError(t, os.WriteFile(targetPath, []byte("edited target\n"), 0o600))

	var stdout, stderr bytes.Buffer
	require.Zerof(t, architectureInit(&stdout, &stderr, []string{flagRoot, root}), "%s", stderr.String())

	data, err := os.ReadFile(targetPath)
	require.NoError(t, err)
	require.Equal(t, "edited target\n", string(data))
	_, err = os.Stat(filepath.Join(root, filepath.FromSlash(architectureGraph)))
	require.NoError(t, err)
}

func TestArchitectureValidateSound(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, filepath.FromSlash(architectureDir)), 0o750))
	target := &arch.Target{
		Schema: arch.SchemaTarget,
		Module: testModule,
		Layers: []string{"cmd", "internal"},
		Packages: map[string]arch.Package{
			testDirTool: {Layer: "cmd"},
			testDirCore: {Layer: "internal"},
		},
		Edges: []arch.Edge{{From: testDirTool, To: testDirCore}},
	}
	writeTarget(t, root, target)

	var stdout, stderr bytes.Buffer
	require.Zerof(t, architectureValidate(&stdout, &stderr, []string{flagRoot, root}), "%s", stderr.String())
	require.Contains(t, stdout.String(), "sound")
}

func TestArchitectureValidateReportsViolations(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, filepath.FromSlash(architectureDir)), 0o750))
	target := &arch.Target{
		Schema: arch.SchemaTarget,
		Module: testModule,
		Packages: map[string]arch.Package{
			"a": {}, "b": {},
		},
		Edges: []arch.Edge{
			{From: "a", To: "b"},
			{From: "b", To: "a"},
			{From: "a", To: "missing"},
		},
	}
	writeTarget(t, root, target)

	var stdout, stderr bytes.Buffer
	require.Equal(t, 1, architectureValidate(&stdout, &stderr, []string{flagRoot, root}))
	require.Contains(t, stdout.String(), "import cycle: a, b")
	require.Contains(t, stdout.String(), `unknown package "missing"`)
}

func writeTarget(t *testing.T, root string, target *arch.Target) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(architectureTarget))
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o750))
	var buf bytes.Buffer
	require.NoError(t, target.Encode(&buf))
	require.NoError(t, os.WriteFile(path, buf.Bytes(), 0o600))
}

func TestArchitecturePlanWritesArtifactAndReport(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.test/m\n\ngo 1.24\n"), 0o600))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "a"), 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(root, "a", "a.go"), []byte("package a\n\nimport \"example.test/m/b\"\n\nvar _ = b.Value\n"), 0o600))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "b"), 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(root, "b", "b.go"), []byte("package b\n\nconst Value = 1\n"), 0o600))
	writeTarget(t, root, &arch.Target{
		Schema: arch.SchemaTarget,
		Module: testModule,
		Packages: map[string]arch.Package{
			"a": {}, "b": {}, "d": {},
		},
		Edges: []arch.Edge{
			{From: "a", To: "b"},
			{From: "b", To: "d"},
		},
	})

	var stdout, stderr bytes.Buffer
	require.Zerof(t, architecturePlan(&stdout, &stderr, []string{flagRoot, root}), "%s", stderr.String())
	require.Contains(t, stdout.String(), "add-edge")
	require.Contains(t, stdout.String(), "create-package")

	planBytes, err := os.ReadFile(filepath.Join(root, ".overtruss", "architecture-plan.json"))
	require.NoError(t, err)
	require.Contains(t, string(planBytes), `"schema": "overtruss/architecture-plan/v1"`)
	require.Contains(t, string(planBytes), `"kind": "add-edge"`)
	require.Contains(t, string(planBytes), `"kind": "create-package"`)
}

const testLayerEdgesCode engine.Code = "go.architecture.layer-edges"

// testLayerEdgesRegistry enforces the layer-edges truss at block beside one
// other scan truss, so an audit that leaves layer-edges out still has work.
const testLayerEdgesRegistry = `schema: truss-registry/v1
trusses:
  - code: go.architecture.package-file-limit
    family: architecture
    title: No god packages
    rule: A package holds at most 20 production files.
    fix: Split the package.
    mode: block
    waiver_role: review
    points: [ci, nightly]
    control:
      tool: scan
      check: package-files
  - code: go.architecture.layer-edges
    family: architecture
    title: Layers import only the layers they may import
    rule: Imports follow the declared layer rule.
    fix: Import across the divide through a shared layer.
    mode: block
    waiver_role: review
    points: [ci, nightly]
    control:
      tool: scan
      check: layer-edges
`

// layerEdgesProject commits the layer-edges acceptance negative, a client
// that imports its sibling server, with a registry that enforces the truss.
// target replaces truss/architecture.yml; "-" removes it.
func layerEdgesProject(t *testing.T, target string) string {
	t.Helper()
	root := t.TempDir()
	require.NoError(t, os.CopyFS(root, os.DirFS(filepath.Join("..", "..", "go", "testdata", "acceptance", string(testLayerEdgesCode), "bad"))))
	require.NoError(t, os.WriteFile(filepath.Join(root, filepath.FromSlash(registryDefault)), []byte(testLayerEdgesRegistry), 0o600))
	targetPath := filepath.Join(root, filepath.FromSlash(architectureTarget))
	switch target {
	case "":
	case "-":
		require.NoError(t, os.Remove(targetPath))
	default:
		require.NoError(t, os.WriteFile(targetPath, []byte(target), 0o600))
	}
	for _, args := range [][]string{
		{"init", "-q"},
		{"add", "."},
		{"-c", "user.name=Layer test", "-c", "user.email=layers@example.test", "commit", "-qm", "layers"},
	} {
		testgit.Run(t, os.Environ(), root, args...)
	}
	return root
}

// layerEdgesGate runs the ci gate and returns its exit code and the truss's
// outcome.
func layerEdgesGate(t *testing.T, root string) (int, engine.TrussOutcome) {
	t.Helper()
	code := checkCmd(t.Context(), []string{flagRoot, root, testFlagStrict, "--point", "ci", "."})
	result := readLintConsumerResult(t, root, artifactDefault)
	return code, outcomeFor(t, result.Outcomes, testLayerEdgesCode)
}

func TestLayerEdgesFindingsNameTheRefusedLayers(t *testing.T) {
	root := layerEdgesProject(t, "")
	var stdout, stderr bytes.Buffer
	require.Zerof(t, findingsCmd(t.Context(), &stdout, &stderr, []string{flagRoot, root, string(testLayerEdgesCode)}), "%s", stderr.String())
	require.Equal(t, "client -> server (layer client may not import server)\n", stdout.String())
	code, out := layerEdgesGate(t, root)
	require.Equal(t, 1, code)
	require.Equal(t, engine.StatusViolation, out.Status)
	require.Equal(t, 1, out.NewCount)
}

func TestLayerEdgesWithoutALayerRuleAreLeftOutOfAuditsButHoldTheGate(t *testing.T) {
	cases := []struct {
		name   string
		target string
	}{
		{"missing target", "-"},
		{"no layer rule", "schema: overtruss/architecture-target/v2\nmodule: example.test/layers\npackages:\n  client: {}\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			root := layerEdgesProject(t, c.target)
			_, err := readLayerPolicy(root)
			require.ErrorIs(t, err, errLayerRuleUnavailable)
			require.ErrorIs(t, err, errNoLayerRule)

			var stdout, stderr bytes.Buffer
			require.Equal(t, exitCommandError, findingsCmd(t.Context(), &stdout, &stderr, []string{flagRoot, root, string(testLayerEdgesCode)}))
			require.Contains(t, stderr.String(), "findings unavailable: it needs a layer rule")

			stdout.Reset()
			require.Zero(t, auditCmd(t.Context(), &stdout, &stderr, []string{flagRoot, root}), stdout.String())
			result := readLintConsumerResult(t, root, auditDefault)
			require.Equal(t, []engine.Exclusion{{TrussCode: testLayerEdgesCode,
				Reason: "it needs a layer rule: declare layers or may_import in truss/architecture.yml"}}, result.Excluded)

			code, out := layerEdgesGate(t, root)
			require.Equal(t, 1, code, "an enforced point fails closed")
			require.Equal(t, engine.StatusNotRun, out.Status)
		})
	}
}

func TestLayerEdgesDoNotRunOnAnUnsoundLayerRule(t *testing.T) {
	root := layerEdgesProject(t, "schema: overtruss/architecture-target/v2\nmodule: example.test/layers\nmay_import:\n  client: [client, ghost]\npackages:\n  client: {layer: client}\n")
	_, err := readLayerPolicy(root)
	require.ErrorIs(t, err, errLayerRuleUnavailable)
	require.NotErrorIs(t, err, errNoLayerRule)
	require.ErrorContains(t, err, `may import undeclared layer "ghost"`)
	code, out := layerEdgesGate(t, root)
	require.Equal(t, 1, code)
	require.Equal(t, engine.StatusNotRun, out.Status)
	require.Contains(t, out.Detail, "unsound layer rule")
}

func TestArchitectureInitSeedsACargoWorkspaceAndPreservesExistingMetadata(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "crates", "app-core", "src"), 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(root, cargoManifestFile), []byte("[workspace]\nmembers = [\"crates/*\"]\nresolver = \"3\"\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "crates", "app-core", cargoManifestFile), []byte("[package]\nname = \"app-core\"\nversion = \"0.1.0\"\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "crates", "app-core", "src", "lib.rs"), []byte("pub fn ok() {}\n"), 0o644))

	var stdout, params bytes.Buffer
	require.Equal(t, 0, architectureInit(&stdout, &params, []string{flagRoot, root}))
	require.Contains(t, stdout.String(), "seeded [[workspace.metadata.overtruss.architecture.layers]] in Cargo.toml")
	seededManifest, err := os.ReadFile(filepath.Join(root, cargoManifestFile))
	require.NoError(t, err)
	require.Contains(t, string(seededManifest), "[[workspace.metadata.overtruss.architecture.layers]]")
	require.Contains(t, string(seededManifest), `units = ["app_core"]`)
	_, err = os.Stat(filepath.Join(root, filepath.FromSlash(architectureDir)))
	require.True(t, os.IsNotExist(err), "a Cargo-only workspace does not write truss/architecture.yml")

	t.Run("second run leaves existing Cargo architecture metadata untouched", func(t *testing.T) {
		stdout.Reset()
		require.Equal(t, 0, architectureInit(&stdout, &params, []string{flagRoot, root}))
		require.Contains(t, stdout.String(), "already declares [workspace.metadata.overtruss.architecture] and was left unchanged")
		secondManifest, readErr := os.ReadFile(filepath.Join(root, cargoManifestFile))
		require.NoError(t, readErr)
		require.Equal(t, seededManifest, secondManifest)
	})

	t.Run("single-package Cargo.toml without workspace guides toward workspace", func(t *testing.T) {
		solo := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(solo, cargoManifestFile), []byte("[package]\nname = \"solo\"\nversion = \"0.1.0\"\n"), 0o644))
		stdout.Reset()
		params.Reset()
		stderr := captureStderr(t, func() {
			require.Equal(t, exitCommandError, architectureInit(&stdout, &params, []string{flagRoot, solo}))
		})
		require.Empty(t, stdout.String())
		require.Contains(t, stderr, "[workspace]")
		require.Contains(t, stderr, "overtruss-rust")
	})
}

// captureStderr runs fn with os.Stderr redirected to a pipe and returns what
// it wrote, for commands that report through fail.
func captureStderr(t *testing.T, fn func()) string {
	t.Helper()
	reader, writer, err := os.Pipe()
	require.NoError(t, err)
	saved := os.Stderr
	os.Stderr = writer
	fn()
	os.Stderr = saved
	require.NoError(t, writer.Close())
	var buf bytes.Buffer
	_, err = io.Copy(&buf, reader)
	require.NoError(t, err)
	require.NoError(t, reader.Close())
	return buf.String()
}
