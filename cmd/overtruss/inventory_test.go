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
	"github.com/jrepp/overtruss/internal/trussmap"
	"github.com/jrepp/overtruss/truss"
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

// slotJSON returns the text of the script element a page opens with open.
func slotJSON(t *testing.T, html, open string) string {
	t.Helper()
	_, payload, ok := strings.Cut(html, open)
	require.Truef(t, ok, "the page has no %s", open)
	payload, _, ok = strings.Cut(payload, slotClose)
	require.True(t, ok)
	return payload
}

// pageBundle decodes the bundle a written map page carries.
func pageBundle(t *testing.T, file string) trussmap.Bundle {
	t.Helper()
	content, err := os.ReadFile(file)
	require.NoError(t, err)
	var bundle trussmap.Bundle
	require.NoError(t, json.Unmarshal([]byte(slotJSON(t, string(content), bundleSlot)), &bundle))
	return bundle
}

// TestMapRendersRecordedImports checks the page and its embedded bundle
// through the CLI against a module with one known edge and a review truss.
func TestMapRendersRecordedImports(t *testing.T) {
	root := t.TempDir()
	const reportFile = "report.html"
	const edgeID = "go.architecture.declared-import-edges"
	const reviewID = "go.review.generation-residue"
	reg := builtinRegistry(t)
	edge := *trussByID(reg, edgeID)
	edge.Baseline = "imports.txt"
	reg.Trusses = []engine.Truss{edge, *trussByID(reg, reviewID)}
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
		require.Contains(t, html, `id="heat-zoom"`, "the static viewer is in the page")
		require.Contains(t, html, `id="graph-zoom"`)
		require.NotContains(t, html, `id="map-data"`, "the old server-rendered blobs are gone")
		var bundle trussmap.Bundle
		require.NoError(t, json.Unmarshal([]byte(slotJSON(t, html, bundleSlot)), &bundle))
		require.Equal(t, trussmap.Schema, bundle.Schema)
		require.Len(t, bundle.Catalog, 2)
		require.Equal(t, engine.ModeReview, bundle.Catalog[1].Mode)
		require.Len(t, bundle.Result.Outcomes, 1, "the review truss has no outcome, which the page shows as Review required")
		got := bundle.Result.Outcomes[0]
		require.Equal(t, tc.status, got.Status)
		require.Equal(t, tc.count, got.NewCount)
		require.Equal(t, tc.recorded, got.RecordedCount)
		var manual string
		require.NoError(t, json.Unmarshal([]byte(slotJSON(t, html, manualSlot)), &manual))
		require.Equal(t, string(truss.Manual()), manual)
	}
}

// TestRenderMapKeepsBundleTextInsideItsSlot checks that a finding or a
// manual that names the end of a script element cannot break out of the slot.
func TestRenderMapKeepsBundleTextInsideItsSlot(t *testing.T) {
	const hostile = "</script><script>alert(1)</script><!--"
	bundle := trussmap.Bundle{
		Schema: trussmap.Schema, Project: hostile, Result: &engine.Result{},
		Occurrences: []trussmap.Occurrence{{TrussCode: "go.review.example", Path: "a.go", Text: hostile}},
	}
	page, err := trussmap.Render(bundle, []byte(hostile))
	require.NoError(t, err)
	html := string(page)
	require.Equal(t, strings.Count(string(truss.MapPage()), slotClose), strings.Count(html, slotClose),
		"bundle text added a closing script tag")
	require.NotContains(t, html, hostile)
	var got trussmap.Bundle
	require.NoError(t, json.Unmarshal([]byte(slotJSON(t, html, bundleSlot)), &got))
	require.Equal(t, hostile, got.Occurrences[0].Text)
	var manual string
	require.NoError(t, json.Unmarshal([]byte(slotJSON(t, html, manualSlot)), &manual))
	require.Equal(t, hostile, manual)
}

// TestBundleListsUnitsFilesAndEdges checks the graph and file facts the
// viewer draws from: unit order, edges, and each unit's files with lines.
func TestBundleListsUnitsFilesAndEdges(t *testing.T) {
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
	bundle := page.bundle()
	require.Equal(t, "example.test/map", bundle.Project)
	require.Equal(t, []trussmap.Unit{
		{ID: rootDir, Group: rootDir, DependsOn: []string{childDir}, Files: []trussmap.File{{Path: libFile, Lines: 12}, {Path: extraFile, Lines: 3}}},
		{ID: childDir, Group: childDir, DependsOn: []string{}, Files: []trussmap.File{{Path: childDir + "/" + childFile, Lines: 5}}},
	}, bundle.Units)
}

// outcomeOf returns a bundle's outcome for one truss.
func outcomeOf(t *testing.T, bundle trussmap.Bundle, code engine.Code) engine.TrussOutcome {
	t.Helper()
	for _, outcome := range bundle.Result.Outcomes {
		if outcome.TrussCode == code {
			return outcome
		}
	}
	require.Failf(t, "no outcome", "%s", code)
	return engine.TrussOutcome{}
}

// TestMapBundleCarriesMeasurementGaps checks that the checks which did not
// run, the exclusions and the Go advice for them reach the page as bundle
// data, and that the shared viewer holds no Go wording of its own.
func TestMapBundleCarriesMeasurementGaps(t *testing.T) {
	page := mapPage{Audit: &engine.Result{
		Outcomes: []engine.TrussOutcome{
			{TrussCode: "go.types.named-identifiers", Status: engine.StatusNotRun, Detail: "dependency unavailable"},
			{TrussCode: "go.types.named-map-keys", Status: engine.StatusNotRun, Detail: "dependency unavailable"},
		},
		Excluded: []engine.Exclusion{{TrussCode: "go.testing.package-coverage-target", Reason: "coverage profile missing"}},
	}}
	file := filepath.Join(t.TempDir(), "map.html")
	require.NoError(t, writeMapPageForTest(file, page.bundle()))
	bundle := pageBundle(t, file)
	require.Len(t, bundle.Result.Outcomes, 2)
	require.Equal(t, engine.StatusNotRun, bundle.Result.Outcomes[1].Status)
	require.Equal(t, "dependency unavailable", bundle.Result.Outcomes[1].Detail)
	require.Equal(t, []engine.Exclusion{{TrussCode: "go.testing.package-coverage-target", Reason: "coverage profile missing"}}, bundle.Result.Excluded)
	require.Contains(t, bundle.Vocabulary.NotRunHint, "go list -deps ./...")
	require.Contains(t, bundle.Vocabulary.NotRunHint, "GOPROXY")
	require.NotContains(t, string(truss.MapPage()), "go list")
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
	require.Contains(t, stdout.String(), "2 trusses, 0 with findings, 0 clean, 2 not run, 0 excluded")
	require.Contains(t, stdout.String(), "Measurement gaps")
	bundle := pageBundle(t, filepath.Join(root, "report.html"))
	require.Len(t, bundle.Result.Outcomes, 2)
	for i, code := range []engine.Code{"go.types.named-identifiers", "go.types.named-map-keys"} {
		require.Equal(t, code, bundle.Result.Outcomes[i].TrussCode)
		require.Equal(t, engine.StatusNotRun, bundle.Result.Outcomes[i].Status)
		require.Contains(t, bundle.Result.Outcomes[i].Detail, "missing go.sum entry")
	}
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
	require.Contains(t, stdout.String(), "2 trusses, 0 with findings, 2 clean, 0 not run, 0 excluded")
	page := filepath.Join(root, "report.html")
	bundle := pageBundle(t, page)
	require.Contains(t, bundle.CoverageSource, "Generated by go test -coverprofile")
	scope := outcomeOf(t, bundle, testCoverageTarget).CoverageScope
	require.NotNil(t, scope)
	require.True(t, scope.Generated)
	require.True(t, scope.Complete)
	_, err = os.Stat(filepath.Join(root, coverageDefault))
	require.ErrorIs(t, err, os.ErrNotExist)

	stdout.Reset()
	stderr.Reset()
	require.Zero(t, mapCmdWithConfig(t.Context(), &stdout, &stderr, append(args, "--generate-coverage=false"), testProcessConfig()))
	bundle = pageBundle(t, page)
	require.Empty(t, bundle.CoverageSource)
	require.Len(t, bundle.Result.Excluded, 1)
	require.Equal(t, engine.Code(testCoverageTarget), bundle.Result.Excluded[0].TrussCode)
	require.Contains(t, bundle.Result.Excluded[0].Reason, "it needs a coverage profile")

	require.NoError(t, os.WriteFile(filepath.Join(root, "lib_test.go"), []byte("package lib\nimport \"testing\"\nfunc TestValue(t *testing.T) { t.Fatal(\"intentional failure\") }\n"), privateFileMode))
	stdout.Reset()
	stderr.Reset()
	require.Equal(t, 1, mapCmdWithConfig(t.Context(), &stdout, &stderr, args, testProcessConfig()))
	bundle = pageBundle(t, page)
	require.Empty(t, bundle.CoverageSource)
	require.Contains(t, bundle.CoverageNote, "coverage generation failed")
	require.Contains(t, bundle.CoverageNote, "intentional failure")
	require.Len(t, bundle.Result.Excluded, 1)
	require.Contains(t, bundle.Result.Excluded[0].Reason, "intentional failure")
}

func TestMapPartialCoverageDegradesVisiblyWhenSomePackagesFail(t *testing.T) {
	root := t.TempDir()
	reg := builtinRegistry(t)
	reg.Trusses = []engine.Truss{*trussByID(reg, testCoverageTarget)}
	data, err := yaml.Marshal(reg)
	require.NoError(t, err)
	for name, content := range map[string]string{
		moduleManifestFile:   "module example.test/partialcov\n\ngo 1.24\n",
		testRegistryFile:     string(data),
		"okpkg/ok.go":        "package okpkg\n\nfunc Value() int { return 1 }\n",
		"okpkg/ok_test.go":   "package okpkg\n\nimport \"testing\"\n\nfunc TestValue(t *testing.T) { if Value() != 1 { t.Fatal() } }\n",
		"badpkg/bad.go":      "package badpkg\n\nfunc Value() int { return 2 }\n",
		"badpkg/bad_test.go": "package badpkg\n\nimport \"testing\"\n\nfunc TestValue(t *testing.T) { t.Fatal(\"boom\") }\n",
	} {
		file := filepath.Join(root, name)
		require.NoError(t, os.MkdirAll(filepath.Dir(file), privateDirMode))
		require.NoError(t, os.WriteFile(file, []byte(content), privateFileMode))
	}
	args := []string{flagRoot, root, flagRegistry, testRegistryFile, flagOut, "report.html"}
	var stdout, stderr bytes.Buffer
	require.Equal(t, 1, mapCmdWithConfig(t.Context(), &stdout, &stderr, args, testProcessConfig()))
	bundle := pageBundle(t, filepath.Join(root, "report.html"))
	require.Contains(t, bundle.CoverageSource, "partial: 1 package(s) failed tests or build")
	require.Contains(t, bundle.CoverageNote, "partial coverage: 1 package(s) failed tests or build")
	require.Contains(t, bundle.CoverageNote, "example.test/partialcov/badpkg")
	require.Empty(t, bundle.Result.Excluded)
	scope := outcomeOf(t, bundle, testCoverageTarget).CoverageScope
	require.NotNil(t, scope)
	require.True(t, scope.Generated)
	require.False(t, scope.Complete)
	require.Contains(t, scope.Packages, "example.test/partialcov/okpkg")
	require.Contains(t, scope.Missing, "example.test/partialcov/badpkg")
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
	bundle := page.bundle()
	require.Len(t, bundle.Previews, len(byCode))
	catalog := map[engine.Code]bool{}
	for _, entry := range bundle.Catalog {
		catalog[entry.Code] = true
	}
	for _, preview := range bundle.Previews {
		require.Truef(t, catalog[preview.TrussCode], "%s is not in the catalog", preview.TrussCode)
		require.NotEmpty(t, preview.Label)
		require.NotEmpty(t, preview.Detail)
		require.Len(t, preview.Lines, len(byCode[preview.TrussCode].Lines))
		require.Equal(t, byCode[preview.TrussCode].Count > 0, len(preview.Lines) > 0)
	}
}

// The viewer's slots, as a producer fills them.
const (
	bundleSlot = `<script type="application/json" id="overtruss-map">`
	manualSlot = `<script type="application/json" id="overtruss-manual">`
	slotClose  = `</script>`
)

// writeMapPageForTest renders a bundle with the manual into file.
func writeMapPageForTest(file string, bundle trussmap.Bundle) error {
	page, err := trussmap.Render(bundle, truss.Manual())
	if err != nil {
		return err
	}
	return trussmap.WritePage(file, page)
}

func TestAuditOnANonGoRootLeavesTheGoTrussesOut(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, cargoManifestFile), []byte("[workspace]\nresolver = \"2\"\n"), privateFileMode))
	var stdout, stderr bytes.Buffer
	status := auditCmd(t.Context(), &stdout, &stderr, []string{flagRoot, root})
	require.Equal(t, 0, status, "stderr: %s", stderr.String())
	require.NotContains(t, stderr.String(), "worker", "a non-Go root must not run the Go workers")
	out := stdout.String()
	require.Contains(t, out, "0 audited")
	require.Contains(t, out, noGoModuleReason)
	require.Contains(t, out, "overtruss-rust audit")
	require.NotContains(t, out, "NOT RUN", "an inapplicable truss is not a failed worker")
}

func TestAuditOnANonGoRootWithoutCargoHasNoRustHint(t *testing.T) {
	root := t.TempDir()
	var stdout, stderr bytes.Buffer
	status := auditCmd(t.Context(), &stdout, &stderr, []string{flagRoot, root})
	require.Equal(t, 0, status, "stderr: %s", stderr.String())
	out := stdout.String()
	require.Contains(t, out, noGoModuleReason)
	require.NotContains(t, out, "overtruss-rust")
}
