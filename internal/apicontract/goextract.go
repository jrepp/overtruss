package apicontract

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
)

var goSkippedDirs = map[string]bool{
	".git":         true,
	"vendor":       true,
	"testdata":     true,
	"node_modules": true,
}

// ExtractGoRoutes scans non-test Go files under root and extracts HTTP route
// registrations from net/http, Gin, Echo, and Chi routers into a Service.
func ExtractGoRoutes(root string, serviceID ServiceID) (Service, error) {
	fset := token.NewFileSet()
	var ops []Operation
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if p != root && goSkippedDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".go") || strings.HasSuffix(d.Name(), "_test.go") {
			return nil
		}
		file, parseErr := parser.ParseFile(fset, p, nil, 0)
		if parseErr != nil {
			return fmt.Errorf("parse %s: %w", p, parseErr)
		}
		rel, _ := filepath.Rel(root, p)
		ops = append(ops, extractGoFileRoutes(fset, filepath.ToSlash(rel), file)...)
		return nil
	})
	if err != nil {
		return Service{}, fmt.Errorf("apicontract: extract go routes from %s: %w", root, err)
	}
	sortOperations(ops)
	if serviceID == "" {
		serviceID = ServiceID(filepath.Base(filepath.Clean(root)))
	}
	return Service{
		ID:         serviceID,
		Source:     Source{Format: FormatExtracted, Path: filepath.ToSlash(root)},
		Operations: ops,
	}, nil
}

func extractGoFileRoutes(fset *token.FileSet, relFile string, file *ast.File) []Operation {
	var ops []Operation
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		groups := map[string]string{}
		ast.Inspect(fn.Body, func(node ast.Node) bool {
			switch n := node.(type) {
			case *ast.AssignStmt:
				recordGroupAssign(n, groups)
			case *ast.CallExpr:
				if op, ok := parseGoRouteCall(fset, relFile, n, groups); ok {
					ops = append(ops, op)
				}
			}
			return true
		})
	}
	return ops
}

func recordGroupAssign(assign *ast.AssignStmt, groups map[string]string) {
	if len(assign.Lhs) != 1 || len(assign.Rhs) != 1 {
		return
	}
	lhs, ok := assign.Lhs[0].(*ast.Ident)
	if !ok {
		return
	}
	call, ok := assign.Rhs[0].(*ast.CallExpr)
	if !ok || len(call.Args) == 0 {
		return
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || (sel.Sel.Name != "Group" && sel.Sel.Name != "Route") {
		return
	}
	seg, ok := goStringLit(call.Args[0])
	if !ok {
		return
	}
	parentPrefix := ""
	if recv, ok := sel.X.(*ast.Ident); ok {
		parentPrefix = groups[recv.Name]
	}
	groups[lhs.Name] = joinBasePath(parentPrefix, seg)
}

func parseGoRouteCall(fset *token.FileSet, relFile string, call *ast.CallExpr, groups map[string]string) (Operation, bool) {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || len(call.Args) < 2 {
		return Operation{}, false
	}
	methodName := sel.Sel.Name
	rawPath, ok := goStringLit(call.Args[0])
	if !ok || rawPath == "" {
		return Operation{}, false
	}
	verb, routePath, ok := classifyGoRoute(methodName, rawPath)
	if !ok {
		return Operation{}, false
	}
	if recv, ok := sel.X.(*ast.Ident); ok {
		if prefix := groups[recv.Name]; prefix != "" {
			routePath = joinBasePath(prefix, routePath)
		}
	}
	line := fset.Position(call.Pos()).Line
	return Operation{
		ID:       OperationID(fmt.Sprintf("%s:%d", relFile, line)),
		Protocol: ProtocolHTTP,
		Method:   verb,
		Path:     routePath,
	}, true
}

func classifyGoRoute(methodName, rawPath string) (string, string, bool) {
	switch methodName {
	case "HandleFunc", "Handle":
		parts := strings.Fields(rawPath)
		if len(parts) == 2 && isHTTPMethod(strings.ToUpper(parts[0])) {
			return strings.ToUpper(parts[0]), parts[1], true
		}
		if strings.HasPrefix(rawPath, "/") {
			return "ANY", rawPath, true
		}
		return "", "", false
	case "GET", "Get":
		return "GET", rawPath, true
	case "POST", "Post":
		return "POST", rawPath, true
	case "PUT", "Put":
		return "PUT", rawPath, true
	case "PATCH", "Patch":
		return "PATCH", rawPath, true
	case "DELETE", "Delete":
		return "DELETE", rawPath, true
	case "HEAD", "Head":
		return "HEAD", rawPath, true
	case "OPTIONS", "Options":
		return "OPTIONS", rawPath, true
	default:
		return "", "", false
	}
}

func goStringLit(expr ast.Expr) (string, bool) {
	lit, ok := ast.Unparen(expr).(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return "", false
	}
	val, err := strconv.Unquote(lit.Value)
	if err != nil {
		return "", false
	}
	return val, true
}
