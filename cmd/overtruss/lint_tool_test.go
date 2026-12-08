package main

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"
)

func writeFakeExecutable(t *testing.T, path, script string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), privateDirMode))
	require.NoError(t, os.WriteFile(path, []byte(script), 0o700))
}

func testCacheEnv(root string, pathDirs ...string) []string {
	env := []string{"PATH=" + filepath.Join(pathDirs...)}
	if len(pathDirs) > 1 {
		list := ""
		for i, d := range pathDirs {
			if i > 0 {
				list += string(os.PathListSeparator)
			}
			list += d
		}
		env = []string{"PATH=" + list}
	} else if len(pathDirs) == 0 {
		env = []string{"PATH="}
	}
	env = append(env, "HOME="+root, "XDG_CACHE_HOME="+filepath.Join(root, "cache"), "LocalAppData="+filepath.Join(root, "cache"))
	return env
}

func TestResolveLintCommandPrefersPath(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script stubs require POSIX")
	}
	root := t.TempDir()
	binDir := filepath.Join(root, "bin")
	want := filepath.Join(binDir, golangciLintBinary)
	writeFakeExecutable(t, want, "#!/bin/sh\nexit 0\n")

	got, err := resolveLintCommand(t.Context(), testCacheEnv(root, binDir))
	require.NoError(t, err)
	require.Equal(t, want, got.path)
	require.Empty(t, got.prefix)
}

func TestResolveLintCommandUsesCachedBinary(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script stubs require POSIX")
	}
	root := t.TempDir()
	env := testCacheEnv(root)
	cached, ok := lintCacheBinary(env)
	require.True(t, ok)
	writeFakeExecutable(t, cached, "#!/bin/sh\nexit 0\n")

	got, err := resolveLintCommand(t.Context(), env)
	require.NoError(t, err)
	require.Equal(t, cached, got.path)
	require.Empty(t, got.prefix)
}

func TestResolveLintCommandInstallsOnDemandIntoCache(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script stubs require POSIX")
	}
	root := t.TempDir()
	binDir := filepath.Join(root, "bin")
	// Fake `go` that handles `go install <target>` by writing a stub golangci-lint into GOBIN.
	fakeGo := filepath.Join(binDir, "go")
	writeFakeExecutable(t, fakeGo, "#!/bin/sh\nif [ \"$1\" = \"install\" ] && [ -n \"$GOBIN\" ]; then\n  printf '#!/bin/sh\\nexit 0\\n' > \"$GOBIN/golangci-lint\"\n  /bin/chmod 0700 \"$GOBIN/golangci-lint\"\n  exit 0\nfi\nexit 1\n")

	env := testCacheEnv(root, binDir)
	want, ok := lintCacheBinary(env)
	require.True(t, ok)

	got, err := resolveLintCommand(t.Context(), env)
	require.NoError(t, err)
	require.Equal(t, want, got.path)
	require.Empty(t, got.prefix)
	require.FileExists(t, want)
}

func TestResolveLintCommandFallsBackToGoRunWhenCacheUnavailable(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script stubs require POSIX")
	}
	root := t.TempDir()
	binDir := filepath.Join(root, "bin")
	fakeGo := filepath.Join(binDir, "go")
	writeFakeExecutable(t, fakeGo, "#!/bin/sh\nexit 0\n")

	// No HOME / XDG_CACHE_HOME / LocalAppData so userCacheDirFromEnv fails.
	env := []string{"PATH=" + binDir}
	got, err := resolveLintCommand(t.Context(), env)
	require.NoError(t, err)
	require.Equal(t, fakeGo, got.path)
	require.Equal(t, []string{"run", golangciLintTarget}, got.prefix)
}

func TestResolveLintCommandErrorsWhenNeitherLintNorGoFound(t *testing.T) {
	root := t.TempDir()
	_, err := resolveLintCommand(t.Context(), testCacheEnv(root))
	require.Error(t, err)
	require.Contains(t, err.Error(), golangciLintBinary)
	require.Contains(t, err.Error(), golangciLintTarget)
}
