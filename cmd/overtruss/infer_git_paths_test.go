package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/jrepp/overtruss/internal/testgit"
)

func TestChangedSincePreservesGitPathBytesAndRenameScopes(t *testing.T) {
	testgit.RequireGit(t)
	testgit.Isolate(t, os.Environ())
	root := t.TempDir()
	write := func(name, contents string) {
		t.Helper()
		file := filepath.Join(root, name)
		require.NoError(t, os.MkdirAll(filepath.Dir(file), 0o700))
		require.NoError(t, os.WriteFile(file, []byte(contents), privateFileMode))
	}

	testgit.Run(t, os.Environ(), root, "init", "-q")
	testgit.Run(t, os.Environ(), root, "config", "core.quotepath", "true")
	write("pkg/alpha/anchor.go", "package alpha\nfunc Anchor() {}\n")
	write("pkg/alpha/naïve file.go", "package alpha\nfunc Original() {}\n")
	write("pkg/alpha/ padded name .go", "package alpha\nfunc Padded() {}\n")
	write("pkg/beta/anchor.go", "package beta\nfunc Anchor() {}\n")
	testgit.Run(t, os.Environ(), root, "add", ".")
	testgit.Run(t, os.Environ(), root, "commit", "-qm", "base")
	head := testgit.Run(t, os.Environ(), root, "rev-parse", "HEAD")

	testgit.Run(t, os.Environ(), root, "config", "status.showUntrackedFiles", "no")
	write("pkg/alpha/雪 file.go", "package alpha\nfunc Untracked() {}\n")
	gotHead, dirty, err := headState(gitIn(context.Background(), root))
	require.NoError(t, err)
	require.Equal(t, head, gotHead)
	require.True(t, dirty, "--untracked-files=all overrides status.showUntrackedFiles=no")

	write("pkg/alpha/ padded name .go", "package alpha\nfunc PaddedChanged() {}\n")
	newName := filepath.Join(root, "pkg", "beta", "新 file.go")
	oldName := filepath.Join(root, "pkg", "alpha", "naïve file.go")
	require.NoError(t, os.Rename(oldName, newName))
	testgit.Run(t, os.Environ(), root, "add", "-A", "--", "pkg/alpha/naïve file.go", "pkg/beta/新 file.go")
	changed, err := changedSince(gitIn(context.Background(), root), head)
	require.NoError(t, err)
	require.Equal(t, []string{
		"pkg/alpha/ padded name .go",
		"pkg/alpha/naïve file.go",
		"pkg/alpha/雪 file.go",
		"pkg/beta/新 file.go",
	}, changed, "-z preserves arbitrary path bytes and --no-renames reports both staged rename endpoints")

	scope := classifyChanged(changed, diskProbe(root))
	require.Equal(t, []string{
		"pkg/alpha/ padded name .go",
		"pkg/alpha/naïve file.go",
		"pkg/alpha/雪 file.go",
		"pkg/beta/新 file.go",
	}, scope.Files)
	require.Equal(t, []string{"./pkg/alpha", "./pkg/beta"}, scope.Packages,
		"a rename across existing packages checks both source and destination packages")
}
