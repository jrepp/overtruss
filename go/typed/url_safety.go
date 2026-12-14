package typed

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"strings"
)

const checkStructuredURLConstruction = "structured-url-construction"

// structuredURLConstruction reports net/url.Parse and net/http.NewRequest*
// calls whose URL string interpolates unescaped dynamic path segments via
// fmt.Sprintf or `+` concatenation, where `#`, `?` or `..` in an input segment
// can cross into the URI query, fragment or parent path.
func structuredURLConstruction(p *pass) {
	for _, file := range p.pkg.Files {
		for _, decl := range file.Decls {
			fnDecl, ok := decl.(*ast.FuncDecl)
			if !ok || fnDecl.Body == nil {
				continue
			}
			assigns := localAssignments(p.pkg.Info, fnDecl.Body)
			ast.Inspect(fnDecl.Body, func(node ast.Node) bool {
				call, ok := node.(*ast.CallExpr)
				if !ok {
					return true
				}
				urlArg := urlSinkArg(p.pkg.Info, call)
				if urlArg == nil {
					return true
				}
				resolved := resolveAssignedExpr(p.pkg.Info, urlArg, assigns)
				if hasUnescapedURLPathInterpolation(p.pkg.Info, resolved) {
					p.report(call.Pos(), "URL passed to %s interpolates unescaped dynamic path segments; use url.URL, url.JoinPath or url.PathEscape", sinkCallName(p.pkg.Info, call))
				}
				return true
			})
		}
	}
}

func localAssignments(info *types.Info, body *ast.BlockStmt) map[types.Object]ast.Expr {
	out := map[types.Object]ast.Expr{}
	ast.Inspect(body, func(node ast.Node) bool {
		assign, ok := node.(*ast.AssignStmt)
		if !ok || len(assign.Lhs) != len(assign.Rhs) {
			return true
		}
		for i, lhs := range assign.Lhs {
			id, ok := ast.Unparen(lhs).(*ast.Ident)
			if !ok {
				continue
			}
			obj := info.Defs[id]
			if obj == nil {
				obj = info.Uses[id]
			}
			if obj != nil {
				out[obj] = assign.Rhs[i]
			}
		}
		return true
	})
	return out
}

func resolveAssignedExpr(info *types.Info, expr ast.Expr, assigns map[types.Object]ast.Expr) ast.Expr {
	expr = ast.Unparen(expr)
	id, ok := expr.(*ast.Ident)
	if !ok {
		return expr
	}
	if rhs, ok := assigns[info.Uses[id]]; ok {
		return ast.Unparen(rhs)
	}
	return expr
}

func urlSinkArg(info *types.Info, call *ast.CallExpr) ast.Expr {
	fn := callee(info, call)
	if isFunc(fn, "net/url", "Parse") && len(call.Args) >= 1 {
		return call.Args[0]
	}
	if isFunc(fn, "net/http", "NewRequest") && len(call.Args) >= 2 {
		return call.Args[1]
	}
	if isFunc(fn, "net/http", "NewRequestWithContext") && len(call.Args) >= 3 {
		return call.Args[2]
	}
	return nil
}

func sinkCallName(info *types.Info, call *ast.CallExpr) string {
	fn := callee(info, call)
	if fn == nil || fn.Pkg() == nil {
		return "URL parser"
	}
	return fn.Pkg().Name() + "." + fn.Name()
}

func hasUnescapedURLPathInterpolation(info *types.Info, expr ast.Expr) bool {
	switch e := ast.Unparen(expr).(type) {
	case *ast.CallExpr:
		fn := callee(info, e)
		if !isFunc(fn, "fmt", "Sprintf") || len(e.Args) < 2 {
			return false
		}
		fmtLit, ok := constStringVal(info, e.Args[0])
		if !ok || strings.Count(fmtLit, "/") < 3 {
			return false
		}
		for _, arg := range e.Args[1:] {
			if isUnescapedDynamicString(info, arg) {
				return true
			}
		}
		return false

	case *ast.BinaryExpr:
		if e.Op != token.ADD {
			return false
		}
		parts := flattenAddChain(e)
		for i := 1; i < len(parts); i++ {
			if isUnescapedDynamicString(info, parts[i]) {
				return true
			}
		}
		return false
	}
	return false
}

func flattenAddChain(expr ast.Expr) []ast.Expr {
	bin, ok := ast.Unparen(expr).(*ast.BinaryExpr)
	if !ok || bin.Op != token.ADD {
		return []ast.Expr{ast.Unparen(expr)}
	}
	return append(flattenAddChain(bin.X), flattenAddChain(bin.Y)...)
}

func constStringVal(info *types.Info, expr ast.Expr) (string, bool) {
	tv, ok := info.Types[expr]
	if !ok || tv.Value == nil || tv.Value.Kind() != constant.String {
		return "", false
	}
	return constant.StringVal(tv.Value), true
}

func isUnescapedDynamicString(info *types.Info, expr ast.Expr) bool {
	expr = ast.Unparen(expr)
	if tv, ok := info.Types[expr]; ok && tv.Value != nil {
		return false
	}
	t := info.TypeOf(expr)
	if t == nil {
		return false
	}
	basic, ok := types.Unalias(t).Underlying().(*types.Basic)
	if !ok || basic.Kind() != types.String {
		return false
	}
	call, ok := expr.(*ast.CallExpr)
	if !ok {
		return true
	}
	fn := callee(info, call)
	return !isFunc(fn, "net/url", "PathEscape", "QueryEscape")
}
