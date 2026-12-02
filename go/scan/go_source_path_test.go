package scan

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestIsGoSourcePathMatchesGoNameExclusions(t *testing.T) {
	for _, tc := range []struct {
		path string
		want bool
	}{
		{path: testMainGo, want: true},
		{path: "pkg/main_test.go", want: true},
		{path: "pkg/main_linux.go", want: true},
		{path: "_scratch.go", want: false},
		{path: ".scratch.go", want: false},
		{path: testScratchUnderscore, want: false},
		{path: testScratchDot, want: false},
		{path: "_scratch/main.go", want: false},
		{path: ".scratch/main.go", want: false},
		{path: "pkg/vendor/main.go", want: false},
		{path: "pkg/testdata/main.go", want: false},
		{path: "../outside.go", want: false},
	} {
		require.Equal(t, tc.want, IsGoSourcePath(tc.path), tc.path)
	}
}

func TestScanIgnoresGoExcludedScratchFilesAtPackageThreshold(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.test/scratch\n\ngo 1.24\n"), 0o600))
	for n := range PackageFileLimit + 1 {
		name := filepath.Join(root, "pkg", fmt.Sprintf("part%02d.go", n))
		require.NoError(t, os.MkdirAll(filepath.Dir(name), 0o700))
		require.NoError(t, os.WriteFile(name, []byte(fmt.Sprintf("package pkg\nfunc Part%02d() {}\n", n)), 0o600))
	}
	for _, rel := range []string{
		"pkg/_scratch.go",
		"pkg/.scratch.go",
		"pkg/_scratchdir/broken.go",
		"pkg/.scratchdir/broken.go",
	} {
		name := filepath.Join(root, filepath.FromSlash(rel))
		require.NoError(t, os.MkdirAll(filepath.Dir(name), 0o700))
		require.NoError(t, os.WriteFile(name, []byte("this is deliberately invalid Go {{{\n"), 0o600))
	}

	listed := exec.CommandContext(t.Context(), "go", "list", "-f", "{{.ImportPath}} {{len .GoFiles}}", "./...")
	listed.Dir = root
	out, err := listed.Output()
	require.NoError(t, err)
	require.Equal(t, fmt.Sprintf("example.test/scratch/pkg %d\n", PackageFileLimit+1), string(out), "Go itself ignores underscore/dot files and directories")

	tr, err := Scan(root, "")
	require.NoError(t, err, "ignored scratch sources must not break scanner parsing")
	require.Len(t, tr.Files, PackageFileLimit+1)
	require.Equal(t, map[string]int{"pkg": PackageFileLimit + 1}, count(t, tr, "package-files"))
	for _, rel := range []string{"pkg/_scratch.go", "pkg/.scratch.go", "pkg/_scratchdir/broken.go", "pkg/.scratchdir/broken.go"} {
		require.NotContains(t, tr.Files, rel)
	}
}
