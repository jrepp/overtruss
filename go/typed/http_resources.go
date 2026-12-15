package typed

import (
	"go/ast"
	"go/constant"
	"go/types"
)

const (
	checkBoundedHTTPReads   = "bounded-http-reads"
	checkHTTPClientTimeouts = "http-client-timeouts"
)

// boundedHTTPReads reports unbounded reads of net/http Request.Body or
// Response.Body passed directly to io.ReadAll, json.NewDecoder, xml.NewDecoder
// or yaml.NewDecoder without first wrapping the reader in io.LimitReader or
// http.MaxBytesReader.
func boundedHTTPReads(p *pass) {
	p.calls(false, func(call *ast.CallExpr, fn *types.Func) {
		if len(call.Args) == 0 || !isUnboundedBodyConsumer(fn) {
			return
		}
		if kind, ok := httpBodyKind(p.pkg.Info, call.Args[0]); ok {
			p.report(call.Pos(), "%s.%s reads %s without a size limit; wrap in io.LimitReader or http.MaxBytesReader",
				fn.Pkg().Name(), fn.Name(), kind)
		}
	})
}

func isUnboundedBodyConsumer(fn *types.Func) bool {
	return isFunc(fn, "io", "ReadAll") ||
		isFunc(fn, "encoding/json", "NewDecoder") ||
		isFunc(fn, "encoding/xml", "NewDecoder") ||
		isFunc(fn, "gopkg.in/yaml.v3", "NewDecoder") ||
		isFunc(fn, "go.yaml.in/yaml/v3", "NewDecoder")
}

func httpBodyKind(info *types.Info, expr ast.Expr) (string, bool) {
	sel, ok := ast.Unparen(expr).(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "Body" {
		return "", false
	}
	t := info.TypeOf(sel.X)
	if t == nil {
		return "", false
	}
	if ptr, ok := t.(*types.Pointer); ok {
		t = ptr.Elem()
	}
	named, ok := t.(*types.Named)
	if !ok || named.Obj() == nil || named.Obj().Pkg() == nil {
		return "", false
	}
	if named.Obj().Pkg().Path() != "net/http" {
		return "", false
	}
	switch named.Obj().Name() {
	case "Request":
		return "http.Request.Body", true
	case "Response":
		return "http.Response.Body", true
	default:
		return "", false
	}
}

// httpClientTimeouts reports references to net/http.DefaultClient and HTTP
// client literals with absent or compile-time non-positive timeouts, including
// aliases and elided pointer literals. Dynamic durations are not proven safe.
func httpClientTimeouts(p *pass) {
	for _, file := range p.pkg.Files {
		ast.Inspect(file, func(node ast.Node) bool {
			switch n := node.(type) {
			case *ast.Ident:
				if isHTTPDefaultClient(p.pkg.Info, n) {
					p.report(n.Pos(), "http.DefaultClient has no timeout; construct an &http.Client with an explicit Timeout")
				}
			case *ast.CompositeLit:
				fields := httpClientFields(p.pkg.Info.TypeOf(n))
				if fields == nil {
					return true
				}
				timeout := clientTimeoutValue(n, fields)
				if timeout == nil {
					p.report(n.Pos(), "http.Client literal omits Timeout; set Timeout so stalled peers cannot leak goroutines")
				} else if value := p.pkg.Info.Types[ast.Unparen(timeout)].Value; value != nil && constant.Sign(value) <= 0 {
					p.report(n.Pos(), "http.Client Timeout is a non-positive constant and disables the request deadline; set a positive duration")
				}
			}
			return true
		})
	}
}

func isHTTPDefaultClient(info *types.Info, id *ast.Ident) bool {
	v, ok := info.Uses[id].(*types.Var)
	return ok && v.Pkg() != nil && v.Pkg().Path() == "net/http" && v.Name() == "DefaultClient"
}

// httpClientFields follows aliases and implicit pointer elision, but does not
// mistake an unrelated type named Client or a lookalike struct for net/http.
func httpClientFields(t types.Type) *types.Struct {
	if t == nil {
		return nil
	}
	t = types.Unalias(t)
	if ptr, ok := t.(*types.Pointer); ok {
		t = types.Unalias(ptr.Elem())
	}
	named, ok := t.(*types.Named)
	if !ok || named.Obj() == nil || named.Obj().Pkg() == nil ||
		named.Obj().Pkg().Path() != "net/http" || named.Obj().Name() != "Client" {
		return nil
	}
	fields, _ := named.Underlying().(*types.Struct)
	return fields
}

// clientTimeoutValue reads keyed and positional literals from the actual typed
// field order rather than assuming a particular net/http.Client layout.
func clientTimeoutValue(lit *ast.CompositeLit, fields *types.Struct) ast.Expr {
	for i, elt := range lit.Elts {
		if kv, ok := elt.(*ast.KeyValueExpr); ok {
			if id, ok := kv.Key.(*ast.Ident); ok && id.Name == "Timeout" {
				return kv.Value
			}
		} else if i < fields.NumFields() && fields.Field(i).Name() == "Timeout" {
			return elt
		}
	}
	return nil
}
