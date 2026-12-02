package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCoverageFindingsFilterReportsWhatWasMeasured(t *testing.T) {
	root := newCoverageProject(t)
	writeCoverageFile(t, root, moduleManifestFile, "module example.test/coverage-scope // local module\n\ngo 1.27\n")
	writeCoverageFile(t, root, "unrelated/broken.go", "package broken {{{\n")
	writeCoverageFile(t, root, "pkg/covered/sub/work.go", "package sub\nfunc Work() {}\n")
	writeCoverageFile(t, root, "sample.out", "mode: set\n"+
		"example.test/coverage-scope/pkg/covered/covered.go:2.1,2.2 1 1\n"+
		"example.test/coverage-scope/pkg/covered/sub/work.go:2.1,2.2 1 0\n")
	t.Setenv("PATH", "")
	missing := "pkg/uncovered"
	sub := "pkg/covered/sub"
	file := filepath.Join(root, "pkg", "covered", "covered.go")
	for _, tc := range []struct {
		name   string
		paths  []string
		code   int
		output string
	}{
		{"missing package", []string{missing}, 2, ""},
		{"root does not mask a missing package", []string{".", missing}, 2, ""},
		{"file selects its measured package", []string{file}, 0, ""},
		{"directory includes descendant shortfall once", []string{testCoveragePackage, sub}, 0,
			"pkg/covered/sub: 0% of 1 statements covered, target 70%\n"},
		{"file selects its package shortfall", []string{sub + "/work.go"}, 0,
			"pkg/covered/sub: 0% of 1 statements covered, target 70%\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			args := append([]string{flagRoot, root, flagCoverage, "sample.out", testCovTruss}, tc.paths...)
			code := findingsCmd(t.Context(), &stdout, &stderr, args)
			require.Equal(t, tc.code, code, stderr.String())
			require.Equal(t, tc.output, stdout.String())
			if tc.code == 2 {
				require.Contains(t, stderr.String(), "no package data for")
				require.Contains(t, stderr.String(), missing)
			} else {
				require.Contains(t, stderr.String(), "in the requested scope")
			}
		})
	}
}

func runCoverageFindings(t *testing.T, root, profile string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := findingsCmd(t.Context(), &stdout, &stderr, []string{
		flagRoot, root, flagRegistry, registryDefault, flagCoverage, profile, testCovTruss,
	})
	return code, stdout.String(), stderr.String()
}

func TestCoverageFindingsSummaryNamesPackageShortfallsAndProfileScope(t *testing.T) {
	root := newCoverageProject(t)
	profile := filepath.Base(writeCoverageProfile(t, root, "partial.out", "./pkg/partial"))
	code, stdout, stderr := runCoverageFindings(t, root, profile)
	require.Zero(t, code, stderr)
	require.Contains(t, stdout, "pkg/partial: 50% of 2 statements covered, target 70%")
	require.Contains(t, stderr, "1 package(s) below target; profile represents 1 package(s)")
	require.NotContains(t, stderr, "finding line(s)")

	var scopedOut, scopedErr bytes.Buffer
	code = findingsCmd(t.Context(), &scopedOut, &scopedErr, []string{
		flagRoot, root, flagRegistry, registryDefault, flagCoverage, profile, testCovTruss, "pkg/partial",
	})
	require.Zero(t, code, scopedErr.String())
	require.Contains(t, scopedOut.String(), "pkg/partial: 50% of 2 statements covered")
	require.Contains(t, scopedErr.String(), "profile represents 1 package(s) in the requested scope")
}

func TestCoverageFindingsRejectsHeaderOnlyProfileAsUnavailable(t *testing.T) {
	root := newCoverageProject(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, "empty.out"), []byte("mode: set\n"), privateFileMode))
	code, stdout, stderr := runCoverageFindings(t, root, "empty.out")
	require.Equal(t, 2, code)
	require.Empty(t, stdout)
	require.Contains(t, stderr, "findings unavailable")
	require.Contains(t, stderr, "coverage profile contains no package data")
	require.Contains(t, stderr, "go test -coverprofile=empty.out ./...")
}

func TestCoverageFindingsPreservesZeroStatementPackageEvidence(t *testing.T) {
	root := newCoverageProject(t)
	profile := "mode: set\nexample.test/coverage-scope/pkg/declarations/types.go:1.1,1.2 0 0\n"
	require.NoError(t, os.WriteFile(filepath.Join(root, "zero-statements.out"), []byte(profile), privateFileMode))
	code, stdout, stderr := runCoverageFindings(t, root, "zero-statements.out")
	require.Zero(t, code, stderr)
	require.Empty(t, stdout)
	require.Contains(t, stderr, "0 package(s) below target; profile represents 1 package(s)")
	require.NotContains(t, stderr, "findings unavailable")
}
