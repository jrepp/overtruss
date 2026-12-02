package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/jrepp/overtruss/internal/engine"
)

func TestGitInHonorsCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := gitIn(ctx, t.TempDir())("rev-parse", "HEAD")
	require.ErrorIs(t, err, context.Canceled)
}

func TestResolvePoint(t *testing.T) {
	cases := []struct {
		name, flag, env string
		want            engine.Point
		wantErr         string
	}{
		{name: "flag wins", flag: "hook", env: "nightly", want: engine.PointHook},
		{name: "hook contract env", env: "hook", want: engine.PointHook},
		{name: "default is ci", want: engine.PointCI},
		{name: "unknown flag is an error", flag: "bogus", wantErr: "--point"},
		{name: "unknown env is an error", env: "bogus", wantErr: "$OVERTRUSS_POINT"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := resolvePoint(tc.flag, tc.env)
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.want, got)
		})
	}
}

func TestWithoutProfileOnlyExcludesMissingProfile(t *testing.T) {
	reg := builtinRegistry(t)
	root := t.TempDir()
	missing := runFlags{root: root, coverage: "missing.out"}
	excluded, err := missing.withoutProfile(reg, nil)
	require.NoError(t, err)
	require.Contains(t, excluded, engine.Code(testCoverageTarget))

	notDir := filepath.Join(root, "not-a-directory")
	require.NoError(t, os.WriteFile(notDir, []byte("file"), privateFileMode))
	invalid := runFlags{root: root, coverage: filepath.Join("not-a-directory", "coverage.out")}
	excluded, err = invalid.withoutProfile(reg, nil)
	require.Error(t, err)
	require.NotContains(t, excluded, engine.Code(testCoverageTarget), "an inaccessible path is not a missing profile")
}

// fakeGit answers git queries from a table keyed by the joined arguments.
func fakeGit(answers map[string]string) gitFunc {
	return func(args ...string) (string, error) {
		out, ok := answers[strings.Join(args, " ")]
		if !ok {
			return "", errors.New("git: no such ref")
		}
		return out, nil
	}
}

// TestResolveBase verifies explicit bases, change-time points, branch merge
// bases, and the error returned when no main branch can define a scope.
func TestResolveBase(t *testing.T) {
	git := fakeGit(map[string]string{
		"rev-parse HEAD":                       "headsha",
		"merge-base HEAD origin/main":          "forksha",
		"rev-parse --verify v1.2^{commit}":     "tagsha",
		"rev-parse --verify origin/x^{commit}": "",
	})
	base, err := resolveBase(git, "", engine.PointCI)
	require.NoError(t, err)
	require.Equal(t, "forksha", base, "ci measures the branch against its merge base, so a clean checkout still has a diff")

	base, err = resolveBase(git, "", engine.PointHook)
	require.NoError(t, err)
	require.Equal(t, "headsha", base, "the hook measures the working tree")

	base, err = resolveBase(git, "v1.2", engine.PointCI)
	require.NoError(t, err)
	require.Equal(t, "tagsha", base)

	_, err = resolveBase(git, "nope", engine.PointCI)
	require.ErrorContains(t, err, "does not resolve")

	_, err = resolveBase(fakeGit(map[string]string{"rev-parse HEAD": "h"}), "", engine.PointCI)
	require.ErrorContains(t, err, "cannot find a base")
}

// TestClassifyChanged checks package paths, deleted packages, and enforcement
// files. Fixtures, hidden worktrees, and nested modules do not become package
// targets; changing enforcement inputs widens the scope to the module.
func TestClassifyChanged(t *testing.T) {
	probe := treeProbe{
		hasGoFiles:   func(dir string) bool { return dir != "internal/deleted" },
		nestedModule: func(dir string) bool { return strings.HasPrefix(dir, "sdk/") },
	}
	scope := classifyChanged([]string{
		"README.md",
		"internal/a/x.go", "internal/a/y.go", "cmd/sample/z.go",
		"internal/a/testdata/fixture/bad.go",
		".claude/worktrees/w/internal/a/x.go",
		"sdk/hub/client.go",
	}, probe)
	require.False(t, scope.Whole)
	require.Equal(t, []string{"./cmd/sample", testPathInternalA}, scope.Packages)
	require.Equal(t, []string{"sdk/hub/client.go"}, scope.Skipped)

	scope = classifyChanged([]string{"internal/deleted/gone.go"}, probe)
	require.True(t, scope.Whole, "deleting a package can break importers throughout the module")
	require.Equal(t, []string{"internal/deleted/gone.go"}, scope.Files)

	for _, governing := range []string{registryDefault, ".golangci.yml", ".golangci.yaml", ".golangci.json", ".golangci.toml", "truss/baselines/exits.txt", moduleManifestFile, "go.sum", "go.work", "go.work.sum"} {
		scope = classifyChanged([]string{governing}, probe)
		require.True(t, scope.Whole, governing)
		require.Equal(t, []string{governing}, scope.Files)
		require.False(t, scopeEmpty(scope))
	}

	require.True(t, scopeEmpty(classifyChanged([]string{"README.md", ".golangci.yml.bak", "go.mod.old", "testdata/go.mod"}, probe)))
}

func TestClassifyChangedIgnoresScratchSources(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "pkg")
	require.NoError(t, os.Mkdir(dir, 0o700))
	for _, name := range []string{"_scratch.go", ".scratch.go"} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte("scratch"), privateFileMode))
	}
	probe := diskProbe(root)
	require.True(t, scopeEmpty(classifyChanged([]string{"pkg/_scratch.go", "pkg/.scratch.go", "_/draft.go"}, probe)))

	scope := classifyChanged([]string{"pkg/removed.go"}, probe)
	require.True(t, scope.Whole)
	require.Equal(t, []string{"pkg/removed.go"}, scope.Files)
}

// TestExplicitScope verifies package and file paths normalize to real targets,
// while a missing path is an error rather than an empty check.
func TestExplicitScope(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "a", "b"), privateDirMode))
	require.NoError(t, os.WriteFile(filepath.Join(root, "a", "b", "x.go"), []byte("package b\n"), privateFileMode))

	scope, err := explicitScope(root, []string{"a", testABFile, "./a/"})
	require.NoError(t, err)
	require.Equal(t, []string{"./a/...", "./a/b"}, scope.Packages)
	require.Equal(t, []string{"a", testABFile, "a"}, scope.Files, "Scope.Files records normalized root-relative paths")

	scope, err = explicitScope(root, []string{filepath.Join(root, "a", "b", "x.go")})
	require.NoError(t, err)
	require.Equal(t, []string{testABFile}, scope.Files)
	require.Equal(t, []string{"./a/b"}, scope.Packages)

	_, err = explicitScope(root, []string{"a/missing"})
	require.ErrorContains(t, err, "a/missing")

	_, err = explicitScope(root, []string{".", "a/missing"})
	require.ErrorContains(t, err, "a/missing")
	_, err = explicitScope(root, []string{".", ""})
	require.ErrorContains(t, err, "path cannot be empty")
	_, err = explicitScope(root, []string{".", t.TempDir()})
	require.ErrorContains(t, err, "is outside --root")

	scope, err = explicitScope(root, []string{"a", ".", testABFile})
	require.NoError(t, err)
	require.True(t, scope.Whole)
	require.Empty(t, scope.Packages)
}

func TestScopeTargetsAndLintArgs(t *testing.T) {
	require.Equal(t, []string{"./..."}, scopeTargets(engine.Scope{Whole: true}))
	require.Equal(t, []string{testPathA}, scopeTargets(engine.Scope{Packages: []string{testPathA}}))

	args := strings.Join(lintArgs([]string{"errcheck", typecheckLinter, "gosec"}, []string{testPathA}), " ")
	require.Contains(t, args, "--enable-only errcheck,gosec ", "typecheck is always on and cannot be enabled")
	require.Contains(t, args, "--max-issues-per-linter 0")
	require.True(t, strings.HasSuffix(args, " ./a"))
}

// A scoped check also covers the packages that import what changed, one
// step out: the callers a change can break without touching them.
// TestWithDependents includes one layer of callers in a scoped check. A tree
// pattern covers its subpackages, and packages already in scope are not
// repeated as dependents.
func TestWithDependents(t *testing.T) {
	dirs := []string{testPackageApp, testInternalA, "internal/a/sub", testInternalB, "internal/c"}
	importers := func(changed []string) []string {
		graph := map[string][]string{testInternalB: {testInternalA, testPackageApp}, "internal/a/sub": {"internal/c"}, testInternalA: {testPackageApp}}
		seen := map[string]bool{}
		var out []string
		for _, dir := range changed {
			for _, from := range graph[dir] {
				if !seen[from] {
					seen[from] = true
					out = append(out, from)
				}
			}
		}
		return out
	}

	got := withDependents(engine.Scope{Packages: []string{"./internal/b"}, DiffBase: testHeadSHA}, dirs, importers)
	require.Equal(t, []string{testPathApp, testPathInternalA}, got.Dependents)
	require.Equal(t, []string{testPathApp, testPathInternalA, "./internal/b"}, got.Packages)
	require.Contains(t, describeScope(got), "1 package(s) changed since abc, plus 2 package(s) that import them")

	got = withDependents(engine.Scope{Packages: []string{"./internal/a/..."}}, dirs, importers)
	require.Equal(t, []string{testPathApp, "./internal/c"}, got.Dependents)

	whole := engine.Scope{Whole: true}
	require.Equal(t, whole, withDependents(whole, dirs, importers), "the whole module has no dependents to add")
	require.Empty(t, withDependents(engine.Scope{}, dirs, importers).Packages)
}
