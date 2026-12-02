package scan

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// BenchmarkMillionLineGraph measures syntax facts and graph assembly together.
// The corpus contains 200 packages, 2,000 files and 1,000,000 lines of Go.
func BenchmarkMillionLineGraph(b *testing.B) {
	const packages, files, lines = 200, 10, 500
	root := b.TempDir()
	write := func(path, content string) {
		b.Helper()
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			b.Fatal(err)
		}
	}
	write(filepath.Join(root, "go.mod"), "module example.org/large\n\ngo 1.27\n")
	for pkg := range packages {
		dir := filepath.Join(root, fmt.Sprintf("p%d", pkg))
		if err := os.Mkdir(dir, 0700); err != nil {
			b.Fatal(err)
		}
		for file := range files {
			var src strings.Builder
			fmt.Fprintf(&src, "package p%d\n", pkg)
			if pkg > 0 {
				fmt.Fprintf(&src, "import _ \"example.org/large/p%d\"\n", pkg-1)
			} else {
				src.WriteByte('\n')
			}
			for line := 2; line < lines; line++ {
				fmt.Fprintf(&src, "const value%d_%d = %d\n", file, line, line)
			}
			write(filepath.Join(dir, fmt.Sprintf("f%d.go", file)), src.String())
		}
	}
	cache := filepath.Join(b.TempDir(), "facts.json")
	run := func(b *testing.B, cache string, wantReused int) {
		b.Helper()
		tree, err := Scan(root, cache)
		if err != nil {
			b.Fatal(err)
		}
		if tree.Reused != wantReused || len(tree.DependencyGraph().Packages) != packages {
			b.Fatalf("unexpected scan: %d files parsed, %d reused", tree.Parsed, tree.Reused)
		}
		b.ReportMetric(float64(tree.Parsed), "parsed/op")
		b.ReportMetric(float64(tree.Reused), "reused/op")
	}
	b.Run("cold", func(b *testing.B) {
		for b.Loop() {
			run(b, "", 0)
		}
	})
	run(b, cache, 0)
	b.Run("warm", func(b *testing.B) {
		for b.Loop() {
			run(b, cache, packages*files)
		}
	})
}
