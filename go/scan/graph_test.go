package scan

import (
	"reflect"
	"testing"
)

func TestDependencyGraphUsesOneNodePerPackage(t *testing.T) {
	tree := Tree{Module: "example.org/app", Nested: []string{"nested"}, Files: map[string]FileFacts{
		testMainGo:           {Imports: []string{"fmt", "example.org/app/lib", "example.org/app/nested", "example.org/app/tool/v2"}},
		"worker.go":          {Imports: []string{"example.org/app/lib"}},
		"lib/parser.go":      {},
		"lib/parser_test.go": {Imports: []string{"example.org/app"}},
		"nested/app.go":      {},
	}}
	want := []PackageDependencies{{Directory: ".", Imports: []string{"lib"}}, {Directory: "lib", Imports: []string{}}}
	got := tree.DependencyGraph()
	if got.Module != tree.Module || got.Schema != "overtruss/go-import-graph/v1" || !reflect.DeepEqual(got.Packages, want) {
		t.Fatalf("unexpected graph: %#v", got)
	}
}
