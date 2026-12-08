package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

const (
	golangciLintBinary  = "golangci-lint"
	golangciLintModule  = "github.com/golangci/golangci-lint/v2/cmd/golangci-lint"
	golangciLintVersion = "v2.14.0"
	golangciLintTarget  = golangciLintModule + "@" + golangciLintVersion
)

// lintCommand describes how to invoke golangci-lint: either a resolved binary
// path (from PATH or the on-demand tool cache) or `go run <module>@<version>`.
type lintCommand struct {
	path   string
	prefix []string
}

func (c lintCommand) command(ctx context.Context, args ...string) *exec.Cmd {
	full := append(slices.Clone(c.prefix), args...)
	// #nosec G204 -- path is resolved from PATH, the overtruss tool cache, or the pinned go run target.
	return exec.CommandContext(ctx, c.path, full...)
}

// resolveLintCommand locates golangci-lint on PATH, reuses or populates the
// on-demand binary cache under os.UserCacheDir, and falls back to `go run`
// (using Go's build cache) when the tool cache directory is unavailable.
func resolveLintCommand(ctx context.Context, environ []string) (lintCommand, error) {
	if path, ok := lookPathInEnv(golangciLintBinary, environ); ok {
		return lintCommand{path: path}, nil
	}
	cached, hasCache := lintCacheBinary(environ)
	if hasCache && isExecutableFile(cached) {
		return lintCommand{path: cached}, nil
	}
	goPath, ok := lookPathInEnv("go", environ)
	if !ok {
		return lintCommand{}, fmt.Errorf("%s is not on PATH and go is not available to install %s", golangciLintBinary, golangciLintTarget)
	}
	if !hasCache {
		return lintCommand{path: goPath, prefix: []string{"run", golangciLintTarget}}, nil
	}
	installed, err := installCachedLintBinary(ctx, goPath, environ, cached)
	if err != nil {
		return lintCommand{}, err
	}
	if installed {
		return lintCommand{path: cached}, nil
	}
	return lintCommand{path: goPath, prefix: []string{"run", golangciLintTarget}}, nil
}

func installCachedLintBinary(ctx context.Context, goPath string, environ []string, dest string) (bool, error) {
	staging, ok := prepareLintStagingDir(filepath.Dir(dest))
	if !ok {
		return false, nil
	}
	defer func() { _ = os.RemoveAll(staging) }()

	// #nosec G204 -- goPath is resolved from PATH and golangciLintTarget is a compile-time constant.
	cmd := exec.CommandContext(ctx, goPath, "install", golangciLintTarget)
	cmd.Env = setEnvVar(environ, "GOBIN", staging)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return false, fmt.Errorf("%s not on PATH; on-demand `go install %s` failed: %w: %s", golangciLintBinary, golangciLintTarget, err, toolFailure(stderr.String()))
	}
	built := filepath.Join(staging, executableName(golangciLintBinary))
	if !isExecutableFile(built) {
		return false, fmt.Errorf("on-demand `go install %s` did not produce %s", golangciLintTarget, filepath.Base(built))
	}
	if os.Rename(built, dest) != nil {
		return isExecutableFile(dest), nil
	}
	return true, nil
}

func prepareLintStagingDir(dir string) (string, bool) {
	if os.MkdirAll(dir, privateDirMode) != nil {
		return "", false
	}
	staging, err := os.MkdirTemp(dir, "install-*")
	if err != nil {
		return "", false
	}
	return staging, true
}

func lintCacheBinary(environ []string) (string, bool) {
	base, ok := userCacheDirFromEnv(environ)
	if !ok {
		return "", false
	}
	return filepath.Join(base, "overtruss", "tools", golangciLintBinary, golangciLintVersion, executableName(golangciLintBinary)), true
}

func userCacheDirFromEnv(environ []string) (string, bool) {
	if len(environ) == 0 {
		dir, err := os.UserCacheDir()
		return dir, err == nil && dir != ""
	}
	switch runtime.GOOS {
	case "darwin":
		if home := envValue(environ, "HOME"); home != "" {
			return filepath.Join(home, "Library", "Caches"), true
		}
		return "", false
	case "windows":
		if dir := envValue(environ, "LocalAppData"); dir != "" {
			return dir, true
		}
		return "", false
	default:
		if dir := envValue(environ, "XDG_CACHE_HOME"); dir != "" {
			return dir, true
		}
		if home := envValue(environ, "HOME"); home != "" {
			return filepath.Join(home, ".cache"), true
		}
		return "", false
	}
}

func lookPathInEnv(name string, environ []string) (string, bool) {
	if len(environ) == 0 {
		path, err := exec.LookPath(name)
		return path, err == nil
	}
	pathEnv := envValue(environ, "PATH")
	if pathEnv == "" {
		return "", false
	}
	exe := executableName(name)
	for _, dir := range filepath.SplitList(pathEnv) {
		if dir == "" {
			dir = "."
		}
		candidate := filepath.Join(dir, exe)
		if isExecutableFile(candidate) {
			return candidate, true
		}
	}
	return "", false
}

func executableName(name string) string {
	if runtime.GOOS == "windows" && !strings.HasSuffix(strings.ToLower(name), ".exe") {
		return name + ".exe"
	}
	return name
}

func isExecutableFile(path string) bool {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return false
	}
	if runtime.GOOS == "windows" {
		return true
	}
	return info.Mode().Perm()&0o111 != 0
}

func envValue(environ []string, key string) string {
	prefix := key + "="
	val := ""
	for _, entry := range environ {
		if strings.HasPrefix(entry, prefix) {
			val = entry[len(prefix):]
		}
	}
	return val
}

func setEnvVar(environ []string, key, value string) []string {
	prefix := key + "="
	out := make([]string, 0, len(environ)+1)
	for _, entry := range environ {
		if !strings.HasPrefix(entry, prefix) {
			out = append(out, entry)
		}
	}
	return append(out, prefix+value)
}
