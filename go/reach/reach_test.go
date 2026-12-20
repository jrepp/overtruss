package reach

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

const (
	repoRoot = "../.."
	progDir  = "go/reach/testdata/prog"
)

// wanted reads the "// want <marker>" comments of the program's files.
func wanted(t *testing.T, markers ...string) []string {
	t.Helper()
	var out []string
	require.NoError(t, filepath.WalkDir(filepath.Join(repoRoot, progDir), func(file string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		fh, err := os.Open(file)
		if err != nil {
			return err
		}
		defer func() { _ = fh.Close() }()
		rel, err := filepath.Rel(repoRoot, file)
		if err != nil {
			return err
		}
		sc := bufio.NewScanner(fh)
		for line := 1; sc.Scan(); line++ {
			if _, marker, ok := strings.Cut(sc.Text(), "// want "); ok {
				for _, m := range markers {
					if strings.TrimSpace(marker) == m {
						out = append(out, fmt.Sprintf("%s:%d", filepath.ToSlash(rel), line))
					}
				}
			}
		}
		return sc.Err()
	}))
	sort.Strings(out)
	return out
}

// analyze treats the fixture’s hidden package and internal packages as private.
func analyze(t *testing.T, pattern string) Report {
	t.Helper()
	report, err := Analyze(t.Context(), repoRoot, []string{pattern}, Options{
		Public: func(pkgPath string) bool {
			return !strings.HasSuffix(pkgPath, "/hidden") && !strings.Contains(pkgPath, "/internal/")
		},
	})
	require.NoError(t, err)
	return report
}

func sites(findings []Finding, keep func(Finding) bool) []string {
	out := []string{}
	for _, f := range findings {
		if keep(f) {
			out = append(out, fmt.Sprintf("%s:%d", f.File, f.Line))
		}
	}
	sort.Strings(out)
	return out
}

// A function is reached by a direct call, a dynamic call on a type the
// program builds, an instance of a generic, or by being public API or
// called from it. Everything else declared is reported; a marker method
// and test code are not. Public API no test reaches is reported apart.
func TestAnalyzeReportsExactlyTheMarkedFunctions(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("the go command is not on PATH")
	}
	report := analyze(t, "./"+progDir+"/...")
	all := func(Finding) bool { return true }
	require.Equal(t, wanted(t, "unreachable", "unreachable-tested"), sites(report.Unreachable, all))
	require.Equal(t, wanted(t, "unreachable-tested"), sites(report.Unreachable, func(f Finding) bool { return f.Tested }),
		"a dead function a test still calls is marked")
	require.Equal(t, wanted(t, "untested"), sites(report.Untested, all))

	names := []string{}
	for _, f := range report.Unreachable {
		names = append(names, f.Func)
	}
	require.NotContains(t, names, "UsedByTest", "a helper reached from tests is test infrastructure when its internal package has no product import path")
	require.Contains(t, names, "Abandoned", "an unused helper in a test-only package remains unreachable")
	require.Contains(t, names, "CalledByOwnTestOnly", "same-package tests do not make the package itself test infrastructure")
	require.Contains(t, names, "CalledByExternalTestOnly", "an external test of the package does not reclassify the package itself")
	require.NotContains(t, names, "private.Exported", "an exported alias makes the private receiver method public API")
	apiNames := make([]string, 0, len(report.Untested))
	for _, f := range report.Untested {
		apiNames = append(apiNames, f.Func)
	}
	require.Contains(t, apiNames, "private.Exported", "a method is named with its receiver")
}

// A library has no main package: its public API is where it starts.
func TestAnalyzeStartsALibraryFromItsAPI(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("the go command is not on PATH")
	}
	report := analyze(t, "./"+progDir+"/lib")
	require.Len(t, report.Unreachable, 3, "abandoned functions and testAliasPrivate.HiddenAliasMethod; test-only packages still report unused functions")
	require.Len(t, report.Untested, 6, "Square.Area, Max, Offered and methods exposed by aliases are public API")
	untested := make([]string, 0, len(report.Untested))
	for _, finding := range report.Untested {
		untested = append(untested, finding.Func)
	}
	require.Contains(t, untested, "private.Exported", "private receiver method is exposed through an exported alias")
	require.Contains(t, untested, "pointerPrivate.PointerMethod", "pointer alias exposes receiver method")
	require.Contains(t, untested, "genericPrivate.GenericMethod", "generic alias exposes receiver method")
}

func TestPublicPackage(t *testing.T) {
	for _, tc := range []struct {
		path   string
		public bool
	}{
		{"example.test/m/coordination", true},
		{"example.test/m/internal/store", false},
		{"example.test/m/sdk/internal", false},
		{"example.test/m/internals", true},
	} {
		t.Run(tc.path, func(t *testing.T) {
			require.Equal(t, tc.public, publicPackage(tc.path))
		})
	}
}

// x/tools/go/packages queries ReleaseTags with GO111MODULE=off, which bypasses
// go.mod toolchain switching. When the host PATH go is older than the module's
// toolchain (e.g. go1.25 vs go1.27's net/url new(*u) syntax), source-loading
// stdlib must still use the module's resolved toolchain version.
func TestLoadHonorsModuleToolchainWhenAmbientGoIsOlder(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell shim")
	}
	realGo, err := exec.LookPath("go")
	if err != nil {
		t.Skip("the go command is not on PATH")
	}
	shimDir := t.TempDir()
	shimPath := filepath.Join(shimDir, "go")
	shim := fmt.Sprintf("#!/bin/sh\nif [ \"${GO111MODULE:-}\" = \"off\" ]; then\n  case \"$*\" in\n    *ReleaseTags*) echo '[go1.1 go1.24 go1.25]'; exit 0 ;;\n  esac\nfi\nexec %q \"$@\"\n", realGo)
	require.NoError(t, os.WriteFile(shimPath, []byte(shim), 0o700))
	t.Setenv("PATH", shimDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("GOTOOLCHAIN", "auto")

	const fixtureBase = "./go/testdata/acceptance/go.reachability.unreachable-code/regressions/stdlib-newer-syntax"
	defaultPatterns, err := Patterns(t.Context(), repoRoot)
	require.NoError(t, err)
	patterns, err := PatternsEnv(t.Context(), repoRoot, os.Environ())
	require.NoError(t, err)
	require.Equal(t, defaultPatterns, patterns)
	require.Contains(t, patterns, "./...")

	loadedBad, err := LoadEnv(t.Context(), repoRoot, []string{fixtureBase + "/bad/..."}, os.Environ())
	require.NoError(t, err)
	badReport, err := loadedBad.Analyze(Options{})
	require.NoError(t, err)
	require.Len(t, badReport.Unreachable, 1)
	require.Equal(t, "legacyScheme", badReport.Unreachable[0].Func)

	loadedGood, err := LoadEnv(t.Context(), repoRoot, []string{fixtureBase + "/good/..."}, os.Environ())
	require.NoError(t, err)
	goodReport, err := loadedGood.Analyze(Options{})
	require.NoError(t, err)
	require.Empty(t, goodReport.Unreachable)

	emptyBin := t.TempDir()
	_, err = PatternsEnv(t.Context(), repoRoot, []string{"PATH=" + emptyBin})
	require.Error(t, err)
	_, err = LoadEnv(t.Context(), repoRoot, []string{fixtureBase + "/good/..."}, []string{"PATH=" + emptyBin})
	require.Error(t, err)
}
