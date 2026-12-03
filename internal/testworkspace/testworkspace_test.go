package testworkspace

import (
	"io/fs"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// TestMaterializeAndBuild proves the harness end to end: a module built in
// memory materializes to disk and compiles, vets, and tests cleanly with the
// standard Go toolchain.
func TestMaterializeAndBuild(t *testing.T) {
	w := New("example.com/demo", "1.27")

	w.WriteFile(t, "pkg/a/a.go", `package a

// A returns one.
func A() int { return 1 }
`)
	w.WriteFile(t, "pkg/a/a_test.go", `package a

import "testing"

func TestA(t *testing.T) {
	if A() != 1 {
		t.Fatal("A() != 1")
	}
}
`)
	w.WriteFile(t, "cmd/demo/main.go", `package main

import (
	"fmt"

	"example.com/demo/pkg/a"
)

func main() { fmt.Println(a.A()) }
`)

	// The in-memory tree is readable before materialization.
	if got := w.ReadFile(t, "pkg/a/a.go"); !strings.Contains(got, "func A() int") {
		t.Fatalf("in-memory read lost the source:\n%s", got)
	}

	dir := w.Materialize(t)
	w.Go(t, dir, "build", "./...")
	w.Go(t, dir, "vet", "./...")
	w.Go(t, dir, "test", "./...")
}

// TestMaterializePreservesTree asserts the materialized directory matches the
// in-memory tree file for file, including nested directories.
func TestMaterializePreservesTree(t *testing.T) {
	w := New("example.com/nested", "1.27")
	w.WriteFile(t, "a/b/c.go", "package b\n")
	w.WriteFile(t, "a/b/c_test.go", "package b\n")
	w.WriteFile(t, "root.go", "package nested\n")

	dir := w.Materialize(t)

	got := readDirPaths(t, dir)
	want := []string{"a/b/c.go", "a/b/c_test.go", "go.mod", "root.go"}
	if len(got) != len(want) {
		t.Fatalf("materialized %d files, want %d: %v", len(got), len(want), got)
	}
	for _, p := range want {
		if !contains(got, p) {
			t.Fatalf("materialized tree missing %s: %v", p, got)
		}
	}
}

func readDirPaths(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		out = append(out, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(out)
	return out
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
