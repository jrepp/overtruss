package testgit

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestEnvironDropsInheritedGitVariablesAndPinsConfig(t *testing.T) {
	got := Environ([]string{
		"PATH=/bin", "HOME=/h", "GIT_DIR=/x/.git", "GIT_WORK_TREE=/x",
		"GIT_CONFIG_GLOBAL=/home/u/.gitconfig", "GIT_AUTHOR_NAME=someone",
	})
	for _, bad := range []string{"GIT_DIR=/x/.git", "GIT_WORK_TREE=/x", "GIT_CONFIG_GLOBAL=/home/u/.gitconfig", "GIT_AUTHOR_NAME=someone"} {
		if slices.Contains(got, bad) {
			t.Errorf("inherited %q survived", bad)
		}
	}
	for _, want := range []string{"PATH=/bin", "HOME=/h", "GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0", "GIT_CONFIG_VALUE_0=false"} {
		if !slices.Contains(got, want) {
			t.Errorf("missing %q in %v", want, got)
		}
	}
}

// A hostile global config that signs every commit with a failing program must
// not affect commits made through the package.
func TestRunIgnoresHostileGlobalConfig(t *testing.T) {
	RequireGit(t)
	cfg := filepath.Join(t.TempDir(), "gitconfig")
	hostile := "[commit]\n\tgpgsign = true\n[gpg]\n\tprogram = /bin/false\n[user]\n\tname = Hostile\n"
	if err := os.WriteFile(cfg, []byte(hostile), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", cfg)
	t.Setenv("GIT_DIR", filepath.Join(t.TempDir(), "elsewhere"))
	dir := t.TempDir()
	Run(t, os.Environ(), dir, "init", "-q")
	Run(t, os.Environ(), dir, "commit", "-q", "--allow-empty", "-m", "x")
	if got := Run(t, os.Environ(), dir, "log", "-1", "--format=%an <%ae>"); got != AuthorName+" <"+AuthorEmail+">" {
		t.Fatalf("author = %q", got)
	}
}

func TestIsolateCoversInProcessGit(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", "/nonexistent/hostile")
	t.Setenv("GIT_WORK_TREE", "/nonexistent")
	Isolate(t, os.Environ())
	if v := os.Getenv("GIT_WORK_TREE"); v != "" {
		t.Fatalf("GIT_WORK_TREE = %q", v)
	}
	if v := os.Getenv("GIT_CONFIG_GLOBAL"); v != os.DevNull {
		t.Fatalf("GIT_CONFIG_GLOBAL = %q", v)
	}
	if v := os.Getenv("GIT_AUTHOR_NAME"); v != AuthorName {
		t.Fatalf("GIT_AUTHOR_NAME = %q", v)
	}
}
