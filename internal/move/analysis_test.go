package move

import (
	"sort"
	"testing"

	"github.com/jrepp/overtruss/internal/testworkspace"
)

func TestAnalyzeCrossings(t *testing.T) {
	w := testworkspace.New("example.com/demo", "1.27")
	w.WriteFile(t, "pkg/a/a.go", `package a

func helper() int { return 1 }

// A returns the helper plus the staying value.
func A() int { return helper() + fromKeep() }
`)
	w.WriteFile(t, "pkg/a/keep.go", `package a

func fromKeep() int { return 2 }

// Keep uses the helper that would move away.
func Keep() int { return helper() }
`)
	w.WriteFile(t, "cmd/main/main.go", `package main

import "example.com/demo/pkg/a"

func main() { _ = a.A() }
`)

	dir := w.Materialize(t)
	a, err := Analyze(dir, []string{"pkg/a/a.go"})
	if err != nil {
		t.Fatal(err)
	}
	if a.SrcPath != "example.com/demo/pkg/a" {
		t.Fatalf("SrcPath = %q, want example.com/demo/pkg/a", a.SrcPath)
	}

	// Declared by the family, used outside it.
	assertCrossing(t, a.In, "helper", false)
	assertCrossing(t, a.In, "A", true)

	// Declared in the staying file, used by the family.
	assertCrossing(t, a.Out, "fromKeep", false)

	// fromKeep must not leak into the in-direction, and helper must not
	// appear in the out-direction.
	if findCrossing(a.In, "fromKeep") != nil {
		t.Fatal("fromKeep is declared outside the family; it must not be in the in-direction")
	}
	if findCrossing(a.Out, "helper") != nil {
		t.Fatal("helper is declared inside the family; it must not be in the out-direction")
	}
}

func TestAnalyzeMissingFamily(t *testing.T) {
	w := testworkspace.New("example.com/demo", "1.27")
	w.WriteFile(t, "pkg/a/a.go", "package a\n")
	dir := w.Materialize(t)
	if _, err := Analyze(dir, []string{"pkg/a/nope.go"}); err == nil {
		t.Fatal("Analyze with a missing family file succeeded, want error")
	}
}

func assertCrossing(t *testing.T, m crossings, name string, exported bool) {
	t.Helper()
	c := findCrossing(m, name)
	if c == nil {
		t.Fatalf("missing crossing %q; have %v", name, crossingNames(m))
	}
	if c.exported != exported {
		t.Fatalf("%s exported = %v, want %v", name, c.exported, exported)
	}
}

func findCrossing(m crossings, name string) *crossing {
	for _, c := range m {
		if c.key.name == name {
			return c
		}
	}
	return nil
}

func crossingNames(m crossings) []string {
	var out []string
	for _, c := range m {
		out = append(out, c.key.name)
	}
	sort.Strings(out)
	return out
}
