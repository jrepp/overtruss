package scan

import (
	"go/ast"
	"go/token"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// looseCommentSites returns the position of every comment group that is not
// a container comment: not the doc comment of a package, type, function,
// top-level const or var, or the documentation of a struct field or
// interface method (an import declaration included, which carries the cgo
// preamble). Compiler and tool directives, the file header before the
// package clause and `// Output:` example expectations are
// not counted, and a generated file has none.
func looseCommentSites(f *ast.File) []token.Pos {
	if ast.IsGenerated(f) {
		return nil
	}
	allowed := map[*ast.CommentGroup]bool{f.Doc: true}
	for _, decl := range f.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			allowed[d.Doc] = true
			if output := exampleExpectation(d, f.Comments); output != nil {
				allowed[output] = true
			}
		case *ast.GenDecl:
			allowed[d.Doc] = true
			for _, spec := range d.Specs {
				switch s := spec.(type) {
				case *ast.ValueSpec:
					allowed[s.Doc], allowed[s.Comment] = true, true
				case *ast.TypeSpec:
					allowed[s.Doc], allowed[s.Comment] = true, true
					ast.Inspect(s.Type, func(n ast.Node) bool {
						if field, ok := n.(*ast.Field); ok {
							allowed[field.Doc], allowed[field.Comment] = true, true
						}
						return true
					})
				}
			}
		}
	}
	var sites []token.Pos
	for _, group := range f.Comments {
		if allowed[group] || group.End() < f.Package {
			continue
		}
		if pos, ok := firstProse(group); ok {
			sites = append(sites, pos)
		}
	}
	return sites
}

// firstProse locates the first non-directive comment in the group.
func firstProse(group *ast.CommentGroup) (token.Pos, bool) {
	for _, c := range group.List {
		if !directiveComment(c.Text) {
			return c.Pos(), true
		}
	}
	return token.NoPos, false
}

// directiveComment reports whether text addresses a compiler or tool.
func directiveComment(text string) bool {
	if isNolintDirective(text) || len(nosecDirectiveLines(text, 0)) > 0 {
		return true
	}
	body := strings.TrimPrefix(text, "//")
	for _, prefix := range []string{"go:", "lint:", "export ", "line ", "+build", " +build"} {
		if strings.HasPrefix(body, prefix) {
			return true
		}
	}
	return false
}

// exampleExpectation finds the trailing output group of an example. Every
// line in that group is evidence consumed by go test, including blank lines.
func exampleExpectation(fn *ast.FuncDecl, comments []*ast.CommentGroup) *ast.CommentGroup {
	suffix, ok := strings.CutPrefix(fn.Name.Name, "Example")
	initial, _ := utf8.DecodeRuneInString(suffix)
	if !ok || unicode.IsLower(initial) || fn.Recv != nil || fn.Body == nil ||
		fn.Type.Params.NumFields() != 0 || fn.Type.Results.NumFields() != 0 {
		return nil
	}
	end := sort.Search(len(comments), func(i int) bool { return comments[i].Pos() >= fn.Body.End() })
	if end == 0 || comments[end-1].Pos() < fn.Body.Pos() {
		return nil
	}
	last := comments[end-1]
	text := strings.ToLower(strings.TrimSpace(last.Text()))
	if strings.HasPrefix(text, "output:") || strings.HasPrefix(text, "unordered output:") {
		return last
	}
	return nil
}
