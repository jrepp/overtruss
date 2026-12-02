package typed

import (
	"go/ast"
	"go/types"
)

// namedDomainValues checks the declared vocabulary of an exported record.
func namedDomainValues(p *pass) {
	for _, file := range p.pkg.Files {
		ast.Inspect(file, func(node ast.Node) bool {
			spec, ok := node.(*ast.TypeSpec)
			if !ok || !spec.Name.IsExported() {
				return true
			}
			record, ok := spec.Type.(*ast.StructType)
			if !ok {
				return true
			}
			for _, field := range record.Fields.List {
				if !types.Identical(p.pkg.Info.TypeOf(field.Type), types.Typ[types.String]) {
					continue
				}
				for _, name := range field.Names {
					switch name.Name {
					case "Code", "TrussCode", "Kind", "Mode", "Phase", "Role", "State", "Status":
						p.report(name.Pos(), "%s.%s uses plain string for a domain choice; declare a named type and constants for its values", spec.Name.Name, name.Name)
					}
				}
			}
			return false
		})
	}
}
