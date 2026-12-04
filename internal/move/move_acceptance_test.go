package move

import (
	"testing"

	"github.com/jrepp/overtruss/internal/testworkspace"
)

// TestMovePackageCompiles drives a cross-package move in memory and proves the
// materialized module builds, vets, and tests cleanly with standard Go
// tooling.
func TestMovePackageCompiles(t *testing.T) {
	w := testworkspace.New(t, "example.com/demo", "1.27")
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
	w.WriteFile(t, "pkg/a/sub/s.go", `package sub

// S returns two.
func S() int { return 2 }
`)
	w.WriteFile(t, "cmd/main/main.go", `package main

import (
	"example.com/demo/pkg/a"
	"example.com/demo/pkg/a/sub"
)

func main() { _, _ = a.A(), sub.S() }
`)

	if _, err := MovePackage(w.Fs(), "/", "pkg/a", "internal/a"); err != nil {
		t.Fatal(err)
	}

	dir := w.Materialize(t)
	w.Go(t, dir, "build", "./...")
	w.Go(t, dir, "vet", "./...")
	w.Go(t, dir, "test", "./...")
}
