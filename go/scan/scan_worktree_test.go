package scan

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/jrepp/overtruss/internal/testgit"
)

// TestGoFilesSkipsDeletedFromWorktree covers the working-tree rule: the
// index can still list a path whose file a move deleted without staging
// the deletion, and the scan must follow the working tree, not the index.
// The unstaged deletion below leaves b.go in the index and gone on disk.
func TestGoFilesSkipsDeletedFromWorktree(t *testing.T) {
	testgit.RequireGit(t)
	dir := t.TempDir()
	write := func(rel, src string) {
		t.Helper()
		require.NoError(t, os.MkdirAll(filepath.Join(dir, filepath.Dir(rel)), 0o750))
		require.NoError(t, os.WriteFile(filepath.Join(dir, filepath.FromSlash(rel)), []byte(src), 0o640))
	}
	write("go.mod", "module m\n\ngo 1.25\n")
	write("a.go", "package m\n")
	write("b.go", "package m\n")
	testgit.Run(t, os.Environ(), dir, "init")
	testgit.Run(t, os.Environ(), dir, "add", "-A")
	testgit.Run(t, os.Environ(), dir, "commit", "-m", "init")
	require.NoError(t, os.Remove(filepath.Join(dir, "b.go")))

	files, nested, err := goFilesContext(context.Background(), dir)
	require.NoError(t, err)
	require.Contains(t, files, "a.go")
	require.NotContains(t, files, "b.go")
	require.Empty(t, nested)
}
