package typed

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"strconv"
)

const (
	checkCheckedSliceBounds     = "checked-slice-bounds"
	checkPositiveTickerInterval = "positive-ticker-interval"
	checkNumericRuneString      = "numeric-rune-string"
)

// checkedSliceBounds reports constant-upper-bound slice expressions `x[:N]` on
// non-constant strings or slices when the enclosing function never checks
// `len(x)`. Fixed-size arrays `[K]T` where `K >= N` are safe at compile time
// and are not reported.
func checkedSliceBounds(p *pass) {
	for _, file := range p.pkg.Files {
		for _, decl := range file.Decls {
			fnDecl, ok := decl.(*ast.FuncDecl)
			if !ok || fnDecl.Body == nil {
				continue
			}
			inspectSliceBoundsInBlock(p, fnDecl.Body)
		}
	}
}

func inspectSliceBoundsInBlock(p *pass, body *ast.BlockStmt) {
	guarded := lenGuardedObjects(p.pkg.Info, body)
	ast.Inspect(body, func(node ast.Node) bool {
		if lit, ok := node.(*ast.FuncLit); ok && lit.Body != nil {
			inspectSliceBoundsInBlock(p, lit.Body)
			return false
		}
		se, ok := node.(*ast.SliceExpr)
		if !ok || se.High == nil {
			return true
		}
		highVal, ok := constIntBound(p.pkg.Info, se.High)
		if !ok || highVal <= 0 {
			return true
		}
		if !isDynamicStringOrSlice(p.pkg.Info, se.X) {
			return true
		}
		obj := targetObject(p.pkg.Info, se.X)
		if obj == nil || guarded[obj] {
			return true
		}
		p.report(se.Pos(), "slice expression [:%d] on %s has no len(%s) bounds check in this function", highVal, obj.Name(), obj.Name())
		return true
	})
}

func lenGuardedObjects(info *types.Info, body *ast.BlockStmt) map[types.Object]bool {
	out := map[types.Object]bool{}
	ast.Inspect(body, func(node ast.Node) bool {
		if _, ok := node.(*ast.FuncLit); ok {
			return false
		}
		call, ok := node.(*ast.CallExpr)
		if !ok || len(call.Args) == 0 {
			return true
		}
		if id, ok := ast.Unparen(call.Fun).(*ast.Ident); ok && id.Name == "len" {
			if builtinObj, ok := info.Uses[id].(*types.Builtin); ok && builtinObj.Name() == "len" {
				if obj := targetObject(info, call.Args[0]); obj != nil {
					out[obj] = true
				}
			}
		}
		fn := callee(info, call)
		if isFunc(fn, "strings", "HasPrefix", "CutPrefix") {
			if obj := targetObject(info, call.Args[0]); obj != nil {
				out[obj] = true
			}
		}
		return true
	})
	return out
}

func constIntBound(info *types.Info, expr ast.Expr) (int64, bool) {
	if tv, ok := info.Types[expr]; ok && tv.Value != nil && tv.Value.Kind() == constant.Int {
		return constant.Int64Val(tv.Value)
	}
	if lit, ok := ast.Unparen(expr).(*ast.BasicLit); ok && lit.Kind == token.INT {
		v, err := strconv.ParseInt(lit.Value, 0, 64)
		return v, err == nil
	}
	return 0, false
}

func isDynamicStringOrSlice(info *types.Info, expr ast.Expr) bool {
	if tv, ok := info.Types[expr]; ok && tv.Value != nil {
		return false
	}
	t := info.TypeOf(expr)
	if t == nil {
		return false
	}
	switch u := types.Unalias(t).Underlying().(type) {
	case *types.Slice:
		return true
	case *types.Basic:
		return u.Kind() == types.String
	default:
		return false
	}
}

func targetObject(info *types.Info, expr ast.Expr) types.Object {
	switch e := ast.Unparen(expr).(type) {
	case *ast.Ident:
		return info.Uses[e]
	case *ast.SelectorExpr:
		if sel, ok := info.Selections[e]; ok {
			return sel.Obj()
		}
		return info.Uses[e.Sel]
	default:
		return nil
	}
}

// positiveTickerInterval reports time.NewTicker and (*time.Ticker).Reset calls
// whose interval is a non-positive constant or an unguarded local/parameter
// duration variable. Passing <= 0 panics at runtime in the standard library.
func positiveTickerInterval(p *pass) {
	for _, file := range p.pkg.Files {
		for _, decl := range file.Decls {
			fnDecl, ok := decl.(*ast.FuncDecl)
			if !ok || fnDecl.Body == nil {
				continue
			}
			recvVar := receiverVar(p.pkg.Info, fnDecl)
			guarded := orderedComparedObjects(p.pkg.Info, fnDecl.Body)
			ast.Inspect(fnDecl.Body, func(node ast.Node) bool {
				call, ok := node.(*ast.CallExpr)
				if !ok || len(call.Args) == 0 {
					return true
				}
				fn := callee(p.pkg.Info, call)
				if !isTickerDurationCall(fn) {
					return true
				}
				arg := call.Args[0]
				if tv, ok := p.pkg.Info.Types[arg]; ok && tv.Value != nil {
					if constant.Sign(tv.Value) <= 0 {
						p.report(call.Pos(), "%s requires a strictly positive duration (> 0); non-positive intervals panic", fn.Name())
					}
					return true
				}
				obj, root := targetAndRootObject(p.pkg.Info, arg)
				if obj == nil || (recvVar != nil && root == recvVar) || guarded[obj] {
					return true
				}
				p.report(call.Pos(), "%s interval %s is not guarded against <= 0; clamp non-positive durations before starting a ticker", fn.Name(), obj.Name())
				return true
			})
		}
	}
}

func isTickerDurationCall(fn *types.Func) bool {
	if fn == nil || fn.Pkg() == nil || fn.Pkg().Path() != "time" {
		return false
	}
	if isFunc(fn, "time", "NewTicker") {
		return true
	}
	sig, ok := fn.Type().(*types.Signature)
	if !ok || sig.Recv() == nil || fn.Name() != "Reset" {
		return false
	}
	t := sig.Recv().Type()
	if ptr, ok := types.Unalias(t).(*types.Pointer); ok {
		t = ptr.Elem()
	}
	named, ok := types.Unalias(t).(*types.Named)
	return ok && named.Obj() != nil && named.Obj().Name() == "Ticker"
}

func receiverVar(info *types.Info, fn *ast.FuncDecl) types.Object {
	if fn.Recv == nil || len(fn.Recv.List) == 0 || len(fn.Recv.List[0].Names) == 0 {
		return nil
	}
	return info.Defs[fn.Recv.List[0].Names[0]]
}

func targetAndRootObject(info *types.Info, expr ast.Expr) (types.Object, types.Object) {
	expr = ast.Unparen(expr)
	if id, ok := expr.(*ast.Ident); ok {
		obj := info.Uses[id]
		return obj, obj
	}
	if sel, ok := expr.(*ast.SelectorExpr); ok {
		_, root := targetAndRootObject(info, sel.X)
		return targetObject(info, sel), root
	}
	return nil, nil
}

func orderedComparedObjects(info *types.Info, body *ast.BlockStmt) map[types.Object]bool {
	out := map[types.Object]bool{}
	ast.Inspect(body, func(node ast.Node) bool {
		switch n := node.(type) {
		case *ast.BinaryExpr:
			switch n.Op {
			case token.LSS, token.LEQ, token.GTR, token.GEQ:
				if o := targetObject(info, n.X); o != nil {
					out[o] = true
				}
				if o := targetObject(info, n.Y); o != nil {
					out[o] = true
				}
			}
		case *ast.CallExpr:
			if id, ok := ast.Unparen(n.Fun).(*ast.Ident); ok && id.Name == "max" {
				for _, arg := range n.Args {
					if o := targetObject(info, arg); o != nil {
						out[o] = true
					}
				}
			}
		}
		return true
	})
	return out
}

// numericRuneString reports `string(rune(x))` conversions on numeric values
// that hold no character literal, which encode the number as a single Unicode
// code point (for example turning 85 into "U") instead of formatting digits.
func numericRuneString(p *pass) {
	for _, file := range p.pkg.Files {
		ast.Inspect(file, func(node ast.Node) bool {
			outer, ok := node.(*ast.CallExpr)
			if !ok || len(outer.Args) != 1 || !isBasicTypeConversion(p.pkg.Info, outer, types.String) {
				return true
			}
			inner, ok := ast.Unparen(outer.Args[0]).(*ast.CallExpr)
			if !ok || len(inner.Args) != 1 || !isBasicTypeConversion(p.pkg.Info, inner, types.Int32) {
				return true
			}
			arg := inner.Args[0]
			if containsCharLiteral(arg) || isRuneOrByteSource(p.pkg.Info, arg) {
				return true
			}
			p.report(outer.Pos(), "string(rune(...)) converts a number to its Unicode code point instead of decimal text; use strconv.Itoa or fmt.Sprintf")
			return true
		})
	}
}

func isBasicTypeConversion(info *types.Info, call *ast.CallExpr, kind types.BasicKind) bool {
	tv, ok := info.Types[call.Fun]
	if !ok || !tv.IsType() {
		return false
	}
	basic, ok := types.Unalias(tv.Type).Underlying().(*types.Basic)
	return ok && basic.Kind() == kind
}

func containsCharLiteral(expr ast.Expr) bool {
	found := false
	ast.Inspect(expr, func(node ast.Node) bool {
		if lit, ok := node.(*ast.BasicLit); ok && lit.Kind == token.CHAR {
			found = true
			return false
		}
		return !found
	})
	return found
}

func isRuneOrByteSource(info *types.Info, expr ast.Expr) bool {
	t := info.TypeOf(expr)
	if t == nil {
		return false
	}
	basic, ok := types.Unalias(t).(interface{ Kind() types.BasicKind })
	if !ok {
		return false
	}
	return basic.Kind() == types.Uint8
}
