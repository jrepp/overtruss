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
