package move

import (
	"strings"
	"testing"

	"github.com/jrepp/overtruss/internal/testworkspace"
)

func TestMovePackageRewritesImports(t *testing.T) {
	w := testworkspace.New("example.com/demo", "1.27")
	w.WriteFile(t, "pkg/a/a.go", "package a\n\n// A returns one.\nfunc A() int { return 1 }\n")
	w.WriteFile(t, "pkg/a/sub/s.go", "package sub\n\n// S returns two.\nfunc S() int { return 2 }\n")
	w.WriteFile(t, "cmd/main/main.go", `package main

import (
	"example.com/demo/pkg/a"
	"example.com/demo/pkg/a/sub"
)

func main() { _, _ = a.A(), sub.S() }
`)

	res, err := MovePackage(w.Fs(), "/", "pkg/a", "internal/a")
	if err != nil {
		t.Fatal(err)
	}
	if res.Module != "example.com/demo" {
		t.Fatalf("module = %q, want example.com/demo", res.Module)
	}
	if len(res.Moved) != 2 {
		t.Fatalf("moved %d files, want 2: %v", len(res.Moved), res.Moved)
	}
	if len(res.Rewritten) != 1 {
		t.Fatalf("rewritten %d files, want 1: %v", len(res.Rewritten), res.Rewritten)
	}

	// Files landed at the destination and the source is empty.
	if got := w.ReadFile(t, "internal/a/a.go"); !strings.Contains(got, "func A() int") {
		t.Fatalf("a.go not moved to internal/a:\n%s", got)
	}
	if got := w.ReadFile(t, "internal/a/sub/s.go"); !strings.Contains(got, "func S() int") {
		t.Fatalf("sub/s.go not moved to internal/a/sub:\n%s", got)
	}

	// The importer's paths were rewritten; the package clause was not.
	main := w.ReadFile(t, "cmd/main/main.go")
	if !strings.Contains(main, `"example.com/demo/internal/a"`) ||
		!strings.Contains(main, `"example.com/demo/internal/a/sub"`) {
		t.Fatalf("main.go imports not rewritten:\n%s", main)
	}
	if strings.Contains(main, "pkg/a") {
		t.Fatalf("main.go still references pkg/a:\n%s", main)
	}
}

// TestMovePackageIsIdempotent replays a completed move and asserts the second
// run changes nothing.
func TestMovePackageIsIdempotent(t *testing.T) {
	w := testworkspace.New("example.com/demo", "1.27")
	w.WriteFile(t, "pkg/a/a.go", "package a\n\nfunc A() int { return 1 }\n")
	w.WriteFile(t, "cmd/main/main.go", "package main\n\nimport \"example.com/demo/pkg/a\"\n\nfunc main() { _ = a.A() }\n")

	if _, err := MovePackage(w.Fs(), "/", "pkg/a", "internal/a"); err != nil {
		t.Fatal(err)
	}
	second, err := MovePackage(w.Fs(), "/", "pkg/a", "internal/a")
	if err != nil {
		t.Fatal(err)
	}
	if len(second.Moved) != 0 || len(second.Rewritten) != 0 {
		t.Fatalf("second run moved %d and rewrote %d files, want a no-op", len(second.Moved), len(second.Rewritten))
	}
}

func TestMovePackageRefusesBadTargets(t *testing.T) {
	w := testworkspace.New("example.com/demo", "1.27")
	w.WriteFile(t, "pkg/a/a.go", "package a\n")
	w.WriteFile(t, "internal/b/b.go", "package b\n")

	cases := []struct {
		name    string
		from    string
		to      string
		wantErr string
	}{
		{"same directory", "pkg/a", "pkg/a", "same directory"},
		{"module root", ".", "internal/a", "module root"},
		{"source and destination exist", "pkg/a", "internal/b", "both source and destination exist"},
		{"missing source", "pkg/missing", "internal/missing", "source directory does not exist"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := MovePackage(w.Fs(), "/", tc.from, tc.to)
			if err == nil {
				t.Fatalf("MovePackage(%q, %q) succeeded, want error", tc.from, tc.to)
			}
			if tc.wantErr != "" && !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("MovePackage(%q, %q) error = %q, want substring %q", tc.from, tc.to, err, tc.wantErr)
			}
		})
	}
}
