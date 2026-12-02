package typed

import (
	"go/ast"
	"path/filepath"
	"slices"
	"strings"
)

// FileStructure describes the declarations a production file uses from sibling files.
type FileStructure struct {
	Name  string
	Lines int
	Uses  []string
}

// PackageStructure shows the build's files and the components measured by the cohesion check.
type PackageStructure struct {
	Files      []FileStructure
	Components []string
}

// Structure summarizes an already loaded package without another type check.
func Structure(pkg *Package) PackageStructure {
	p := &pass{pkg: pkg}
	var result PackageStructure
	for _, file := range pkg.Files {
		source := pkg.Fset.File(file.Pos())
		entry := FileStructure{Name: filepath.Base(source.Name()), Lines: source.LineCount()}
		uses := map[string]bool{}
		ast.Inspect(file, func(node ast.Node) bool {
			id, ok := node.(*ast.Ident)
			if !ok {
				return true
			}
			obj := p.packageLevel(pkg.Info.Uses[id])
			if obj != nil && obj.Pos().IsValid() {
				target := filepath.Base(pkg.Fset.Position(obj.Pos()).Filename)
				if target != entry.Name {
					uses[target] = true
				}
			}
			return true
		})
		for name := range uses {
			entry.Uses = append(entry.Uses, name)
		}
		slices.Sort(entry.Uses)
		result.Files = append(result.Files, entry)
	}
	for _, part := range p.declParts() {
		result.Components = append(result.Components, strings.Join(part.names, ", "))
	}
	slices.Sort(result.Components)
	return result
}
