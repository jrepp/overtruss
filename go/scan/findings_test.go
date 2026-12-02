package scan

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/jrepp/overtruss/internal/limits"
)

func TestFindingsPairSiteRowsWithSourcePaths(t *testing.T) {
	tr := &Tree{Files: map[string]FileFacts{
		testPackageAGo: {Lines: map[string][]int{countPanic: {4}, countGo: {2}}},
	}}
	got, err := tr.Findings("panics", nil)
	require.NoError(t, err)
	require.Equal(t, []Finding{{Path: testPackageAGo, Text: testPackageAGo + ":4 panic"}}, got)

	got, err = tr.Findings("go-statements", nil)
	require.NoError(t, err)
	require.Equal(t, []Finding{{Path: testPackageAGo, Text: testPackageAGo + ":2 go statement"}}, got)
}

func TestFindingsPackageFilesPathIsDirectory(t *testing.T) {
	files := make(map[string]FileFacts, PackageFileLimit+1)
	for n := range PackageFileLimit + 1 {
		files[fmt.Sprintf("large/part%02d.go", n)] = FileFacts{}
	}
	tr := &Tree{Files: files}
	got, err := tr.Findings("package-files", []string{"large/"})
	require.NoError(t, err)
	require.Equal(t, []Finding{{Path: "large", Text: fmt.Sprintf("large (%d)", PackageFileLimit+1)}}, got)
}

func TestProjectPackageFileLimitAndPathOverride(t *testing.T) {
	files := map[string]FileFacts{}
	for n := range 4 {
		files[fmt.Sprintf("alpha/f%02d.go", n)] = FileFacts{}
		files[fmt.Sprintf("internal/beta/f%02d.go", n)] = FileFacts{}
		files[fmt.Sprintf("internal/beta/child/f%02d.go", n)] = FileFacts{}
		files[fmt.Sprintf("internal/betagamma/f%02d.go", n)] = FileFacts{}
	}
	tr := &Tree{Files: files}
	configured := limits.Config{PackageFiles: 3, Paths: []limits.PathConfig{{
		Path: "internal/beta/", PathConfigValues: limits.PathConfigValues{PackageFiles: 4},
	}}}
	got, err := tr.FindingsWithLimits("package-files", nil, configured)
	require.NoError(t, err)
	require.Equal(t, []Finding{{Path: "alpha", Text: "alpha (4)"}, {Path: "internal/betagamma", Text: "internal/betagamma (4)"}}, got)

	configured.Paths[0].PackageFiles = 2
	got, err = tr.FindingsWithLimits("package-files", nil, configured)
	require.NoError(t, err)
	require.Equal(t, []Finding{
		{Path: "alpha", Text: "alpha (4)"},
		{Path: "internal/beta", Text: "internal/beta (4)"},
		{Path: "internal/beta/child", Text: "internal/beta/child (4)"},
		{Path: "internal/betagamma", Text: "internal/betagamma (4)"},
	}, got)
}

func TestProjectRepeatedCaseThresholdAndPathOverride(t *testing.T) {
	tr := &Tree{Files: map[string]FileFacts{
		"internal/pkg/pkg_test.go": {RepeatedCases: []RepeatedCaseFact{{Line: 9, Calls: 3}}},
	}}
	configured := limits.Config{TableTestCases: 4}
	got, err := tr.FindingsWithLimits("table-tests", nil, configured)
	require.NoError(t, err)
	require.Empty(t, got)
	configured.Paths = []limits.PathConfig{{Path: "internal/", PathConfigValues: limits.PathConfigValues{TableTestCases: 3}}}
	got, err = tr.FindingsWithLimits("table-tests", nil, configured)
	require.NoError(t, err)
	require.Equal(t, []Finding{{Path: "internal/pkg/pkg_test.go", Text: "internal/pkg/pkg_test.go:9 test repeats one call with literal inputs; make the cases a table"}}, got)
}

func TestFindingsImportEdgePathIsImporter(t *testing.T) {
	tr := &Tree{
		Module: "example.test/m",
		Files: map[string]FileFacts{
			testAppMainGo:             {Imports: []string{"example.test/m/internal/lib"}},
			"internal/lib/lib.go":     {},
			"internal/other/other.go": {Imports: []string{"example.test/m/internal/lib"}},
		},
	}
	got, err := tr.Findings(checkImportEdges, []string{testAppDir + "/"})
	require.NoError(t, err)
	require.Equal(t, []Finding{{Path: testAppDir, Text: testAppDir + " -> internal/lib (1)"}}, got)

	sites, err := tr.Findings("import-edges", nil)
	require.NoError(t, err)
	require.Equal(t, []string{
		"cmd/app -> internal/lib (1)",
		"internal/other -> internal/lib (1)",
	}, FindingTexts(sites))
}

func TestFindingsValidatesCheckAndInclude(t *testing.T) {
	tr := &Tree{Files: map[string]FileFacts{}}
	_, err := tr.Findings("unknown", nil)
	require.ErrorContains(t, err, "unknown check")
	_, err = tr.Findings("panics", []string{"[broken"})
	require.ErrorContains(t, err, "include pattern")
}
