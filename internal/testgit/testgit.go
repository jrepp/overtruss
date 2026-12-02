// Package testgit runs git for tests without inheriting the developer's git
// configuration.
//
// A developer machine commonly has a global config that signs commits through
// an agent (for example 1Password), rewrites URLs, or installs hooks. A test
// that runs git with the ambient environment then fails or behaves differently
// depending on whose machine it runs on. Every test that runs git, directly or
// by starting a binary that runs git, goes through this package instead:
// Command and Run for direct calls, Env for subprocesses, and Isolate for
// production code that runs git in the test process.
//
// Production code keeps the user's configuration; only the test environment is
// isolated. The architecture test in this package fails any other _test.go
// file that starts git itself.
//
// It is imported only by test files.
package testgit

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// Fixed identity used for every commit made through this package.
const (
	AuthorName  = "OverTruss Test"
	AuthorEmail = "overtruss-test@example.com"
)

// overrides are appended after the inherited environment is filtered. Signing
// is disabled through GIT_CONFIG_COUNT, which outranks repository config as
// well, so even a config file a test writes cannot turn it back on.
func overrides() []string {
	return []string{
		"GIT_CONFIG_GLOBAL=" + os.DevNull,
		"GIT_CONFIG_SYSTEM=" + os.DevNull,
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_COUNT=3",
		"GIT_CONFIG_KEY_0=commit.gpgsign",
		"GIT_CONFIG_VALUE_0=false",
		"GIT_CONFIG_KEY_1=tag.gpgsign",
		"GIT_CONFIG_VALUE_1=false",
		"GIT_CONFIG_KEY_2=init.defaultBranch",
		"GIT_CONFIG_VALUE_2=main",
		"GIT_AUTHOR_NAME=" + AuthorName,
		"GIT_AUTHOR_EMAIL=" + AuthorEmail,
		"GIT_COMMITTER_NAME=" + AuthorName,
		"GIT_COMMITTER_EMAIL=" + AuthorEmail,
		"GIT_TERMINAL_PROMPT=0",
	}
}

// Environ returns base without any GIT_* variable (repository locators such as
// GIT_DIR and GIT_WORK_TREE, which a git hook exports, and config selectors
// among them) plus the hermetic settings. It is pure: base is not modified.
func Environ(base []string) []string {
	settings := overrides()
	out := make([]string, 0, len(base)+len(settings))
	for _, kv := range base {
		if !strings.HasPrefix(kv, "GIT_") {
			out = append(out, kv)
		}
	}
	return append(out, settings...)
}

// Env returns base made hermetic. Pass it as the Env of any subprocess that
// may run git, such as the built OverTruss binary.
func Env(base []string) []string {
	return Environ(base)
}

// RequireGit skips the test when git is not installed.
func RequireGit(tb testing.TB) {
	tb.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		tb.Skip("git not available")
	}
}

// Command returns a git command that runs in dir (the current directory when
// empty) with the hermetic environment.
func Command(ctx context.Context, base []string, dir string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "git", args...) //nolint:gosec // G204: the test helper runs git with test-chosen arguments.
	cmd.Dir = dir
	cmd.Env = Env(base)
	return cmd
}

// Run runs git in dir, fails the test on error, and returns the trimmed
// combined output.
func Run(tb testing.TB, base []string, dir string, args ...string) string {
	tb.Helper()
	out, err := Command(tb.Context(), base, dir, args...).CombinedOutput()
	if err != nil {
		tb.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// Isolate makes the test process itself hermetic until the test ends, for
// production code that runs git with the process environment. It registers
// restoration of the inherited values through tb.Setenv before clearing them.
func Isolate(tb testing.TB, base []string) {
	tb.Helper()
	for _, kv := range base {
		name, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(name, "GIT_") {
			tb.Setenv(name, "")
			if err := os.Unsetenv(name); err != nil {
				tb.Fatalf("unset %s: %v", name, err)
			}
		}
	}
	for _, kv := range overrides() {
		name, value, _ := strings.Cut(kv, "=")
		tb.Setenv(name, value)
	}
}
