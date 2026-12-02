package scan

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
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
