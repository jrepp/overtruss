package move

import (
	"testing"

	"github.com/jrepp/overtruss/internal/testworkspace"
)

// TestMergePackageCompiles flattens one package into an existing same-name
// package in memory and proves the materialized module builds, vets, and
// tests cleanly.
func TestMergePackageCompiles(t *testing.T) {
	w := testworkspace.New(t, "example.com/demo", "1.27")
	w.WriteFile(t, "pkg/util/util.go", `package util

// U returns five.
func U() int { return 5 }
`)
	w.WriteFile(t, "pkg/util/util_test.go", `package util

import "testing"

func TestU(t *testing.T) {
	if U() != 5 {
		t.Fatal("U() != 5")
	}
}
`)
	w.WriteFile(t, "internal/util/base.go", `package util

// B returns six.
func B() int { return 6 }
`)
	w.WriteFile(t, "cmd/main/main.go", `package main

import (
	"fmt"

	"example.com/demo/pkg/util"
)

func main() { fmt.Println(util.U()) }
`)

	if _, err := MergePackage(w.Fs(), "/", "pkg/util", "internal/util"); err != nil {
		t.Fatal(err)
	}

	dir := w.Materialize(t)
	w.Go(t, dir, "build", "./...")
	w.Go(t, dir, "vet", "./...")
	w.Go(t, dir, "test", "./...")
}
