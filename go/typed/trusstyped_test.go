package typed

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

const (
	repoRoot   = "../.."
	casesDir   = "go/typed/testdata/cases"
	secondFile = "b.go"
)

// wanted reads the "// want <check>" markers of the case files: the
// findings the checks must report, and by omission the lines they must not.
func wanted(t *testing.T) []string {
	t.Helper()
	var out []string
	files, err := filepath.Glob(filepath.Join(repoRoot, casesDir, "*", "*.go"))
	require.NoError(t, err)
	require.NotEmpty(t, files)
	for _, file := range files {
		fh, err := os.Open(file)
		require.NoError(t, err)
		rel, err := filepath.Rel(repoRoot, file)
		require.NoError(t, err)
		sc := bufio.NewScanner(fh)
		for line := 1; sc.Scan(); line++ {
			if _, check, ok := strings.Cut(sc.Text(), "// want "); ok {
				out = append(out, fmt.Sprintf("%s:%d %s", filepath.ToSlash(rel), line, strings.TrimSpace(check)))
			}
		}
		require.NoError(t, sc.Err())
		require.NoError(t, fh.Close())
	}
	sort.Strings(out)
	return out
}

// Every check reports exactly the marked lines: aliased imports are
// followed, shadowing names are not mistaken for packages, func main of a
// main package is the one composition root, and an unexported function is
// not a boundary.
func TestChecksReportExactlyTheMarkedLines(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("the go command is not on PATH")
	}
	pkgs, err := Load(t.Context(), repoRoot, []string{"./" + casesDir + "/..."})
	require.NoError(t, err)
	require.Len(t, pkgs, 3)
	findings, err := Run(pkgs, Checks())
	require.NoError(t, err)
	got := make([]string, 0, len(findings))
	for _, f := range findings {
		got = append(got, fmt.Sprintf("%s:%d %s", f.File, f.Line, f.Check))
	}
	sort.Strings(got)
	require.Equal(t, wanted(t), got)

	_, err = Run(pkgs, []string{"no-such-check"})
	require.ErrorContains(t, err, "unknown check")
}

// Code that does not type-check is an error, never a package with fewer
// findings.
func TestLoadRefusesCodeThatDoesNotCompile(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("the go command is not on PATH")
	}
	root := t.TempDir()
	write := func(rel, src string) {
		require.NoError(t, os.WriteFile(filepath.Join(root, rel), []byte(src), 0o600))
	}
	write("go.mod", "module example.test/broken\n\ngo 1.24\n")
	write("broken.go", "package broken\n\nfunc F() int { return undefined }\n")
	_, err := Load(t.Context(), root, []string{"./..."})
	require.Error(t, err)
	require.Contains(t, err.Error(), "undefined")
}

func TestLoadReportsUnderlyingDependencyError(t *testing.T) {
	t.Setenv("GOPROXY", "off")
	t.Setenv("GOWORK", "off")
	root := t.TempDir()
	for file, content := range map[string]string{
		"go.mod":    "module example.test/broken\n\ngo 1.24\n\nrequire example.invalid/missing v1.0.0\n",
		"broken.go": "package broken\nimport _ \"example.invalid/missing\"\n",
	} {
		require.NoError(t, os.WriteFile(filepath.Join(root, file), []byte(content), 0o600))
	}
	_, err := Load(t.Context(), root, []string{"./..."})
	require.ErrorContains(t, err, "no export data for example.invalid/missing")
	require.ErrorContains(t, err, "missing go.sum entry")
}

func TestStructureFollowsUsesAcrossFiles(t *testing.T) {
	root := t.TempDir()
	for file, contents := range map[string]string{
		"go.mod":   "module example.test/shapes\n\ngo 1.24\n",
		"a.go":     "package shapes\nfunc Start() int { return value() }\n",
		secondFile: "package shapes\nfunc value() int { return 42 }\n",
	} {
		require.NoError(t, os.WriteFile(filepath.Join(root, file), []byte(contents), 0o600))
	}
	pkgs, err := Load(t.Context(), root, []string{"."})
	require.NoError(t, err)
	require.Len(t, pkgs, 1)
	shape := Structure(pkgs[0])
	require.ElementsMatch(t, []FileStructure{{Name: "a.go", Lines: 2, Uses: []string{secondFile}}, {Name: secondFile, Lines: 2}}, shape.Files)
	require.Equal(t, []string{"Start"}, shape.Components)
}
