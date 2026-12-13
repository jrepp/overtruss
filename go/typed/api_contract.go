package typed

import (
	"go/ast"
	"go/token"
	"go/types"
	"strings"
)

const checkValidatedBoundaryDecode = "validated-boundary-decode"

type decodeSite struct {
	pos     token.Pos
	decoder string
	target  types.Object
	name    string
}

// validatedBoundaryDecode reports HTTP handlers that decode a request payload
// into a local variable without calling a validator (such as req.Validate() or
// validate.Struct(req)) in the handler before passing the payload onward.
func validatedBoundaryDecode(p *pass) {
	for _, file := range p.pkg.Files {
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil || !isHTTPHandler(p.pkg.Info, fn) {
				continue
			}
			decodes, validated := inspectHandlerDecodes(p.pkg.Info, fn.Body)
			for _, d := range decodes {
				if !validated[d.target] {
					p.report(d.pos, "HTTP handler decodes %s into %s without validating it; call %s.Validate() or a boundary validator",
						d.decoder, d.name, d.name)
				}
			}
		}
	}
}

func isHTTPHandler(info *types.Info, fn *ast.FuncDecl) bool {
	if fn.Type.Params == nil {
		return false
	}
	var hasWriter, hasRequest bool
	for _, field := range fn.Type.Params.List {
		tv, ok := info.Types[field.Type]
		if !ok {
			continue
		}
		if isNamedType(tv.Type, "net/http", "ResponseWriter") {
			hasWriter = true
		}
		if isNamedType(tv.Type, "net/http", "Request") {
			hasRequest = true
		}
		if isNamedType(tv.Type, "github.com/gin-gonic/gin", "Context") {
			return true
		}
	}
	return hasWriter && hasRequest
}

func isNamedType(t types.Type, pkgPath, typeName string) bool {
	if t == nil {
		return false
	}
	if ptr, ok := types.Unalias(t).(*types.Pointer); ok {
		t = ptr.Elem()
	}
	named, ok := types.Unalias(t).(*types.Named)
	return ok && named.Obj() != nil && named.Obj().Pkg() != nil &&
		named.Obj().Pkg().Path() == pkgPath && named.Obj().Name() == typeName
}

func inspectHandlerDecodes(info *types.Info, body *ast.BlockStmt) ([]decodeSite, map[types.Object]bool) {
	var decodes []decodeSite
	validated := map[types.Object]bool{}
	ast.Inspect(body, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok {
			return true
		}
		if site, ok := boundaryDecodeCall(info, call); ok {
			decodes = append(decodes, site)
			return true
		}
		recordValidationCall(info, call, validated)
		return true
	})
	return decodes, validated
}

func boundaryDecodeCall(info *types.Info, call *ast.CallExpr) (decodeSite, bool) {
	fn := callee(info, call)
	if fn == nil || fn.Pkg() == nil {
		return decodeSite{}, false
	}
	pkgPath := fn.Pkg().Path()
	name := fn.Name()
	var targetExpr ast.Expr
	var label string
	switch {
	case (pkgPath == "encoding/json" || pkgPath == "encoding/xml") && name == "Unmarshal" && len(call.Args) >= 2:
		targetExpr = call.Args[1]
		label = fn.Pkg().Name() + ".Unmarshal"
	case (pkgPath == "encoding/json" || pkgPath == "encoding/xml" || pkgPath == "gopkg.in/yaml.v3" || pkgPath == "go.yaml.in/yaml/v3") && name == "Decode" && len(call.Args) >= 1:
		targetExpr = call.Args[0]
		label = fn.Pkg().Name() + ".Decoder.Decode"
	case pkgPath == "github.com/gin-gonic/gin" && (name == "ShouldBindJSON" || name == "BindJSON" || name == "ShouldBind") && len(call.Args) >= 1:
		targetExpr = call.Args[0]
		label = "gin.Context." + name
	default:
		return decodeSite{}, false
	}
	obj, varName := decodeTargetObject(info, targetExpr)
	if obj == nil {
		return decodeSite{}, false
	}
	return decodeSite{pos: call.Pos(), decoder: label, target: obj, name: varName}, true
}

func decodeTargetObject(info *types.Info, expr ast.Expr) (types.Object, string) {
	e := ast.Unparen(expr)
	if unary, ok := e.(*ast.UnaryExpr); ok && unary.Op == token.AND {
		e = ast.Unparen(unary.X)
	}
	id, ok := e.(*ast.Ident)
	if !ok {
		return nil, ""
	}
	obj := info.Uses[id]
	if obj == nil {
		return nil, ""
	}
	return obj, id.Name
}

func recordValidationCall(info *types.Info, call *ast.CallExpr, validated map[types.Object]bool) {
	if sel, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr); ok {
		methodName := sel.Sel.Name
		if isValidationName(methodName) {
			if obj, _ := decodeTargetObject(info, sel.X); obj != nil {
				validated[obj] = true
			}
			for _, arg := range call.Args {
				if obj, _ := decodeTargetObject(info, arg); obj != nil {
					validated[obj] = true
				}
			}
			return
		}
		if methodName == "Struct" || methodName == "StructCtx" {
			for _, arg := range call.Args {
				if obj, _ := decodeTargetObject(info, arg); obj != nil {
					validated[obj] = true
				}
			}
			return
		}
	}
	if id, ok := ast.Unparen(call.Fun).(*ast.Ident); ok && isValidationName(id.Name) {
		for _, arg := range call.Args {
			if obj, _ := decodeTargetObject(info, arg); obj != nil {
				validated[obj] = true
			}
		}
	}
}

func isValidationName(name string) bool {
	return strings.Contains(strings.ToLower(name), "validate")
}
