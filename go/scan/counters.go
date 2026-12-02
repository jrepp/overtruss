package scan

import (
	"go/ast"
	"go/token"
	"strconv"
	"strings"
)

type packageName string

// localNames returns the names a file uses for an imported package: the
// alias when one is declared, else the last path element. A dot import
// yields "." and a blank import nothing.
func localNames(f *ast.File, importPath string) map[packageName]bool {
	names := map[packageName]bool{}
	for _, spec := range f.Imports {
		p, err := strconv.Unquote(spec.Path.Value)
		if err != nil || p != importPath {
			continue
		}
		switch {
		case spec.Name == nil:
			names[packageName(importPath[strings.LastIndex(importPath, "/")+1:])] = true
		case spec.Name.Name != "_":
			names[packageName(spec.Name.Name)] = true
		}
	}
	return names
}

// isMain reports whether decl is the executable entry point.
func isMain(f *ast.File, decl ast.Decl) bool {
	fn, ok := decl.(*ast.FuncDecl)
	return ok && f.Name.Name == "main" && fn.Recv == nil && fn.Name.Name == "main"
}

// pkgCall reports the function name when call is pkg.Name(...) for one of
// the file's names for the package, or a bare Name(...) under a dot import.
func pkgCall(call *ast.CallExpr, names map[packageName]bool) (string, bool) {
	switch fun := ast.Unparen(call.Fun).(type) {
	case *ast.SelectorExpr:
		if x, ok := fun.X.(*ast.Ident); ok && names[packageName(x.Name)] {
			return fun.Sel.Name, true
		}
	case *ast.Ident:
		if names[packageName(".")] {
			return fun.Name, true
		}
	}
	return "", false
}

// GoStatements counts bare go statements.
func GoStatements(f *ast.File) int { return len(goSites(f)) }

func goSites(f *ast.File) []token.Pos {
	var sites []token.Pos
	ast.Inspect(f, func(node ast.Node) bool {
		if _, ok := node.(*ast.GoStmt); ok {
			sites = append(sites, node.Pos())
		}
		return true
	})
	return sites
}

// Exits counts calls outside func main that end the process: a
// package-level fatal helper, log.Fatal*, and os.Exit.
func Exits(f *ast.File) (fatal, logFatal, osExit int) {
	a, b, c := exitSites(f)
	return len(a), len(b), len(c)
}

func exitSites(f *ast.File) (fatal, logFatal, osExit []token.Pos) {
	osNames, logNames := localNames(f, "os"), localNames(f, "log")
	for _, decl := range f.Decls {
		if isMain(f, decl) {
			continue
		}
		ast.Inspect(decl, func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok {
				return true
			}
			if id, ok := ast.Unparen(call.Fun).(*ast.Ident); ok && id.Name == "fatal" {
				fatal = append(fatal, call.Pos())
				return true
			}
			if name, ok := pkgCall(call, osNames); ok && name == "Exit" {
				osExit = append(osExit, call.Pos())
			}
			if name, ok := pkgCall(call, logNames); ok {
				switch name {
				case "Fatal", "Fatalf", "Fatalln":
					logFatal = append(logFatal, call.Pos())
				}
			}
			return true
		})
	}
	return fatal, logFatal, osExit
}

func panicSites(f *ast.File) []token.Pos {
	var sites []token.Pos
	ast.Inspect(f, func(node ast.Node) bool {
		if call, ok := node.(*ast.CallExpr); ok {
			if id, ok := ast.Unparen(call.Fun).(*ast.Ident); ok && id.Name == countPanic {
				sites = append(sites, call.Pos())
			}
		}
		return true
	})
	return sites
}

func isNolintDirective(text string) bool {
	if !strings.HasPrefix(text, "//") {
		return false
	}
	text = strings.TrimLeft(text, "/ ")
	if !strings.HasPrefix(text, string(suppressionNolint)) {
		return false
	}
	return len(text) == len(suppressionNolint) || text[len(suppressionNolint)] == ' ' || text[len(suppressionNolint)] == ':'
}

func nosecDirectiveLines(text string, start int) []int {
	if strings.HasPrefix(text, "//gosec:disable") {
		after := strings.TrimPrefix(text, "//gosec:disable")
		if after == "" || after[0] == ' ' {
			return []int{start}
		}
	}
	switch {
	case strings.HasPrefix(text, "//"):
		text = text[2:]
	case strings.HasPrefix(text, "/*"):
		text = strings.TrimSuffix(strings.TrimPrefix(text, "/*"), "*/")
	default:
		return nil
	}
	var lines []int
	for offset, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(strings.TrimLeft(line, " \t\r"), "#nosec") {
			lines = append(lines, start+offset)
		}
	}
	return lines
}

// storeName reports whether an identifier names a store value or type.
func storeName(name string) bool {
	n := strings.ToLower(name)
	return strings.HasSuffix(n, "store") || strings.HasSuffix(n, "kv") || strings.HasSuffix(n, "backend")
}

// lastName is the final identifier of an expression: x, a.b.x, *x, x[i]. A
// conversion to an empty interface preserves the operand's identifier.
func lastName(e ast.Expr) string {
	switch v := e.(type) {
	case *ast.Ident:
		return v.Name
	case *ast.SelectorExpr:
		return v.Sel.Name
	case *ast.StarExpr:
		return lastName(v.X)
	case *ast.ParenExpr:
		return lastName(v.X)
	case *ast.IndexExpr:
		return lastName(v.X)
	case *ast.CallExpr:
		if len(v.Args) == 1 && emptyInterface(v.Fun) {
			return lastName(v.Args[0])
		}
	}
	return ""
}

// emptyInterface reports whether e is any or interface{}.
func emptyInterface(e ast.Expr) bool {
	switch v := e.(type) {
	case *ast.Ident:
		return v.Name == "any"
	case *ast.InterfaceType:
		return v.Methods == nil || len(v.Methods.List) == 0
	case *ast.ParenExpr:
		return emptyInterface(v.X)
	}
	return false
}

// StoreAssertions counts x.(T) where x is a store value or T a store type,
// and type switches on a store value. A store is named for what it is: an
// identifier ending in "store", "kv" or "backend".
func StoreAssertions(f *ast.File) int { return len(storeAssertSites(f)) }

func storeAssertSites(f *ast.File) []token.Pos {
	var sites []token.Pos
	ast.Inspect(f, func(node ast.Node) bool {
		a, ok := node.(*ast.TypeAssertExpr)
		if !ok {
			return true
		}
		if storeName(lastName(a.X)) || (a.Type != nil && storeName(lastName(a.Type))) {
			sites = append(sites, a.Pos())
		}
		return true
	})
	return sites
}

// Imports returns the distinct import paths of a file, in source order.
func Imports(f *ast.File) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(f.Imports))
	for _, spec := range f.Imports {
		p, err := strconv.Unquote(spec.Path.Value)
		if err != nil || seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, p)
	}
	return out
}

// RepeatedCaseLimit is the number of calls of one function with literal
// arguments, in one test, at which the test is a table written out by hand.
const RepeatedCaseLimit = 3

// repeatedCaseSites returns the position of every TestXxx function that
// calls one function RepeatedCaseLimit times or more, each time with
// nothing but literals for arguments, outside any loop or function
// literal. Such calls are cases: the same code run on inputs known when the
// test was written. Calls to test helpers defined in this file and calls into the standard
// or assertion libraries are excluded. Package aliases identify calls to
// code under test; local helper calls, subtests and loops are not cases.
func repeatedCaseSites(f *ast.File) []token.Pos {
	subjects := map[string]bool{}
	for _, spec := range f.Imports {
		p, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			continue
		}
		first, _, _ := strings.Cut(p, "/")
		if strings.Contains(first, ".") && !strings.Contains(p, "testify") {
			for name := range localNames(f, p) {
				subjects[string(name)] = true
			}
		}
	}
	helpers := map[string]bool{}
	for _, decl := range f.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil {
			helpers[fn.Name.Name] = true
		}
	}
	var sites []token.Pos
	for _, decl := range f.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Recv != nil || fn.Body == nil || !strings.HasPrefix(fn.Name.Name, "Test") {
			continue
		}
		local := map[string]bool{}
		ast.Inspect(fn.Body, func(node ast.Node) bool {
			switch n := node.(type) {
			case *ast.AssignStmt:
				if n.Tok == token.DEFINE {
					for _, lhs := range n.Lhs {
						if id, ok := lhs.(*ast.Ident); ok {
							local[id.Name] = true
						}
					}
				}
			case *ast.ValueSpec:
				for _, id := range n.Names {
					local[id.Name] = true
				}
			}
			return true
		})
		calls := map[string]int{}
		ast.Inspect(fn.Body, func(node ast.Node) bool {
			switch n := node.(type) {
			case *ast.FuncLit, *ast.ForStmt, *ast.RangeStmt:
				return false
			case *ast.CallExpr:
				if name := caseCallee(n, subjects); name != "" && !helpers[name] && !local[name] && literalArgs(n.Args) {
					calls[name]++
				}
			}
			return true
		})
		for _, n := range calls {
			if n >= RepeatedCaseLimit {
				sites = append(sites, fn.Pos())
				break
			}
		}
	}
	return sites
}

// caseCallee names the function a call reaches when it could be the code
// under test: a function of this package, or of an imported package that
// can hold it. A method call is not counted: syntax alone cannot tell a
// method under test from a builder being filled.
func caseCallee(call *ast.CallExpr, subjects map[string]bool) string {
	switch fun := call.Fun.(type) {
	case *ast.Ident:
		if isBuiltin(fun.Name) {
			return ""
		}
		return fun.Name
	case *ast.SelectorExpr:
		if x, ok := fun.X.(*ast.Ident); ok && subjects[x.Name] {
			return x.Name + "." + fun.Sel.Name
		}
	}
	return ""
}

func isBuiltin(name string) bool {
	switch name {
	case "len", "cap", "make", "new", "append", "copy", "delete", "panic", "print", "println", "min", "max",
		"string", "int", "int64", "uint", "float64", "byte", "rune", "bool", "error", "any", "clear", "close", "recover":
		return true
	}
	return false
}

// literalArgs reports whether a call has arguments and every one is a
// value written out in place.
func literalArgs(args []ast.Expr) bool {
	if len(args) == 0 {
		return false
	}
	for _, arg := range args {
		if !literal(arg) {
			return false
		}
	}
	return true
}

func literal(e ast.Expr) bool {
	switch v := e.(type) {
	case *ast.BasicLit:
		return true
	case *ast.Ident:
		return v.Name == "true" || v.Name == "false" || v.Name == "nil"
	case *ast.UnaryExpr:
		return literal(v.X)
	case *ast.ParenExpr:
		return literal(v.X)
	case *ast.CompositeLit:
		for _, elt := range v.Elts {
			if kv, ok := elt.(*ast.KeyValueExpr); ok {
				elt = kv.Value
			}
			if !literal(elt) {
				return false
			}
		}
		return true
	}
	return false
}

// Background processes get their output from the owning harness. These direct
// descriptor references and default print functions bypass that routing.
func terminalSites(f *ast.File) []token.Pos {
	osNames, fmtNames, logNames := localNames(f, "os"), localNames(f, "fmt"), localNames(f, "log")
	var sites []token.Pos
	ast.Inspect(f, func(node ast.Node) bool {
		switch n := node.(type) {
		case *ast.SelectorExpr:
			x, ok := n.X.(*ast.Ident)
			if ok && osNames[packageName(x.Name)] && (n.Sel.Name == "Stdout" || n.Sel.Name == "Stderr") {
				sites = append(sites, n.Pos())
			}
			return true
		case *ast.Ident:
			if osNames[packageName(".")] && (n.Name == "Stdout" || n.Name == "Stderr") {
				sites = append(sites, n.Pos())
			}
		case *ast.CallExpr:
			name, fromFmt := pkgCall(n, fmtNames)
			if !fromFmt {
				name, _ = pkgCall(n, logNames)
			}
			switch name {
			case "Print", "Printf", "Println":
				sites = append(sites, n.Pos())
			}
		}
		return true
	})
	return sites
}
