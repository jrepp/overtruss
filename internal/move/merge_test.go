package move

import (
	"strings"
	"testing"

	"github.com/jrepp/overtruss/internal/testworkspace"
)

func TestMergePackageSameName(t *testing.T) {
	w := testworkspace.New("example.com/demo", "1.27")
	w.WriteFile(t, "pkg/util/util.go", "package util\n\n// U returns five.\nfunc U() int { return 5 }\n")
	w.WriteFile(t, "pkg/util/util_test.go", "package util\n\nimport \"testing\"\n\nfunc TestU(t *testing.T) { if U() != 5 { t.Fatal() } }\n")
	w.WriteFile(t, "internal/util/base.go", "package util\n\n// B returns six.\nfunc B() int { return 6 }\n")
	w.WriteFile(t, "cmd/main/main.go", `package main

import "example.com/demo/pkg/util"

func main() { _ = util.U() }
`)

	res, err := MergePackage(w.Fs(), "/", "pkg/util", "internal/util")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Moved) != 2 {
		t.Fatalf("moved %d files, want 2: %v", len(res.Moved), res.Moved)
	}
	if got := w.ReadFile(t, "internal/util/util.go"); !strings.Contains(got, "package util") {
		t.Fatalf("util.go not merged:\n%s", got)
	}
	if got := w.ReadFile(t, "internal/util/util_test.go"); !strings.Contains(got, "func TestU") {
		t.Fatalf("util_test.go not merged:\n%s", got)
	}

	// The importer now names the merged package; the old path is gone.
	main := w.ReadFile(t, "cmd/main/main.go")
	if !strings.Contains(main, `"example.com/demo/internal/util"`) || strings.Contains(main, "pkg/util") {
		t.Fatalf("main.go imports not rewritten:\n%s", main)
	}
}

func TestMergePackageIsIdempotent(t *testing.T) {
	w := testworkspace.New("example.com/demo", "1.27")
	w.WriteFile(t, "pkg/util/util.go", "package util\n\nfunc U() int { return 5 }\n")
	w.WriteFile(t, "internal/util/base.go", "package util\n\nfunc B() int { return 6 }\n")

	if _, err := MergePackage(w.Fs(), "/", "pkg/util", "internal/util"); err != nil {
		t.Fatal(err)
	}
	second, err := MergePackage(w.Fs(), "/", "pkg/util", "internal/util")
	if err != nil {
		t.Fatal(err)
	}
	if len(second.Moved) != 0 || len(second.Rewritten) != 0 {
		t.Fatalf("second run moved %d and rewrote %d files, want a no-op", len(second.Moved), len(second.Rewritten))
	}
}

func TestMergePackageRefuses(t *testing.T) {
	t.Run("different names", func(t *testing.T) {
		w := testworkspace.New("example.com/demo", "1.27")
		w.WriteFile(t, "pkg/legacy/legacy.go", "package legacy\n\nfunc L() int { return 3 }\n")
		w.WriteFile(t, "internal/engine/engine.go", "package engine\n\nfunc E() int { return 4 }\n")
		_, err := MergePackage(w.Fs(), "/", "pkg/legacy", "internal/engine")
		if err == nil || !strings.Contains(err.Error(), "different names") {
			t.Fatalf("MergePackage across names error = %v, want 'different names'", err)
		}
	})

	t.Run("subdirectory", func(t *testing.T) {
		w := testworkspace.New("example.com/demo", "1.27")
		w.WriteFile(t, "pkg/util/util.go", "package util\n")
		w.WriteFile(t, "pkg/util/sub/s.go", "package sub\n")
		w.WriteFile(t, "internal/util/base.go", "package util\n")
		_, err := MergePackage(w.Fs(), "/", "pkg/util", "internal/util")
		if err == nil || !strings.Contains(err.Error(), "subdirectory") {
			t.Fatalf("MergePackage with subdir error = %v, want 'subdirectory'", err)
		}
	})

	t.Run("collision", func(t *testing.T) {
		w := testworkspace.New("example.com/demo", "1.27")
		w.WriteFile(t, "pkg/util/util.go", "package util\n\nfunc U() int { return 5 }\n")
		w.WriteFile(t, "internal/util/util.go", "package util\n\nfunc Existing() int { return 1 }\n")
		_, err := MergePackage(w.Fs(), "/", "pkg/util", "internal/util")
		if err == nil || !strings.Contains(err.Error(), "already exists") {
			t.Fatalf("MergePackage collision error = %v, want 'already exists'", err)
		}
	})
}
