// Package testworkspace builds synthetic Go modules in an afero in-memory
// filesystem and validates them on the real filesystem with standard Go
// tooling. It is the acceptance-test harness for code that moves Go files
// between packages: a fixture lives in memory, the code under test edits it
// through an afero.Fs seam, and the materialized result is compiled with
// go build, go vet, and go test.
package testworkspace

import (
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/afero"
)

// Workspace is one synthetic Go module held in an afero in-memory filesystem.
// Construct one with New.
type Workspace struct {
	fs        afero.Fs
	module    string
	goVersion string
}

// New returns an empty in-memory Go module. goVersion is written into the
// generated go.mod (for example "1.27"); it should not exceed the local
// toolchain, or the go command will try to download a newer one.
func New(module, goVersion string) *Workspace {
	w := &Workspace{fs: afero.NewMemMapFs(), module: module, goVersion: goVersion}
	if err := afero.WriteFile(w.fs, "/go.mod",
		[]byte(fmt.Sprintf("module %s\n\ngo %s\n", module, goVersion)), 0o644); err != nil {
		panic(err) // a memory filesystem never fails a root write
	}
	return w
}

// Fs exposes the in-memory filesystem. Code under test operates on it through
// its own afero.Fs seam.
func (w *Workspace) Fs() afero.Fs { return w.fs }

// Module returns the module path declared in go.mod.
func (w *Workspace) Module() string { return w.module }

// WriteFile writes one file at a root-relative slash path, creating parent
// directories. It fails the test if the write fails.
func (w *Workspace) WriteFile(t *testing.T, rel, content string) {
	t.Helper()
	abs := slashAbs(rel)
	if dir := pathDir(abs); dir != "/" {
		if err := w.fs.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("testworkspace: mkdir %s: %v", dir, err)
		}
	}
	if err := afero.WriteFile(w.fs, abs, []byte(content), 0o644); err != nil {
		t.Fatalf("testworkspace: write %s: %v", abs, err)
	}
}

// ReadFile returns a file's content, failing the test if the file is absent.
func (w *Workspace) ReadFile(t *testing.T, rel string) string {
	t.Helper()
	data, err := afero.ReadFile(w.fs, slashAbs(rel))
	if err != nil {
		t.Fatalf("testworkspace: read %s: %v", rel, err)
	}
	return string(data)
}

// Materialize writes the in-memory tree to a fresh directory on the real
// filesystem and returns its path. The directory is removed when the test
// completes. Call it after the code under test has finished editing the
// in-memory tree; the returned path is what Go tooling compiles.
func (w *Workspace) Materialize(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := materialize(w.fs, dir); err != nil {
		t.Fatalf("testworkspace: materialize: %v", err)
	}
	return dir
}

// Go runs a go subcommand with args in dir. It fails the test with the
// combined output when the command exits non-zero.
func (w *Workspace) Go(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("go", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("testworkspace: go %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return string(out)
}

// slashAbs returns an absolute, cleaned, slash-separated path. MemMapFs
// stores entries under exactly the key it is given, so every path in the
// harness must be absolute for a walk from the root to find it.
func slashAbs(rel string) string {
	rel = filepath.ToSlash(rel)
	if !strings.HasPrefix(rel, "/") {
		rel = "/" + rel
	}
	return filepath.Clean(rel)
}

func pathDir(rel string) string {
	if i := strings.LastIndex(rel, "/"); i > 0 {
		return rel[:i]
	}
	return "/"
}

// materialize copies every file in src (an afero filesystem) into dir on the
// real filesystem.
func materialize(src afero.Fs, dir string) error {
	return afero.Walk(src, "/", func(path string, info fs.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			return nil
		}
		rel := strings.TrimPrefix(filepath.ToSlash(path), "/")
		data, err := afero.ReadFile(src, path)
		if err != nil {
			return fmt.Errorf("read %s: %w", path, err)
		}
		dst := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		return os.WriteFile(dst, data, 0o644)
	})
}
