package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	"github.com/jrepp/overtruss/go/scan"
	"github.com/jrepp/overtruss/go/typed"
	"github.com/jrepp/overtruss/internal/engine"
)

func TestAuditInventoryRequiresRecordedEntries(t *testing.T) {
	for _, tc := range []struct{ check, recorded, added, site string }{
		{"import-edges", "cmd/tool -> core", "cmd/tool -> other", "cmd/tool"},
		{"suppressions", "suppression-v3:nolint:errcheck:lib%2Fa.go#func:Run:11111111", "suppression-v3:nosec:G204:lib%2Fb.go#func:Run:22222222", "lib"},
	} {
		t.Run(tc.check, func(t *testing.T) {
			b := workerBindings(t)
			p := &b.reg.Trusses[2]
			p.Control = engine.Control{Tool: engine.ToolScan, Check: tc.check}
			file := filepath.Join(b.root, p.Baseline)
			require.NoError(t, os.WriteFile(file, []byte(engine.FormatBaseline("", engine.Baseline{tc.recorded: 1})), privateFileMode))
			counts := map[string]int{tc.recorded: 1}
			found := tally{counts: counts}
			for _, kind := range []engine.RunKind{engine.KindAudit, engine.KindEnforce} {
				got := b.judge(kind, p.ID, found)
				require.Equal(t, engine.StatusPass, got.Status)
				require.Equal(t, 1, got.RecordedCount)
				require.Empty(t, got.Sites)
			}
			counts[tc.added] = 1
			got := b.judge(engine.KindAudit, p.ID, found)
			require.Equal(t, engine.StatusViolation, got.Status)
			require.Equal(t, 1, got.NewCount)
			require.Equal(t, 1, got.RecordedCount)
			require.Equal(t, []engine.Site{{Label: tc.site, Count: 1}}, got.Sites)
			require.Contains(t, got.Detail, tc.added)
			delete(counts, tc.recorded)
			b.scope.Whole = true
			require.Equal(t, 1, b.judge(engine.KindEnforce, p.ID, found).StaleCount)
			delete(counts, tc.added)
			stale := b.judge(engine.KindAudit, p.ID, found)
			require.Equal(t, engine.StatusPass, stale.Status)
			require.Zero(t, stale.ExistingCount)
			require.Equal(t, 1, stale.StaleCount)
			require.Empty(t, stale.Sites)
			require.NoError(t, os.Remove(file))
			require.Equal(t, engine.StatusNotRun, b.judge(engine.KindAudit, p.ID, found).Status)
		})
	}
}

func TestLegacySuppressionKeysAreNotAcceptedAsCurrentInventory(t *testing.T) {
	b := workerBindings(t)
	p := &b.reg.Trusses[2]
	p.Control = engine.Control{Tool: engine.ToolScan, Check: "suppressions"}
	file := filepath.Join(b.root, p.Baseline)
	legacy := "nolint:lib/a.go"
	current := "suppression-v3:nolint:errcheck:lib%2Fa.go#func:Run:11111111"
	require.NoError(t, os.WriteFile(file, []byte(engine.FormatBaseline("", engine.Baseline{legacy: 1})), privateFileMode))
	b.scope.Whole = true
	got := b.judge(engine.KindAudit, p.ID, tally{counts: map[string]int{current: 1}})
	require.Equal(t, engine.StatusViolation, got.Status)
	require.Equal(t, 1, got.NewCount)
	require.Equal(t, 1, got.StaleCount)
	require.Equal(t, []engine.Site{{Label: "lib", Count: 1}}, got.Sites[:1])
	require.Contains(t, got.Detail, legacy)
}

// acceptRecordedInventory runs the canonical scan fixture against a temporary
// allowlist, first empty and then populated with the fixture's measured rows.
func acceptRecordedInventory(t *testing.T, b bindings, p *engine.Truss, found tally) {
	t.Helper()
	b.root = t.TempDir()
	file := filepath.Join(b.root, p.Baseline)
	require.NoError(t, os.MkdirAll(filepath.Dir(file), privateDirMode))
	require.NoError(t, os.WriteFile(file, nil, privateFileMode))
	open := b.judge(engine.KindAudit, p.ID, found)
	require.Equal(t, found.total(), open.NewCount)
	require.Equal(t, engine.StatusViolation, open.Status)
	require.NoError(t, os.WriteFile(file, []byte(engine.FormatBaseline("", engine.BaselineOf(found.counts))), privateFileMode))
	recorded := b.judge(engine.KindAudit, p.ID, found)
	require.Equal(t, engine.StatusPass, recorded.Status)
	require.Equal(t, found.total(), recorded.RecordedCount)
}

// TestMapRendersRecordedImports checks the report and its embedded audit
// through the CLI against a module with one known edge and a review truss.
func TestMapRendersRecordedImports(t *testing.T) {
	root := t.TempDir()
	const reportFile = "report.html"
	const edgeID = "go.architecture.declared-import-edges"
	reg := builtinRegistry(t)
	edge := *trussByID(reg, edgeID)
	edge.Baseline = "imports.txt"
	reg.Trusses = []engine.Truss{edge, *trussByID(reg, "go.review.generation-residue")}
	data, err := yaml.Marshal(reg)
	require.NoError(t, err)
	for _, file := range []struct{ name, content string }{
		{testRegistryFile, string(data)}, {moduleManifestFile, "module example.test/map\n\ngo 1.24\n"},
		{"lib.go", "package lib\nimport _ \"example.test/map/child\"\n"}, {"child/child.go", "package child\n"},
	} {
		dest := filepath.Join(root, file.name)
		require.NoError(t, os.MkdirAll(filepath.Dir(dest), privateDirMode))
		require.NoError(t, os.WriteFile(dest, []byte(file.content), privateFileMode))
	}
	var stdout, stderr bytes.Buffer
	args := []string{flagRoot, root, flagRegistry, testRegistryFile, flagOut, reportFile}
	for _, tc := range []struct {
		baseline        string
		count, recorded int
		status          engine.OutcomeStatus
	}{
		{"1 . -> child\n", 0, 1, engine.StatusPass}, {"", 1, 0, engine.StatusViolation},
	} {
		require.NoError(t, os.WriteFile(filepath.Join(root, edge.Baseline), []byte(tc.baseline), privateFileMode))
		require.Zerof(t, mapCmdWithConfig(t.Context(), &stdout, &stderr, args, testProcessConfig()), "%s", stderr.String())
		contents, err := os.ReadFile(filepath.Join(root, reportFile))
		require.NoError(t, err)
		html := string(contents)
		require.Contains(t, html, `data-status="Review required"`)
		require.Contains(t, html, `id="heat-zoom"`)
		require.Contains(t, html, `id="graph-zoom"`)
		require.Contains(t, html, `<script type="application/json" id="map-data">`)
		_, payload, ok := strings.Cut(html, `<script type="application/json" id="audit">`)
		require.True(t, ok)
		payload, _, ok = strings.Cut(payload, "</script>")
		require.True(t, ok)
		var result engine.Result
		require.NoError(t, json.Unmarshal([]byte(payload), &result))
		require.Len(t, result.Outcomes, 1)
		got := result.Outcomes[0]
		require.Equal(t, tc.status, got.Status)
		require.Equal(t, tc.count, got.NewCount)
		require.Equal(t, tc.recorded, got.RecordedCount)
	}
}

func TestBuildMapDataListsPackagesAndFiles(t *testing.T) {
	const (
		rootDir   = "."
		childDir  = "child"
		libFile   = "lib.go"
		extraFile = "extra.go"
		childFile = "child.go"
	)
	page := mapPage{
		Graph: scan.DependencyGraph{
			Module: "example.test/map",
			Packages: []scan.PackageDependencies{
				{Directory: rootDir, Imports: []string{childDir}},
				{Directory: childDir},
			},
		},
		Structure: map[string]typed.PackageStructure{
			rootDir:  {Files: []typed.FileStructure{{Name: libFile, Lines: 12}, {Name: extraFile, Lines: 3}}},
			childDir: {Files: []typed.FileStructure{{Name: childFile, Lines: 5}}},
		},
	}
	page.buildMapData()
	require.Equal(t, "example.test/map", page.MapData.Module)
	require.Equal(t, []mapPackage{
		{Dir: rootDir, Imports: []string{childDir}, Files: []mapFile{{Name: libFile, Lines: 12}, {Name: extraFile, Lines: 3}}},
		{Dir: childDir, Files: []mapFile{{Name: childFile, Lines: 5}}},
	}, page.MapData.Packages)
}

func TestMapHighlightsMeasurementGaps(t *testing.T) {
	page := mapPage{
		Audit:    &engine.Result{},
		NotRun:   []detailGroup{{Detail: "dependency unavailable", IDs: []engine.Code{"go.types.named-identifiers", "go.types.named-map-keys"}}},
		Excluded: []detailGroup{{Detail: "coverage profile missing", IDs: []engine.Code{"go.testing.package-coverage-target"}}},
	}
	file := filepath.Join(t.TempDir(), "map.html")
	require.NoError(t, page.write(file))
	content, err := os.ReadFile(file)
	require.NoError(t, err)
	html := string(content)
	require.Contains(t, html, "Measurement gaps")
	require.Contains(t, html, "dependency unavailable")
	require.Contains(t, html, `href="#go.types.named-identifiers"`)
	require.Contains(t, html, `href="#go.types.named-map-keys"`)
	require.Contains(t, html, "coverage profile missing")
	require.Contains(t, html, "go list -deps ./...")
}

func TestMapReportsIncompleteWorker(t *testing.T) {
	t.Setenv("GOPROXY", "off")
	t.Setenv("GOWORK", "off")
	root := t.TempDir()
	reg := builtinRegistry(t)
	reg.Trusses = []engine.Truss{*trussByID(reg, "go.types.named-identifiers"), *trussByID(reg, "go.types.named-map-keys")}
	data, err := yaml.Marshal(reg)
	require.NoError(t, err)
	for name, content := range map[string]string{
		testRegistryFile:   string(data),
		moduleManifestFile: "module example.test/broken\n\ngo 1.24\n\nrequire example.invalid/missing v1.0.0\n",
		"broken.go":        "package broken\nimport _ \"example.invalid/missing\"\n",
	} {
		file := filepath.Join(root, name)
		require.NoError(t, os.MkdirAll(filepath.Dir(file), privateDirMode))
		require.NoError(t, os.WriteFile(file, []byte(content), privateFileMode))
	}
	var stdout, stderr bytes.Buffer
	status := mapCmdWithConfig(t.Context(), &stdout, &stderr, []string{flagRoot, root, flagRegistry, testRegistryFile, flagOut, "report.html"}, testProcessConfig())
	require.Equal(t, 1, status)
	require.Contains(t, stdout.String(), "2 not run, 0 excluded")
	require.Contains(t, stdout.String(), "Measurement gaps")
	content, err := os.ReadFile(filepath.Join(root, "report.html"))
	require.NoError(t, err)
	beforeRules, _, ok := strings.Cut(string(content), `<section id="trusses">`)
	require.True(t, ok)
	require.Contains(t, beforeRules, "missing go.sum entry")
	require.Contains(t, beforeRules, `href="#go.types.named-identifiers"`)
	require.Contains(t, beforeRules, `href="#go.types.named-map-keys"`)
}

func TestMapCoverageGenerationAndOptOut(t *testing.T) {
	root := t.TempDir()
	reg := builtinRegistry(t)
	reg.Trusses = []engine.Truss{*trussByID(reg, testCoverageTarget), *trussByID(reg, "go.architecture.typed-store-access")}
	data, err := yaml.Marshal(reg)
	require.NoError(t, err)
	for name, content := range map[string]string{
		testRegistryFile:   string(data),
		moduleManifestFile: "module example.test/mapcoverage\n\ngo 1.24\n",
		"lib.go":           "package lib\nfunc Value() int { return 42 }\n",
		"lib_test.go":      "package lib\nimport \"testing\"\nfunc TestValue(t *testing.T) { if Value() != 42 { t.Fatal(\"bad\") } }\n",
	} {
		file := filepath.Join(root, name)
		require.NoError(t, os.MkdirAll(filepath.Dir(file), privateDirMode))
		require.NoError(t, os.WriteFile(file, []byte(content), privateFileMode))
	}
	args := []string{flagRoot, root, flagRegistry, testRegistryFile, flagOut, "report.html"}
	var stdout, stderr bytes.Buffer
	require.Zerof(t, mapCmdWithConfig(t.Context(), &stdout, &stderr, args, testProcessConfig()), "%s", stderr.String())
	html, err := os.ReadFile(filepath.Join(root, "report.html"))
	require.NoError(t, err)
	require.Contains(t, string(html), "Generated by go test -coverprofile")
	require.Contains(t, string(html), `"generated":true`)
	require.Contains(t, string(html), `"complete":true`)
	_, err = os.Stat(filepath.Join(root, coverageDefault))
	require.ErrorIs(t, err, os.ErrNotExist)

	stdout.Reset()
	stderr.Reset()
	require.Zero(t, mapCmdWithConfig(t.Context(), &stdout, &stderr, append(args, "--generate-coverage=false"), testProcessConfig()))
	html, err = os.ReadFile(filepath.Join(root, "report.html"))
	require.NoError(t, err)
	require.Contains(t, string(html), "it needs a coverage profile")
	require.NotContains(t, string(html), `"generated":true`)

	require.NoError(t, os.WriteFile(filepath.Join(root, "lib_test.go"), []byte("package lib\nimport \"testing\"\nfunc TestValue(t *testing.T) { t.Fatal(\"intentional failure\") }\n"), privateFileMode))
	stdout.Reset()
	stderr.Reset()
	require.Equal(t, 1, mapCmdWithConfig(t.Context(), &stdout, &stderr, args, testProcessConfig()))
	html, err = os.ReadFile(filepath.Join(root, "report.html"))
	require.NoError(t, err)
	require.Contains(t, string(html), "coverage generation failed")
	require.Contains(t, string(html), "intentional failure")
	require.NotContains(t, string(html), `"generated":true`)
}

func TestMapUncuratedPreviewsKeepAuditExcluded(t *testing.T) {
	root := t.TempDir()
	for name, content := range map[string]string{
		moduleManifestFile: "module example.test/preview\n\ngo 1.24\n",
		"lib.go":           "package lib\nimport _ \"example.test/preview/child\"\nfunc F() { go func() {}() }\n",
		"child/child.go":   "package child\n",
	} {
		file := filepath.Join(root, name)
		require.NoError(t, os.MkdirAll(filepath.Dir(file), privateDirMode))
		require.NoError(t, os.WriteFile(file, []byte(content), privateFileMode))
	}
	reg := builtinRegistry(t)
	tree, err := scan.Scan(root, "")
	require.NoError(t, err)
	page := mapPage{Audit: &engine.Result{Excluded: []engine.Exclusion{
		{TrussCode: "go.architecture.declared-import-edges", Reason: "missing allowlist"},
		{TrussCode: "go.architecture.layered-imports", Reason: "missing layer rule"},
		{TrussCode: "go.concurrency.owned-goroutines", Reason: "foreign scope"},
		{TrussCode: "go.governance.record-suppressions", Reason: "missing allowlist"},
	}}}
	page.collectRules(root, reg, nil)
	page.collectPreviews(newBindings(root, reg), true, tree)
	byCode := map[engine.Code]mapPreview{}
	for _, preview := range page.Previews {
		byCode[preview.Code] = preview
	}
	require.Equal(t, 1, byCode["go.architecture.declared-import-edges"].Count)
	require.Equal(t, 1, byCode["go.architecture.layered-imports"].Count)
	require.Equal(t, 1, byCode["go.concurrency.owned-goroutines"].Count)
	require.Zero(t, byCode["go.governance.record-suppressions"].Count)
	require.Empty(t, page.Audit.Outcomes)
	require.Len(t, page.Audit.Excluded, 4)
	for _, rule := range page.Rules {
		if _, ok := byCode[rule.ID]; ok {
			require.Equal(t, "Not measured", rule.Status)
			require.NotNil(t, rule.Preview)
		}
	}
}
