package move

import (
	"fmt"
	"go/ast"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"golang.org/x/tools/go/packages"
)

// loadMode is the packages.Load detail set the type-aware analysis needs:
// syntax, full type information, and the import graph.
const loadMode = packages.NeedName | packages.NeedFiles | packages.NeedCompiledGoFiles |
	packages.NeedImports | packages.NeedForTest | packages.NeedModule |
	packages.NeedTypes | packages.NeedSyntax | packages.NeedTypesInfo | packages.NeedTypesSizes

// loaded is one module's view under the default build configuration.
type loaded struct {
	root    string
	fset    *token.FileSet
	pkgs    []*packages.Package
	files   map[string]*packages.Package // root-relative file -> owning package variant
	syntax  map[string]*ast.File         // root-relative file -> parsed syntax (first wins)
	modules map[string]string            // import path -> root-relative module directory
}

// loadModule loads every package under the module root. Errors from
// ill-typed files are reported by go/packages, not fatal: the analysis uses
// whatever names resolve.
func loadModule(root string) (*loaded, error) {
	fset := token.NewFileSet()
	conf := packages.Config{
		Mode:  loadMode,
		Dir:   root,
		Env:   append(os.Environ(), "CGO_ENABLED=0"),
		Tests: true,
		Fset:  fset,
	}
	patterns, err := workspacePatterns(root)
	if err != nil {
		return nil, err
	}
	pkgs, err := packages.Load(&conf, patterns...)
	if err != nil {
		return nil, fmt.Errorf("load: %w", err)
	}
	l := &loaded{root: root, fset: fset, pkgs: pkgs,
		files: map[string]*packages.Package{}, syntax: map[string]*ast.File{},
		modules: map[string]string{}}
	for _, p := range pkgs {
		if p.Module != nil {
			if rel, ok := relPath(root, p.Module.Dir); ok {
				l.modules[p.Module.Path] = rel
			}
		}
		if isTestMain(p) {
			continue
		}
		for _, f := range p.Syntax {
			rel, ok := relPath(root, l.fset.Position(f.Pos()).Filename)
			if !ok {
				continue // cgo-generated or cache file outside the module
			}
			if _, seen := l.files[rel]; !seen {
				l.files[rel] = p
				l.syntax[rel] = f
			}
		}
	}
	return l, nil
}

// inModule reports whether p belongs to a workspace module this load saw.
func (l *loaded) inModule(p *packages.Package) bool {
	if p.Module == nil {
		return false
	}
	_, ok := l.modules[p.Module.Path]
	return ok
}

// inWorkspace reports whether a package path belongs to the workspace.
func (l *loaded) inWorkspace(pkgPath string) bool { return l.workspaceRel(pkgPath) != "" }

// moduleOf returns the workspace module that owns pkgPath, or "".
func (l *loaded) moduleOf(pkgPath string) string {
	var owner string
	for m := range l.modules {
		if len(m) > len(owner) && (pkgPath == m || strings.HasPrefix(pkgPath, m+"/")) {
			owner = m
		}
	}
	return owner
}

// workspaceRel strips the workspace module prefix from an import path and
// returns the root-relative directory, or "" when the path is outside it.
func (l *loaded) workspaceRel(pkgPath string) string {
	m := l.moduleOf(pkgPath)
	if m == "" {
		return ""
	}
	return filepath.ToSlash(filepath.Join(l.modules[m], strings.TrimPrefix(strings.TrimPrefix(pkgPath, m), "/")))
}

// isTestMain reports whether p is the generated test main package, not a
// real test variant.
func isTestMain(p *packages.Package) bool { return strings.HasSuffix(p.PkgPath, ".test") }

// relPath returns path abs relative to root, slash-separated, or false when
// abs is outside root.
func relPath(root, abs string) (string, bool) {
	abs = filepath.Clean(abs)
	rel, err := filepath.Rel(root, abs)
	if err != nil || strings.HasPrefix(rel, "..") {
		return "", false
	}
	return filepath.ToSlash(rel), true
}

// posFile maps a position in l's file set to a root-relative file path.
func (l *loaded) posFile(pos token.Pos) (string, bool) {
	return relPath(l.root, l.fset.Position(pos).Filename)
}

// sortedKeys returns the map keys in sorted order.
func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// workspacePatterns includes each active Go workspace module under root.
func workspacePatterns(root string) ([]string, error) {
	cmd := exec.Command("go", "list", "-m", "-f", "{{.Dir}}")
	cmd.Dir = root
	raw, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("list workspace modules: %w", err)
	}
	var patterns []string
	for _, dir := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if rel, ok := relPath(root, dir); ok {
			pattern := "./..."
			if rel != "." {
				pattern = "./" + rel + "/..."
			}
			patterns = append(patterns, pattern)
		}
	}
	if len(patterns) == 0 {
		return nil, fmt.Errorf("no active Go workspace modules under %s", root)
	}
	return patterns, nil
}
