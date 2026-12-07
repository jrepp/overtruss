package main

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/jrepp/overtruss/internal/engine"
)

func TestUnscannableTreeNamesUnstagedGoFiles(t *testing.T) {
	status := func(entries ...string) gitFunc {
		out := ""
		for _, e := range entries {
			out += e + "\x00"
		}
		return fakeGit(map[string]string{"status --porcelain -uall -z": out})
	}
	require.Empty(t, unscannableTree(status()))
	require.Empty(t, unscannableTree(status("?? notes.txt", "D  gone.go", "A  new.go", " M edit.go")), "staged and non-Go changes are not refused")
	require.Equal(t, "2 untracked Go file(s)", unscannableTree(status("?? a.go", "?? b/c.go")))
	require.Equal(t, "1 deleted Go file(s) are not staged", unscannableTree(status(" D gone.go")))
	require.Equal(t, "1 untracked and 1 deleted Go file(s) are not staged", unscannableTree(status("?? a.go", " D gone.go")))
	require.Empty(t, unscannableTree(fakeGit(nil)), "outside a git checkout there is nothing to compare")

	err := refuseUnscannableTree(status("?? a.go"), "baseline", []engine.Code{"go.t.case-009"})
	require.EqualError(t, err, "baseline: 1 untracked Go file(s), and the scan reads the index; run `git add -A` and `overtruss baseline go.t.case-009` again so the baseline records the tree the commit will hold")
}
