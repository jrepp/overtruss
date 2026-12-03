package move

import (
	"fmt"
	"go/types"
	"sort"
)

// objKey identifies a package-level object or a method across packages, where
// object pointers differ between load passes.
type objKey struct {
	pkg  string // declaring package path
	name string // object name, or method name
	recv string // receiver type name; empty for package-level names
}

func (k objKey) String() string {
	if k.recv == "" {
		return k.pkg + "." + k.name
	}
	return k.pkg + "." + k.recv + "." + k.name
}

// crossing is one name crossing the family boundary in one direction. Uses
// are distinct file positions, so a file counts once per position.
type crossing struct {
	key      objKey
	kind     string // func, var, const, type, method
	exported bool
	decl     map[string]bool   // declaring file(s), root-relative
	uses     map[string]string // use position id -> using file, root-relative
}

func (c *crossing) addUse(posID, useFile, declFile string) {
	c.decl[declFile] = true
	c.uses[posID] = useFile
}

// totalUses counts distinct use positions.
func (c *crossing) totalUses() int { return len(c.uses) }

// useFiles lists the using files with their use counts, sorted.
func (c *crossing) useFiles() []useFileCount {
	byFile := map[string]int{}
	for _, f := range c.uses {
		byFile[f]++
	}
	files := sortedKeys(byFile)
	out := make([]useFileCount, 0, len(files))
	for _, f := range files {
		out = append(out, useFileCount{file: f, count: byFile[f]})
	}
	return out
}

// useFileCount pairs a file with the number of uses it holds.
type useFileCount struct {
	file  string
	count int
}

// crossings aggregates crossings by key when merging configurations.
type crossings map[objKey]*crossing

// sortedObjKeys lists the map's keys in stable order.
func sortedObjKeys(m crossings) []objKey {
	out := make([]objKey, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].String() < out[j].String() })
	return out
}

// result is what one load's analysis found.
type result struct {
	inFamily  crossings       // declared by the family, used outside it
	outFamily crossings       // declared outside the family (same package), used by it
	loaded    map[string]bool // family files seen loaded
}

// analyze crosses the loaded packages against the family.
func analyze(l *loaded, family map[string]bool, srcPath string) *result {
	res := &result{inFamily: crossings{}, outFamily: crossings{}, loaded: map[string]bool{}}
	for _, p := range l.pkgs {
		if !l.inModule(p) || isTestMain(p) || p.Types == nil || p.TypesInfo == nil {
			continue
		}
		for ident, obj := range p.TypesInfo.Uses {
			if ident.Pos() == obj.Pos() {
				continue // the declaration itself
			}
			key, kind, exported := classify(obj)
			if key.pkg == "" {
				continue
			}
			useRel, ok := l.posFile(ident.Pos())
			if !ok {
				continue
			}
			declRel, ok := l.posFile(obj.Pos())
			if !ok {
				continue
			}
			useInFamily := family[useRel]
			declInFamily := family[declRel]
			if declInFamily == useInFamily {
				continue
			}
			c := &crossing{
				key: key, kind: kind, exported: exported,
				decl: map[string]bool{declRel: true},
				uses: map[string]string{},
			}
			posID := fmt.Sprintf("%s:%d", useRel, l.fset.Position(ident.Pos()).Offset)
			if declInFamily {
				c.addUse(posID, useRel, declRel)
				res.inFamily[key] = c
			} else if key.pkg == srcPath {
				c.addUse(posID, useRel, declRel)
				res.outFamily[key] = c
			}
		}
		for _, f := range p.Syntax {
			if rel, ok := l.posFile(f.Pos()); ok && family[rel] {
				res.loaded[rel] = true
			}
		}
	}
	return res
}

// classify decides whether obj is a package-level name or a method of a type
// declared in p, and returns its key, kind and visibility. Anything else —
// locals, struct fields, imported package names — has key.pkg == "".
func classify(obj types.Object) (objKey, string, bool) {
	if obj.Pkg() == nil {
		return objKey{}, "", false
	}
	if obj.Parent() == obj.Pkg().Scope() {
		return objKey{pkg: obj.Pkg().Path(), name: obj.Name()}, kindOf(obj), obj.Exported()
	}
	if fn, ok := obj.(*types.Func); ok {
		recv := receiverName(fn)
		if recv != "" {
			return objKey{pkg: obj.Pkg().Path(), name: obj.Name(), recv: recv}, "method", obj.Exported()
		}
	}
	return objKey{}, "", false
}

func kindOf(obj types.Object) string {
	switch obj.(type) {
	case *types.Func:
		return "func"
	case *types.Var:
		return "var"
	case *types.Const:
		return "const"
	case *types.TypeName:
		return "type"
	}
	return "name"
}

// receiverName returns the named receiver type of fn, or "" when fn has no
// receiver or the receiver is not a named local type.
func receiverName(fn *types.Func) string {
	sig, ok := fn.Type().(*types.Signature)
	if !ok || sig.Recv() == nil {
		return ""
	}
	t := sig.Recv().Type()
	if ptr, ok := t.(*types.Pointer); ok {
		t = ptr.Elem()
	}
	named, ok := t.(*types.Named)
	if !ok {
		return ""
	}
	return named.Obj().Name()
}
