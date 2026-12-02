package typed

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"path"
	"slices"
	"sort"
	"strings"

	"github.com/jrepp/overtruss/internal/limits"
)

// Limits and behavior for encapsulation checks. They measure what makes a package hard to hold in
// mind: unrelated code sharing a directory, one type that owns every
// concern, files that only grow, names re-exported from elsewhere and
// packages that do not say what they are for. Each reports a weight under
// a key that survives ordinary edits, so a ratchet fails when the debt
// grows and not when unrelated code moves. These limits are first choices,
// like the package file limit of go.architecture.package-file-limit; a limit
// that asks for worse code is a fault in the check, reported to its owner.
const (
	// cohesionPartLines is the size, in declaration lines, past which a
	// part of a package that shares no names with the rest counts as a
	// concern of its own. Smaller islands are usually a helper or two.
	cohesionPartLines         = 60
	minimumCohesionParts      = 2
	maxReportedComponentNames = 3
	// typeMethodLimit and typeFieldLimit bound one named type. Fields count
	// only for a type with behavior (typeBehaviorMethods or more): a wide
	// record is a shape, a wide object with methods is a dumping ground.
	typeMethodLimit     = 30
	typeFieldLimit      = 20
	typeBehaviorMethods = 5
	// fileLineLimit is the size past which a file takes no new
	// declarations.
	fileLineLimit = 1000
)

// packageCohesion reports a package whose declarations fall into parts
// that never refer to each other and reach the configured size threshold. The key is the
// package directory; the weight is one per part past the first.
func packageCohesion(p *pass) {
	partLineLimit := p.limits.DirectoryValue(limits.CohesionPartLines, p.pkg.Dir, cohesionPartLines)
	partLimit := p.limits.DirectoryValue(limits.CohesionParts, p.pkg.Dir, minimumCohesionParts)
	parts := p.declParts()
	var big []declPart
	for _, part := range parts {
		if part.lines >= partLineLimit {
			big = append(big, part)
		}
	}
	if len(big) < partLimit {
		return
	}
	sort.Slice(big, func(i, j int) bool {
		if big[i].lines != big[j].lines {
			return big[i].lines > big[j].lines
		}
		return slices.Compare(big[i].names, big[j].names) < 0
	})
	words := make([]string, 0, len(big))
	for _, part := range big {
		words = append(words, fmt.Sprintf("%s (%d lines)", strings.Join(part.names, ", "), part.lines))
	}
	p.reportKeyed(p.packagePos(), p.pkg.Dir, len(big)-1,
		"package %s holds %d parts that share no names: %s; move each part that is a concern of its own into a package named for it",
		p.pkg.Types.Name(), len(big), strings.Join(words, "; "))
}

// declPart is a set of package-level declarations connected by the names
// they use, with its size and a few of its names for the reader.
type declPart struct {
	lines int
	names []string
}

// declParts joins every package-level declaration with the package-level
// names it uses; a method joins its receiver type. func init and blank
// declarations are wiring and join nothing, and neither does a name that
// only stands for another package's name: two parts that both use an alias
// of coordination.TaskState share coordination's concern, not this
// package's. Generated files are left out.
func (p *pass) declParts() []declPart {
	stand := p.standIns()
	parent := map[types.Object]types.Object{}
	var find func(types.Object) types.Object
	find = func(o types.Object) types.Object {
		up, ok := parent[o]
		if !ok {
			parent[o] = o
			return o
		}
		if up == o {
			return o
		}
		root := find(up)
		parent[o] = root
		return root
	}
	union := func(a, b types.Object) { parent[find(a)] = find(b) }
	lines := map[types.Object]int{}
	for _, file := range p.pkg.Files {
		if ast.IsGenerated(file) {
			continue
		}
		for _, decl := range file.Decls {
			owners := without(p.declOwners(decl), stand)
			if len(owners) == 0 {
				continue
			}
			first := owners[0]
			find(first)
			for _, o := range owners[1:] {
				union(first, o)
			}
			lines[first] += p.pkg.Fset.Position(decl.End()).Line - p.pkg.Fset.Position(decl.Pos()).Line + 1
			ast.Inspect(decl, func(n ast.Node) bool {
				if id, ok := n.(*ast.Ident); ok {
					if used := p.packageLevel(p.pkg.Info.Uses[id]); used != nil && !stand[used] {
						union(first, used)
					}
				}
				return true
			})
		}
	}
	type acc struct {
		lines int
		named map[string]int
	}
	byRoot := map[types.Object]*acc{}
	for o := range parent {
		root := find(o)
		a := byRoot[root]
		if a == nil {
			a = &acc{named: map[string]int{}}
			byRoot[root] = a
		}
		a.lines += lines[o]
		if o.Exported() {
			a.named[o.Name()] += lines[o]
		}
	}
	out := make([]declPart, 0, len(byRoot))
	for _, a := range byRoot {
		names := make([]string, 0, len(a.named))
		for name := range a.named {
			names = append(names, name)
		}
		sort.Slice(names, func(i, j int) bool {
			if a.named[names[i]] != a.named[names[j]] {
				return a.named[names[i]] > a.named[names[j]]
			}
			return names[i] < names[j]
		})
		if len(names) > maxReportedComponentNames {
			names = names[:maxReportedComponentNames]
		}
		if len(names) == 0 {
			names = []string{"unexported code"}
		}
		out = append(out, declPart{lines: a.lines, names: names})
	}
	return out
}

// standIns returns the package-level names that only stand for a name of
// another package: a type alias of it, or a variable or constant set to it.
func (p *pass) standIns() map[types.Object]bool {
	out := map[types.Object]bool{}
	for _, file := range p.pkg.Files {
		for _, decl := range file.Decls {
			gen, ok := decl.(*ast.GenDecl)
			if !ok {
				continue
			}
			for _, spec := range gen.Specs {
				switch s := spec.(type) {
				case *ast.TypeSpec:
					if s.Assign.IsValid() && p.otherPackageName(s.Type) != nil {
						out[p.pkg.Info.Defs[s.Name]] = true
					}
				case *ast.ValueSpec:
					for i, name := range s.Names {
						if i < len(s.Values) && p.otherPackageName(s.Values[i]) != nil {
							out[p.pkg.Info.Defs[name]] = true
						}
					}
				}
			}
		}
	}
	return out
}

// without returns objs less those in drop.
func without(objs []types.Object, drop map[types.Object]bool) []types.Object {
	out := objs[:0:0]
	for _, o := range objs {
		if !drop[o] {
			out = append(out, o)
		}
	}
	return out
}

// declOwners returns the package-level objects a declaration declares: a
// method is owned by its receiver type.
func (p *pass) declOwners(decl ast.Decl) []types.Object {
	var owners []types.Object
	switch d := decl.(type) {
	case *ast.FuncDecl:
		if d.Recv == nil && d.Name.Name == "init" {
			return nil
		}
		if o := p.packageLevel(p.pkg.Info.Defs[d.Name]); o != nil {
			owners = append(owners, o)
		}
	case *ast.GenDecl:
		if d.Tok == token.IMPORT {
			return nil
		}
		for _, spec := range d.Specs {
			switch s := spec.(type) {
			case *ast.TypeSpec:
				if o := p.pkg.Info.Defs[s.Name]; o != nil {
					owners = append(owners, o)
				}
			case *ast.ValueSpec:
				for _, name := range s.Names {
					if name.Name == "_" {
						continue
					}
					if o := p.pkg.Info.Defs[name]; o != nil {
						owners = append(owners, o)
					}
				}
			}
		}
	}
	return owners
}

// packageLevel returns the package-level object of this package that o is,
// or that owns o when o is a method; nil for anything else.
func (p *pass) packageLevel(o types.Object) types.Object {
	if o == nil || o.Pkg() != p.pkg.Types {
		return nil
	}
	if fn, ok := o.(*types.Func); ok {
		sig, ok := fn.Type().(*types.Signature)
		if !ok {
			return nil
		}
		if recv := sig.Recv(); recv != nil {
			t := recv.Type()
			if ptr, ok := t.(*types.Pointer); ok {
				t = ptr.Elem()
			}
			if named, ok := types.Unalias(t).(*types.Named); ok && named.Obj().Pkg() == p.pkg.Types {
				return named.Obj()
			}
			return nil
		}
	}
	if o.Parent() != p.pkg.Types.Scope() {
		return nil
	}
	return o
}

// godType reports a named type that holds too much: more methods than one
// reader can follow, or, for a type with behavior, more fields than one
// concern needs. The key is the package directory and type name, so moving
// a method between files of the package costs nothing; the weight is the
// number of members past the limits, so each new field or method on a type
// already over them fails.
func godType(p *pass) {
	scope := p.pkg.Types.Scope()
	for _, name := range scope.Names() {
		tn, ok := scope.Lookup(name).(*types.TypeName)
		if !ok || tn.IsAlias() {
			continue
		}
		named, ok := tn.Type().(*types.Named)
		if !ok {
			continue
		}
		methods := named.NumMethods()
		fields := 0
		if st, ok := named.Underlying().(*types.Struct); ok {
			fields = st.NumFields()
		}
		at := p.pkg.Fset.PositionFor(tn.Pos(), false)
		rel := path.Join(p.pkg.Dir, path.Base(strings.ReplaceAll(at.Filename, `\`, "/")))
		methodLimit := p.limits.Value(limits.TypeMethods, rel, typeMethodLimit)
		fieldLimit := p.limits.Value(limits.TypeFields, rel, typeFieldLimit)
		behaviorLimit := p.limits.Value(limits.TypeBehaviorMethods, rel, typeBehaviorMethods)
		over := max(0, methods-methodLimit)
		if methods >= behaviorLimit {
			over += max(0, fields-fieldLimit)
		}
		if over == 0 {
			continue
		}
		p.reportKeyed(tn.Pos(), p.pkg.Dir+": "+name, over,
			"type %s has %d fields and %d methods (limits %d fields with behavior, %d methods); give each concern its own type that owns its state and methods, and hold those",
			name, fields, methods, fieldLimit, methodLimit)
	}
}

// largeFile reports a file past the line limit. Its weight is its number of
// top-level declarations, so changing a function in it costs nothing but a
// new declaration fails: new code goes to a file, or a package, of its own.
func largeFile(p *pass) {
	for _, file := range p.pkg.Files {
		if ast.IsGenerated(file) {
			continue
		}
		tf := p.pkg.Fset.File(file.Pos())
		limit := p.limits.Value(limits.FileLines, p.fileKey(file), fileLineLimit)
		if tf == nil || tf.LineCount() <= limit {
			continue
		}
		decls := 0
		for _, decl := range file.Decls {
			if gen, ok := decl.(*ast.GenDecl); ok && gen.Tok == token.IMPORT {
				continue
			}
			decls++
		}
		p.reportKeyed(file.Name.Pos(), p.fileKey(file), decls,
			"file has %d lines and %d declarations (limit %d lines); put new declarations in a file or package named for their concern, and move a concern out of this one",
			tf.LineCount(), decls, limit)
	}
}

// reExport reports an exported name that only stands for a name of another
// package of the module: a type alias, or a variable or constant set to the other
// package's name. Importers then reach one thing two ways, and the package
// takes on a concern it does not own.
func reExport(p *pass) {
	if p.pkg.Types.Name() == mainPackageName {
		return
	}
	for _, file := range p.pkg.Files {
		if ast.IsGenerated(file) {
			continue
		}
		for _, decl := range file.Decls {
			gen, ok := decl.(*ast.GenDecl)
			if !ok {
				continue
			}
			for _, spec := range gen.Specs {
				switch s := spec.(type) {
				case *ast.TypeSpec:
					if s.Assign.IsValid() && s.Name.IsExported() {
						if from := p.foreignName(s.Type); from != "" {
							p.report(s.Name.Pos(), "type %s re-exports %s; import the package that owns it, or declare a type this package owns", s.Name.Name, from)
						}
					}
				case *ast.ValueSpec:
					if len(s.Names) != len(s.Values) {
						continue
					}
					for i, name := range s.Names {
						if !name.IsExported() {
							continue
						}
						if from := p.foreignName(s.Values[i]); from != "" {
							p.report(name.Pos(), "%s re-exports %s; import the package that owns it", name.Name, from)
						}
					}
				}
			}
		}
	}
}

// foreignName returns "pkg.Name" when e is a bare package-level name of
// another package of the module, and "" otherwise. A value taken from a
// library is a choice, not a second path to a name this module owns.
func (p *pass) foreignName(e ast.Expr) string {
	obj := p.otherPackageName(e)
	if obj == nil {
		return ""
	}
	if from := obj.Pkg().Path(); from != p.pkg.Module && !strings.HasPrefix(from, p.pkg.Module+"/") {
		return ""
	}
	return obj.Pkg().Name() + "." + obj.Name()
}

// otherPackageName returns the object e names when e is a bare
// package-level name of another package, and nil otherwise. A generic
// selector is unwrapped to the declared package name.
func (p *pass) otherPackageName(e ast.Expr) types.Object {
	e = ast.Unparen(e)
	if idx, ok := e.(*ast.IndexExpr); ok {
		e = idx.X
	}
	sel, ok := e.(*ast.SelectorExpr)
	if !ok {
		return nil
	}
	pkgName, ok := sel.X.(*ast.Ident)
	if !ok {
		return nil
	}
	if _, isPkg := p.pkg.Info.Uses[pkgName].(*types.PkgName); !isPkg {
		return nil
	}
	obj := p.pkg.Info.Uses[sel.Sel]
	if obj == nil || obj.Pkg() == nil || obj.Pkg() == p.pkg.Types {
		return nil
	}
	return obj
}

// packageContract reports a package that does not state its contract: no
// package doc comment, the purpose stated in several files so no one place
// is the contract, or a name that says the package holds leftovers. The key
// is the package directory.
func packageContract(p *pass) {
	var docs []string
	for _, file := range p.pkg.Files {
		if file.Doc != nil {
			docs = append(docs, path.Base(p.pkg.Fset.Position(file.Pos()).Filename))
		}
	}
	pos := p.packagePos()
	switch {
	case len(docs) == 0:
		p.reportKeyed(pos, p.pkg.Dir, 1, "package %s has no doc comment; say in one place what it provides and what it does not", p.pkg.Types.Name())
	case len(docs) > 1:
		sort.Strings(docs)
		p.reportKeyed(pos, p.pkg.Dir, len(docs)-1, "package %s states its purpose in %d files (%s); keep one package comment", p.pkg.Types.Name(), len(docs), strings.Join(docs, ", "))
	}
	if name := p.pkg.Types.Name(); name != mainPackageName && grabBag(name) {
		p.reportKeyed(pos, p.pkg.Dir, 1, "package name %s says what it is not; name the package for the one thing it provides", name)
	}
}

// grabBag reports whether a package name is, or ends in, a word for
// leftovers. A package is named for what it provides, rather than what did
// not fit.
func grabBag(name string) bool {
	return grabBagWord(name, "util") || grabBagWord(name, "utils") ||
		grabBagWord(name, "helper") || grabBagWord(name, "helpers") ||
		grabBagWord(name, "common") || grabBagWord(name, "misc") ||
		grabBagWord(name, "shared") || grabBagWord(name, "base") ||
		grabBagWord(name, "lib") || grabBagWord(name, "stuff") ||
		grabBagWord(name, "general") || grabBagWord(name, "support")
}

func grabBagWord(name, word string) bool {
	return name == word || strings.HasSuffix(name, word) && len(name) > len(word)
}

// packagePos is where a package-level finding points: the package clause of
// the file holding the package comment, else of the first file by name.
func (p *pass) packagePos() token.Pos {
	var first *ast.File
	firstName := ""
	for _, file := range p.pkg.Files {
		if file.Doc != nil {
			return file.Name.Pos()
		}
		name := p.pkg.Fset.Position(file.Pos()).Filename
		if first == nil || name < firstName {
			first, firstName = file, name
		}
	}
	if first == nil {
		return token.NoPos
	}
	return first.Name.Pos()
}

// fileKey is the module-relative path of a file, the key of per-file
// findings.
func (p *pass) fileKey(file *ast.File) string {
	name := strings.ReplaceAll(p.pkg.Fset.Position(file.Pos()).Filename, `\`, "/")
	return path.Join(p.pkg.Dir, path.Base(name))
}
