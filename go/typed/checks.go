package typed

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"path"
	"sort"
	"strings"

	"github.com/jrepp/overtruss/internal/limits"
)

const mainPackageName = "main"

// Finding is one site a check reports.
type Finding struct {
	Check string
	// File is relative to the module root, slash separated.
	File    string
	Line    int
	Message string
	// Key is the baseline key when it is not the file: a package directory,
	// or a package directory and a type name. Empty means File.
	Key string
	// Weight is how much debt the finding records under its key; zero means
	// one. A finding about a size reports the excess once, weighted, rather
	// than one row per member.
	Weight int
}

// BaselineKey is the key a finding is counted under.
func (f Finding) BaselineKey() string {
	if f.Key != "" {
		return f.Key
	}
	return f.File
}

// Count is the debt a finding records: its weight, at least one.
func (f Finding) Count() int { return max(1, f.Weight) }

// pass is what a check sees: one typed package and a way to report.
type pass struct {
	pkg    *Package
	limits limits.Config
	report func(pos token.Pos, format string, args ...any)
	// reportKeyed reports under a baseline key of the check's choosing,
	// with a weight.
	reportKeyed func(pos token.Pos, key string, weight int, format string, args ...any)
}

const (
	checkWallClock         = "wall-clock"
	checkContextRoots      = "context-roots"
	checkEnvReads          = "env-reads"
	checkErrorBoundary     = "error-boundary"
	checkAPILeak           = "api-leak"
	checkUntypedShape      = "untyped-shape"
	checkNamedDomainValues = "named-domain-values"
	checkBareID            = "bare-id"
	checkLiteralKeys       = "literal-keys"
	checkAnyRoundTrip      = "any-round-trip"
	checkPackageCohesion   = "package-cohesion"
	checkGodType           = "god-type"
	checkLargeFile         = "large-file"
	checkReExport          = "re-export"
	checkPackageContract   = "package-contract"
)

// CheckSpec registers one typed check and optional limit validation.
type CheckSpec struct {
	Name     string
	Run      func(*pass)
	Validate func(limits.Config) (limits.Config, error)
}

func validateLargeFileLimits(configured limits.Config) (limits.Config, error) {
	if configured.FileLines == 0 {
		configured.FileLines = limits.DefaultFileLines
	}
	if configured.FileLines < limits.MinFileLines || configured.FileLines > limits.MaxFileLines {
		return configured, fmt.Errorf("file_lines must be between %d and %d", limits.MinFileLines, limits.MaxFileLines)
	}
	for _, override := range configured.Paths {
		if n := override.FileLines; n != 0 && (n < limits.MinFileLines || n > limits.MaxFileLines) {
			return configured, fmt.Errorf("file_lines for %s must be between %d and %d", override.Path, limits.MinFileLines, limits.MaxFileLines)
		}
	}
	return configured, nil
}

func registeredChecks() []CheckSpec {
	return []CheckSpec{
		{Name: checkWallClock, Run: wallClock},
		{Name: checkContextRoots, Run: contextRoots},
		{Name: checkEnvReads, Run: envReads},
		{Name: checkErrorBoundary, Run: errorBoundary},
		{Name: checkAPILeak, Run: apiLeak},
		{Name: checkUntypedShape, Run: untypedShape},
		{Name: checkNamedDomainValues, Run: namedDomainValues},
		{Name: checkBareID, Run: bareID},
		{Name: checkLiteralKeys, Run: literalKeys},
		{Name: checkAnyRoundTrip, Run: anyRoundTrip},
		{Name: checkPackageCohesion, Run: packageCohesion},
		{Name: checkGodType, Run: godType},
		{Name: checkLargeFile, Run: largeFile, Validate: validateLargeFileLimits},
		{Name: checkReExport, Run: reExport},
		{Name: checkPackageContract, Run: packageContract},
		{Name: checkBoundedHTTPReads, Run: boundedHTTPReads},
		{Name: checkHTTPClientTimeouts, Run: httpClientTimeouts},
		{Name: checkReentrantMutex, Run: reentrantMutex},
		{Name: checkAliveInCleanupWrites, Run: aliveInCleanupWrites},
		{Name: checkCheckedSliceBounds, Run: checkedSliceBounds},
		{Name: checkPositiveTickerInterval, Run: positiveTickerInterval},
		{Name: checkNumericRuneString, Run: numericRuneString},
		{Name: checkStructuredURLConstruction, Run: structuredURLConstruction},
		{Name: checkValidatedBoundaryDecode, Run: validatedBoundaryDecode},
	}
}

func specFor(name string) (CheckSpec, bool) {
	for _, spec := range registeredChecks() {
		if spec.Name == name {
			return spec, true
		}
	}
	return CheckSpec{}, false
}

// Checks lists the check names, sorted.
func Checks() []string {
	specs := registeredChecks()
	names := make([]string, 0, len(specs))
	for _, spec := range specs {
		names = append(names, spec.Name)
	}
	sort.Strings(names)
	return names
}

// Known reports whether name is a check this package runs.
func Known(name string) bool {
	_, ok := specFor(name)
	return ok
}

// Run applies the named checks to the packages and returns their findings
// ordered by check, file and line.
func Run(pkgs []*Package, names []string) ([]Finding, error) {
	return RunWithLimits(pkgs, names, limits.Config{})
}

// RunWithLimits applies project thresholds to the named checks.
func RunWithLimits(pkgs []*Package, names []string, configured limits.Config) ([]Finding, error) {
	selected := make([]CheckSpec, 0, len(names))
	for _, name := range names {
		spec, ok := specFor(name)
		if !ok {
			return nil, fmt.Errorf("trusstyped: unknown check %q (known: %s)", name, strings.Join(Checks(), ", "))
		}
		if spec.Validate != nil {
			var err error
			configured, err = spec.Validate(configured)
			if err != nil {
				return nil, err
			}
		}
		selected = append(selected, spec)
	}
	var out []Finding
	for _, pkg := range pkgs {
		for _, spec := range selected {
			name := spec.Name
			keyed := func(pos token.Pos, key string, weight int, format string, args ...any) {
				at := pkg.Fset.PositionFor(pos, false)
				out = append(out, Finding{Check: name, File: path.Join(pkg.Dir, path.Base(strings.ReplaceAll(at.Filename, `\`, "/"))),
					Line: at.Line, Message: fmt.Sprintf(format, args...), Key: key, Weight: weight})
			}
			spec.Run(&pass{pkg: pkg, limits: configured, reportKeyed: keyed, report: func(pos token.Pos, format string, args ...any) {
				keyed(pos, "", 0, format, args...)
			}})
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Check != b.Check {
			return a.Check < b.Check
		}
		if a.File != b.File {
			return a.File < b.File
		}
		return a.Line < b.Line
	})
	return out, nil
}

// callee returns the package-level function or method a call reaches, or
// nil for a call through a value, a conversion or a builtin. An explicitly
// instantiated generic function is resolved through its base identifier.
func callee(info *types.Info, call *ast.CallExpr) *types.Func {
	fun := ast.Unparen(call.Fun)
	if idx, ok := fun.(*ast.IndexExpr); ok {
		fun = idx.X
	}
	var id *ast.Ident
	switch f := fun.(type) {
	case *ast.Ident:
		id = f
	case *ast.SelectorExpr:
		id = f.Sel
	default:
		return nil
	}
	fn, _ := info.Uses[id].(*types.Func)
	return fn
}

// isFunc reports whether fn is the package-level function pkgPath.name for
// one of names. The answer follows the object, so an aliased or dot import
// is still the same function and a local value named like the package is
// not.
func isFunc(fn *types.Func, pkgPath string, names ...string) bool {
	if fn == nil || fn.Pkg() == nil || fn.Pkg().Path() != pkgPath {
		return false
	}
	if sig, ok := fn.Type().(*types.Signature); !ok || sig.Recv() != nil {
		return false
	}
	for _, name := range names {
		if fn.Name() == name {
			return true
		}
	}
	return false
}

// isMain reports whether decl is func main of a main package: the one
// place a process's lifetime, clock and environment begin.
func (p *pass) isMain(decl ast.Decl) bool {
	fn, ok := decl.(*ast.FuncDecl)
	return ok && fn.Recv == nil && fn.Name.Name == mainPackageName && p.pkg.Types.Name() == mainPackageName
}

// calls visits every call in the package with the function it reaches,
// leaving out func main when skipMain is set.
func (p *pass) calls(skipMain bool, visit func(call *ast.CallExpr, fn *types.Func)) {
	for _, file := range p.pkg.Files {
		for _, decl := range file.Decls {
			if skipMain && p.isMain(decl) {
				continue
			}
			ast.Inspect(decl, func(node ast.Node) bool {
				if call, ok := node.(*ast.CallExpr); ok {
					if fn := callee(p.pkg.Info, call); fn != nil {
						visit(call, fn)
					}
				}
				return true
			})
		}
	}
}

// wallClock reports direct reads of the wall clock.
func wallClock(p *pass) {
	p.calls(false, func(call *ast.CallExpr, fn *types.Func) {
		if isFunc(fn, "time", "Now", "Since", "Until") {
			p.report(call.Pos(), "time.%s reads the wall clock; take the time as an argument or read an injected clock", fn.Name())
		}
	})
}

// contextRoots reports new context roots outside func main.
func contextRoots(p *pass) {
	for _, file := range p.pkg.Files {
		for _, decl := range file.Decls {
			if p.isMain(decl) {
				continue
			}
			ast.Inspect(decl, func(node ast.Node) bool {
				call, ok := node.(*ast.CallExpr)
				if !ok {
					return true
				}
				fn := callee(p.pkg.Info, call)
				if !isFunc(fn, "context", "Background", "TODO") {
					return true
				}
				if fn.Name() == "Background" && p.contextAdapter(decl, call) {
					return true
				}
				p.report(call.Pos(), "context.%s starts a new root outside func main; accept a context.Context instead", fn.Name())
				return true
			})
		}
	}
}

// contextAdapter permits a legacy exported API to forward to its Context
// form. It must be the entire function body, pass context.Background to the
// first parameter, and forward each other parameter unchanged and in order.
func (p *pass) contextAdapter(decl ast.Decl, root *ast.CallExpr) bool {
	fn, ok := decl.(*ast.FuncDecl)
	if !ok || fn.Recv != nil || fn.Body == nil || !p.exportedAPI(fn) || len(fn.Body.List) != 1 {
		return false
	}
	ret, ok := fn.Body.List[0].(*ast.ReturnStmt)
	if !ok || len(ret.Results) != 1 {
		return false
	}
	forward, ok := ast.Unparen(ret.Results[0]).(*ast.CallExpr)
	if !ok {
		return false
	}
	callerObject := p.pkg.Info.Defs[fn.Name]
	if callerObject == nil {
		return false
	}
	caller, ok := callerObject.Type().(*types.Signature)
	if !ok {
		return false
	}
	forwarded := callee(p.pkg.Info, forward)
	if forwarded == nil || forwarded.Pkg() != p.pkg.Types || forwarded.Name() != fn.Name.Name+"Context" {
		return false
	}
	sig, ok := forwarded.Type().(*types.Signature)
	if !ok || sig.Params().Len() != caller.Params().Len()+1 || !isContextType(sig.Params().At(0).Type()) {
		return false
	}
	if ast.Unparen(forward.Args[0]) != root {
		return false
	}
	if len(forward.Args) != caller.Params().Len()+1 {
		return false
	}
	for i := range caller.Params().Len() {
		param := caller.Params().At(i)
		if param.Name() == "" {
			return false
		}
		arg, ok := ast.Unparen(forward.Args[i+1]).(*ast.Ident)
		if !ok || p.pkg.Info.Uses[arg] != param {
			return false
		}
	}
	return true
}

func isContextType(t types.Type) bool {
	named, ok := types.Unalias(t).(*types.Named)
	return ok && named.Obj().Pkg() != nil && named.Obj().Pkg().Path() == "context" && named.Obj().Name() == "Context"
}

// envReads reports environment reads outside func main.
func envReads(p *pass) {
	p.calls(true, func(call *ast.CallExpr, fn *types.Func) {
		if isFunc(fn, "os", "Getenv", "LookupEnv", "Environ") {
			p.report(call.Pos(), "os.%s reads the environment below the composition root; read it in func main and pass it down", fn.Name())
		}
	})
}

// isError reports whether t is the predeclared error interface.
func isError(t types.Type) bool {
	return t != nil && types.Identical(t, types.Universe.Lookup("error").Type())
}

// errorBoundary reports an exported function that hands its caller an
// error from another package as it received it: `return other.F()`, or
// `return err` where err was last assigned from such a call. The caller
// then sees a message that names neither this package nor what it was
// doing. Calls into the same package are left alone: wrapping belongs at
// the boundary, once.
func errorBoundary(p *pass) {
	for _, file := range p.pkg.Files {
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil || !p.exportedAPI(fn) || !returnsError(p.pkg.Info, fn) {
				continue
			}
			p.boundaryReturns(fn)
		}
	}
}

// exportedAPI reports whether fn is callable from another package: an
// exported function, or an exported method of an exported type.
func (p *pass) exportedAPI(fn *ast.FuncDecl) bool {
	if !fn.Name.IsExported() || p.pkg.Types.Name() == mainPackageName {
		return false
	}
	if fn.Recv == nil || len(fn.Recv.List) == 0 {
		return true
	}
	recv := ast.Unparen(fn.Recv.List[0].Type)
	if star, ok := recv.(*ast.StarExpr); ok {
		recv = ast.Unparen(star.X)
	}
	if idx, ok := recv.(*ast.IndexExpr); ok {
		recv = idx.X
	}
	if idx, ok := recv.(*ast.IndexListExpr); ok {
		recv = idx.X
	}
	id, ok := recv.(*ast.Ident)
	return ok && id.IsExported()
}

func returnsError(info *types.Info, fn *ast.FuncDecl) bool {
	if fn.Type.Results == nil {
		return false
	}
	for _, field := range fn.Type.Results.List {
		if tv, ok := info.Types[field.Type]; ok && isError(tv.Type) {
			return true
		}
	}
	return false
}

// foreignErrorCall reports the function when e is a call into another
// package whose last result is an error.
func (p *pass) foreignErrorCall(e ast.Expr) *types.Func {
	call, ok := ast.Unparen(e).(*ast.CallExpr)
	if !ok {
		return nil
	}
	fn := callee(p.pkg.Info, call)
	if fn == nil || fn.Pkg() == nil || fn.Pkg() == p.pkg.Types {
		return nil
	}
	sig, ok := fn.Type().(*types.Signature)
	if !ok || sig.Results().Len() == 0 {
		return nil
	}
	if last := sig.Results().At(sig.Results().Len() - 1); !isError(last.Type()) {
		return nil
	}
	if wraps(fn) {
		return nil
	}
	return fn
}

// wraps reports whether fn builds or annotates an error itself, so its
// result is already this package's own statement of what went wrong.
func wraps(fn *types.Func) bool {
	switch fn.Pkg().Path() {
	case "errors":
		return true
	case "fmt":
		return fn.Name() == "Errorf"
	}
	return false
}

// boundaryReturns walks one function body in source order, tracking which
// error variables currently hold another package's error unwrapped, and
// reports each return that hands one out. Nested function literals are
// their own functions and are not followed.
func (p *pass) boundaryReturns(fn *ast.FuncDecl) {
	held := map[types.Object]*types.Func{}
	ast.Inspect(fn.Body, func(node ast.Node) bool {
		switch n := node.(type) {
		case *ast.FuncLit:
			return false
		case *ast.AssignStmt:
			p.trackAssign(n, held)
		case *ast.ReturnStmt:
			for _, result := range n.Results {
				if src := p.foreignErrorCall(result); src != nil {
					p.report(result.Pos(), "%s returns the error of %s.%s unwrapped", fn.Name.Name, src.Pkg().Name(), src.Name())
					continue
				}
				id, ok := ast.Unparen(result).(*ast.Ident)
				if !ok {
					continue
				}
				if src := held[p.pkg.Info.Uses[id]]; src != nil {
					p.report(result.Pos(), "%s returns the error of %s.%s unwrapped", fn.Name.Name, src.Pkg().Name(), src.Name())
				}
			}
		}
		return true
	})
}

// trackAssign records what an assignment does to the error variables on
// its left: a call into another package makes the last one a held foreign
// error, anything else clears it.
func (p *pass) trackAssign(assign *ast.AssignStmt, held map[types.Object]*types.Func) {
	for _, lhs := range assign.Lhs {
		if obj := p.object(lhs); obj != nil {
			delete(held, obj)
		}
	}
	if len(assign.Rhs) != 1 || len(assign.Lhs) == 0 {
		return
	}
	src := p.foreignErrorCall(assign.Rhs[0])
	if src == nil {
		return
	}
	if obj := p.object(assign.Lhs[len(assign.Lhs)-1]); obj != nil && isError(obj.Type()) {
		held[obj] = src
	}
}

// object returns the variable an assignment target names, or nil.
func (p *pass) object(e ast.Expr) types.Object {
	id, ok := ast.Unparen(e).(*ast.Ident)
	if !ok || id.Name == "_" {
		return nil
	}
	if obj := p.pkg.Info.Defs[id]; obj != nil {
		return obj
	}
	return p.pkg.Info.Uses[id]
}

// exportedTypes visits every type a package shows its importers: the
// signatures of exported functions and methods, the exported fields of
// exported structs, the methods of exported interfaces, and the types of
// exported variables. what says which part of the API holds the type. A
// main package has no importers and is skipped.
func (p *pass) exportedTypes(visit func(pos token.Pos, what string, t types.Type)) {
	if p.pkg.Types.Name() == mainPackageName {
		return
	}
	scope := p.pkg.Types.Scope()
	for _, name := range scope.Names() {
		obj := scope.Lookup(name)
		if !obj.Exported() {
			continue
		}
		switch o := obj.(type) {
		case *types.Func:
			visit(o.Pos(), "func "+o.Name(), o.Type())
		case *types.Var:
			visit(o.Pos(), "var "+o.Name(), o.Type())
		case *types.TypeName:
			p.exportedTypeParts(o, visit)
		}
	}
}

// exportedTypeParts walks a named API type's exported methods and fields;
// aliases expose the target type declared elsewhere.
func (p *pass) exportedTypeParts(o *types.TypeName, visit func(pos token.Pos, what string, t types.Type)) {
	named, ok := o.Type().(*types.Named)
	if !ok {
		return
	}
	for method := range named.Methods() {
		if method.Exported() {
			visit(method.Pos(), "method "+o.Name()+"."+method.Name(), method.Type())
		}
	}
	switch under := named.Underlying().(type) {
	case *types.Struct:
		for field := range under.Fields() {
			if field.Exported() {
				visit(field.Pos(), "field "+o.Name()+"."+field.Name(), field.Type())
			}
		}
	case *types.Interface:
		for method := range under.ExplicitMethods() {
			if method.Exported() {
				visit(method.Pos(), "method "+o.Name()+"."+method.Name(), method.Type())
			}
		}
	default:
		visit(o.Pos(), "type "+o.Name(), under)
	}
}

// walkType visits t and every type it is built from, without entering the
// definition of a named type: a named type is a boundary someone drew.
func walkType(t types.Type, visit func(types.Type)) {
	visit(t)
	switch tt := types.Unalias(t).(type) {
	case *types.Pointer:
		walkType(tt.Elem(), visit)
	case *types.Slice:
		walkType(tt.Elem(), visit)
	case *types.Array:
		walkType(tt.Elem(), visit)
	case *types.Chan:
		walkType(tt.Elem(), visit)
	case *types.Map:
		walkType(tt.Key(), visit)
		walkType(tt.Elem(), visit)
	case *types.Signature:
		for v := range tt.Params().Variables() {
			walkType(v.Type(), visit)
		}
		for v := range tt.Results().Variables() {
			walkType(v.Type(), visit)
		}
	case *types.Struct:
		for field := range tt.Fields() {
			walkType(field.Type(), visit)
		}
	case *types.Named:
		for arg := range tt.TypeArgs().Types() {
			walkType(arg, visit)
		}
	}
}

// foreign reports whether a package path is outside both the standard
// library and the module under analysis: a dependency someone chose. A
// dependency's type is not another path to a name this module owns.
func (p *pass) foreign(pkgPath string) bool {
	first, _, _ := strings.Cut(pkgPath, "/")
	if !strings.Contains(first, ".") {
		return false
	}
	return pkgPath != p.pkg.Module && !strings.HasPrefix(pkgPath, p.pkg.Module+"/")
}

// apiLeak reports each part of a package's exported API that shows a type
// from another module. Every importer of the package then depends on that
// module too, and the package can no longer change the dependency without
// changing its callers.
func apiLeak(p *pass) {
	p.exportedTypes(func(pos token.Pos, what string, t types.Type) {
		seen := map[string]bool{}
		walkType(t, func(part types.Type) {
			named, ok := types.Unalias(part).(*types.Named)
			if !ok || named.Obj().Pkg() == nil || !p.foreign(named.Obj().Pkg().Path()) {
				return
			}
			name := named.Obj().Pkg().Name() + "." + named.Obj().Name()
			if !seen[name] {
				seen[name] = true
				p.report(pos, "%s exposes %s of %s; own the type at this boundary", what, name, named.Obj().Pkg().Path())
			}
		})
	})
}

// untypedShape reports each part of a package's exported API that passes a
// map from string to any value: a shape the reader has to remember and the
// compiler cannot check.
func untypedShape(p *pass) {
	p.exportedTypes(func(pos token.Pos, what string, t types.Type) {
		reported := false
		walkType(t, func(part types.Type) {
			m, ok := types.Unalias(part).(*types.Map)
			if !ok || reported {
				return
			}
			key, isBasic := m.Key().Underlying().(*types.Basic)
			elem, isInterface := m.Elem().Underlying().(*types.Interface)
			if isBasic && key.Kind() == types.String && isInterface && elem.Empty() {
				reported = true
				p.report(pos, "%s passes map[string]any; give the shape a struct type", what)
			}
		})
	})
}

// identifierName reports whether a parameter, result or field is named as
// an identifier: id, ID, or a name ending in ID, Id, IDs or Ids.
func identifierName(name string) bool {
	if strings.EqualFold(name, "id") || strings.EqualFold(name, "ids") {
		return true
	}
	for _, suffix := range []string{"ID", "Id", "IDs", "Ids"} {
		if strings.HasSuffix(name, suffix) {
			return true
		}
	}
	return false
}

// bareKind names the predeclared string or integer type t is, looking
// through a pointer and a slice so a list of identifiers counts like one.
// It returns "" for anything else, a defined type above all: a defined
// type is the fix.
func bareKind(t types.Type) string {
	switch tt := types.Unalias(t).(type) {
	case *types.Pointer:
		return bareKind(tt.Elem())
	case *types.Slice:
		return bareKind(tt.Elem())
	case *types.Basic:
		if tt.Info()&(types.IsString|types.IsInteger) != 0 {
			return tt.Name()
		}
	}
	return ""
}

// bareID reports each identifier a package's exported API passes as a bare
// string or integer: a parameter or result of an exported function or
// method, or an exported field. Two identifiers of the same bare type can
// be swapped at a call site and still compile; a defined type per kind of
// thing makes the compiler refuse.
func bareID(p *pass) {
	if p.pkg.Types.Name() == mainPackageName {
		return
	}
	flag := func(v *types.Var, where string) {
		if kind := bareKind(v.Type()); kind != "" && identifierName(v.Name()) {
			p.report(v.Pos(), "%s passes %s as a bare %s; give the identifier a defined type", where, v.Name(), kind)
		}
	}
	signature := func(where string, t types.Type) {
		sig, ok := t.(*types.Signature)
		if !ok {
			return
		}
		for v := range sig.Params().Variables() {
			flag(v, where)
		}
		for v := range sig.Results().Variables() {
			flag(v, where)
		}
	}
	scope := p.pkg.Types.Scope()
	for _, name := range scope.Names() {
		obj := scope.Lookup(name)
		if !obj.Exported() {
			continue
		}
		switch o := obj.(type) {
		case *types.Func:
			signature("func "+o.Name(), o.Type())
		case *types.TypeName:
			named, ok := o.Type().(*types.Named)
			if !ok {
				continue
			}
			for method := range named.Methods() {
				if method.Exported() {
					signature("method "+o.Name()+"."+method.Name(), method.Type())
				}
			}
			switch under := named.Underlying().(type) {
			case *types.Struct:
				for field := range under.Fields() {
					if field.Exported() {
						flag(field, "type "+o.Name())
					}
				}
			case *types.Interface:
				for method := range under.ExplicitMethods() {
					if method.Exported() {
						signature("method "+o.Name()+"."+method.Name(), method.Type())
					}
				}
			}
		}
	}
}

// bareStringMap reports whether t is a map this module could give typed
// keys: its key is the predeclared string type, and the map type is not one
// another module defined (http.Header is its owner's to change).
func (p *pass) bareStringMap(t types.Type) bool {
	if t == nil {
		return false
	}
	if named, ok := types.Unalias(t).(*types.Named); ok && named.Obj().Pkg() != nil {
		if path := named.Obj().Pkg().Path(); path != p.pkg.Module && !strings.HasPrefix(path, p.pkg.Module+"/") {
			return false
		}
	}
	m, ok := t.Underlying().(*types.Map)
	if !ok {
		return false
	}
	key, ok := types.Unalias(m.Key()).(*types.Basic)
	return ok && key.Kind() == types.String
}

// stringLiteral reports whether e is a string literal.
func stringLiteral(e ast.Expr) bool {
	lit, ok := ast.Unparen(e).(*ast.BasicLit)
	return ok && lit.Kind == token.STRING
}

// literalKeys reports a map with bare string keys that the code addresses
// by string literal: built with literal keys, or indexed by one. Keys
// written in the source are keys the author knows, so the shape is known:
// it is a struct, or, when the map is truly open, a map over a defined key
// type with named constants. One finding per map literal and per index.
func literalKeys(p *pass) {
	for _, file := range p.pkg.Files {
		ast.Inspect(file, func(node ast.Node) bool {
			switch n := node.(type) {
			case *ast.CompositeLit:
				if !p.bareStringMap(p.pkg.Info.TypeOf(n)) {
					return true
				}
				for _, elt := range n.Elts {
					if kv, ok := elt.(*ast.KeyValueExpr); ok && stringLiteral(kv.Key) {
						p.report(n.Pos(), "map built with literal string keys; give the shape a struct, or the keys a defined type")
						break
					}
				}
			case *ast.IndexExpr:
				if stringLiteral(n.Index) && p.bareStringMap(p.pkg.Info.TypeOf(n.X)) {
					p.report(n.Pos(), "map indexed by a string literal; give the shape a struct, or the keys a defined type")
				}
			}
			return true
		})
	}
}

// emptyInterface reports whether t is written as any. A named empty
// interface (a framework's message type, say) is its owner's contract, and
// a method that must satisfy it has no type parameter to declare.
func emptyInterface(t types.Type) bool {
	if t == nil {
		return false
	}
	iface, ok := types.Unalias(t).(*types.Interface)
	return ok && iface.Empty()
}

// anyRoundTrip reports a type that was erased only to be recovered: a
// type assertion applied directly to the result of calling one of the
// module's own functions that returns any, and a type switch on a
// function's own any parameter. In the first the caller knows the type the
// function would not say; in the second the function knows the types its
// signature would not say. Both are a type parameter, or an interface with
// methods, that was not declared.
func anyRoundTrip(p *pass) {
	for _, file := range p.pkg.Files {
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			params := p.anyParams(fn)
			ast.Inspect(fn.Body, func(node ast.Node) bool {
				switch n := node.(type) {
				case *ast.TypeAssertExpr:
					if n.Type != nil {
						p.assertedCall(n)
					}
				case *ast.TypeSwitchStmt:
					if id := switchedIdent(n); id != nil && params[p.pkg.Info.Uses[id]] {
						p.report(n.Pos(), "%s switches on the type of its any parameter %s; declare a type parameter or an interface with methods", fn.Name.Name, id.Name)
					}
				}
				return true
			})
		}
	}
}

// anyParams returns the parameters of fn declared as any.
func (p *pass) anyParams(fn *ast.FuncDecl) map[types.Object]bool {
	out := map[types.Object]bool{}
	for _, field := range fn.Type.Params.List {
		for _, name := range field.Names {
			if obj := p.pkg.Info.Defs[name]; obj != nil && emptyInterface(obj.Type()) {
				out[obj] = true
			}
		}
	}
	return out
}

// switchedIdent returns x from `switch x.(type)` or `switch v := x.(type)`.
func switchedIdent(sw *ast.TypeSwitchStmt) *ast.Ident {
	var expr ast.Expr
	switch stmt := sw.Assign.(type) {
	case *ast.ExprStmt:
		expr = stmt.X
	case *ast.AssignStmt:
		if len(stmt.Rhs) == 1 {
			expr = stmt.Rhs[0]
		}
	}
	assert, ok := ast.Unparen(expr).(*ast.TypeAssertExpr)
	if !ok {
		return nil
	}
	id, _ := ast.Unparen(assert.X).(*ast.Ident)
	return id
}

// assertedCall reports f(...).(T) where f is a function of this module
// whose result is any. Foreign functions cannot be made generic here.
func (p *pass) assertedCall(assert *ast.TypeAssertExpr) {
	call, ok := ast.Unparen(assert.X).(*ast.CallExpr)
	if !ok {
		return
	}
	fn := callee(p.pkg.Info, call)
	if fn == nil || fn.Pkg() == nil || p.foreign(fn.Pkg().Path()) || !strings.Contains(fn.Pkg().Path(), ".") {
		return
	}
	sig, ok := fn.Type().(*types.Signature)
	if !ok || sig.Results().Len() != 1 || !emptyInterface(sig.Results().At(0).Type()) {
		return
	}
	p.report(assert.Pos(), "the any result of %s.%s is asserted to a type at once; give %s a type parameter", fn.Pkg().Name(), fn.Name(), fn.Name())
}
