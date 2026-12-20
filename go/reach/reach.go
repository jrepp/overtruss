// Package reach finds functions no program can reach.
//
// It loads the packages a pattern names, builds their SSA form, and runs
// rapid type analysis from the init and main functions of every main
// package among them. A function declared in the source that the analysis
// never reaches is reported. This is the algorithm of the Go team's
// deadcode command, run in process so the gate needs no extra binary.
//
// The package answers one question and decides nothing: callers count the
// findings and compare them with a baseline.
package reach

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"go/version"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"

	"golang.org/x/tools/go/callgraph/rta"
	"golang.org/x/tools/go/packages"
	"golang.org/x/tools/go/ssa"
	"golang.org/x/tools/go/ssa/ssautil"
)

// The names the registry binds this package's two answers by.
const (
	CheckUnreachable = "unreachable"
	CheckUntested    = "untested-api"
)

// Known reports whether name is a check this package answers.
func Known(name string) bool { return name == CheckUnreachable || name == CheckUntested }

// ErrNoProgram reports that the packages hold nothing to start from: no
// main package, no public API and no test.
var ErrNoProgram = errors.New("no main package, public API or test: reachability needs somewhere to start from")

// Finding is one function.
type Finding struct {
	File string // root-relative, slash-separated
	Line int
	Func string // "Name" or "Recv.Name"
	// Tested reports, for an unreachable function, that a test calls it.
	Tested bool
}

// Report is what one analysis found.
type Report struct {
	// Unreachable lists the functions that no main package reaches and
	// that are not public API or reached from it.
	Unreachable []Finding
	// Untested lists the public API functions that no test reaches.
	Untested []Finding
}

// Options adjust what the analysis treats as public API.
type Options struct {
	// Public reports whether a package's exported functions are API for
	// code outside the module. Nil means the Go rule: any package that is
	// not a command and has no "internal" element in its path.
	Public func(pkgPath string) bool
}

// publicPackage is the Go rule for what another module may import.
func publicPackage(pkgPath string) bool {
	return !slices.Contains(strings.Split(pkgPath, "/"), "internal")
}

// declared is one function declaration of the analyzed modules.
type declared struct {
	fn     *ssa.Function
	marker bool // exists to be declared, not called
	api    bool // exported from a public package: callers live elsewhere
}

// ProductPackage holds the syntax and type facts of one production package
// already loaded by Load, using standard-library types so callers can feed
// typed checks without invoking a second package loader.
type ProductPackage struct {
	ImportPath string
	Dir        string
	Module     string
	Fset       *token.FileSet
	Files      []*ast.File
	Types      *types.Package
	Info       *types.Info
}

// Loaded holds a loaded workspace ready for reachability analysis and
// production-package inspection.
type Loaded struct {
	absRoot string
	initial []*packages.Package
}

// Load parses and type-checks the packages matching patterns, including
// their tests, once.
func Load(ctx context.Context, root string, patterns []string) (*Loaded, error) {
	return LoadEnv(ctx, root, patterns, nil)
}

// LoadEnv parses and type-checks the packages matching patterns using environ
// (or the current process environment when environ is empty), aligning
// source-loaded standard-library packages with the module's active toolchain.
func LoadEnv(ctx context.Context, root string, patterns, environ []string) (*Loaded, error) {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("trussreach: %w", err)
	}
	if resolved, evalErr := filepath.EvalSymlinks(absRoot); evalErr == nil {
		absRoot = resolved
	}
	if err := checkGoInEnv(environ); err != nil {
		return nil, fmt.Errorf("trussreach: load: %w", err)
	}
	env, parseFile := stdlibToolchainConfig(ctx, absRoot, environ)
	cfg := &packages.Config{
		Context:   ctx,
		Dir:       absRoot,
		Env:       env,
		ParseFile: parseFile,
		Tests:     true,
		Mode:      packages.LoadAllSyntax | packages.NeedModule | packages.NeedForTest,
	}
	initial, err := packages.Load(cfg, patterns...)
	if err != nil {
		return nil, fmt.Errorf("trussreach: load: %w", err)
	}
	if err := firstError(initial); err != nil {
		return nil, err
	}
	return &Loaded{absRoot: absRoot, initial: initial}, nil
}

// ProductPackages returns the non-test main-module packages from the load,
// ordered by import path.
func (l *Loaded) ProductPackages() ([]*ProductPackage, error) {
	seen := make(map[string]bool)
	var out []*ProductPackage
	var relErr error
	packages.Visit(l.initial, nil, func(p *packages.Package) {
		if relErr != nil || seen[p.PkgPath] {
			return
		}
		if p.Module == nil || !p.Module.Main || p.ForTest != "" ||
			strings.HasSuffix(p.PkgPath, ".test") || strings.HasSuffix(p.ID, ".test") {
			return
		}
		pkgDir := p.Dir
		if pkgDir == "" && len(p.GoFiles) > 0 {
			pkgDir = filepath.Dir(p.GoFiles[0])
		}
		if pkgDir == "" {
			return
		}
		cleanPkgDir := filepath.Clean(pkgDir)
		var files []*ast.File
		for _, file := range p.Syntax {
			name := p.Fset.File(file.Pos()).Name()
			if strings.HasSuffix(name, "_test.go") {
				continue
			}
			if filepath.Clean(filepath.Dir(name)) != cleanPkgDir {
				continue
			}
			files = append(files, file)
		}
		if len(files) == 0 {
			return
		}
		resolvedDir := pkgDir
		if resolved, evalErr := filepath.EvalSymlinks(pkgDir); evalErr == nil {
			resolvedDir = resolved
		}
		rel, err := filepath.Rel(l.absRoot, resolvedDir)
		if err != nil {
			relErr = err
			return
		}
		seen[p.PkgPath] = true
		out = append(out, &ProductPackage{
			ImportPath: p.PkgPath,
			Dir:        filepath.ToSlash(rel),
			Module:     p.Module.Path,
			Fset:       p.Fset,
			Files:      files,
			Types:      p.Types,
			Info:       p.TypesInfo,
		})
	})
	if relErr != nil {
		return nil, relErr
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ImportPath < out[j].ImportPath })
	return out, nil
}

// Analyze loads the packages the patterns name, with their tests, and
// answers two questions about every function they declare.
//
// Unreachable: is it reached from a main package or from the public API?
// Public API is an exported function, or an exported method of an exported
// type, in a package other modules can import; its callers are in other
// repositories, so it is a starting point and never dead. Test roots also retain helpers in internal packages
// used exclusively by tests.
//
// Generic functions become reachable through their instantiations, which share
// the declaration’s source position.
//
// Untested: is each public API function reached from a test?
//
// Generated files are skipped, as are empty unexported methods that only
// mark a type as implementing an interface. Code that does not load is an
// error, never a shorter list.
func Analyze(ctx context.Context, root string, patterns []string, opts Options) (Report, error) {
	loaded, err := Load(ctx, root, patterns)
	if err != nil {
		return Report{}, err
	}
	return loaded.Analyze(opts)
}

// Analyze runs reachability and public-API test-coverage analysis over an
// already loaded package set.
func (l *Loaded) Analyze(opts Options) (Report, error) {
	absRoot, initial := l.absRoot, l.initial
	public := opts.Public
	if public == nil {
		public = publicPackage
	}

	prog, pkgs := ssautil.AllPackages(initial, ssa.InstantiateGenerics)
	var programs, tests []*ssa.Function
	for _, main := range ssautil.MainPackages(pkgs) {
		entry := []*ssa.Function{main.Func("init"), main.Func("main")}
		if strings.HasSuffix(main.Pkg.Path(), ".test") {
			tests = append(tests, entry...)
		} else {
			programs = append(programs, entry...)
		}
	}

	source := declarations(initial, prog, public)
	prog.Build()

	for _, d := range source {
		if d.api && d.fn.TypeParams().Len() == 0 && receiverTypeParams(d.fn) == 0 {
			programs = append(programs, d.fn)
		}
	}
	if len(programs) == 0 && len(tests) == 0 {
		return Report{}, ErrNoProgram
	}

	fset := prog.Fset
	reachedFrom := func(roots []*ssa.Function) map[token.Position]bool {
		reached := map[token.Position]bool{}
		if len(roots) == 0 {
			return reached
		}
		for fn := range rta.Analyze(roots, false).Reachable {
			if fn.Pos().IsValid() || fn.Name() == "init" {
				reached[fset.Position(fn.Pos())] = true
			}
		}
		return reached
	}
	live, tested := reachedFrom(programs), reachedFrom(tests)
	productPackages := productImportClosure(initial, public)
	testSupportPackages := testSupportImportClosure(initial, productPackages)
	return judge(source, fset, absRoot, live, tested, testSupportPackages), nil
}

// productImportClosure returns module packages reachable from a product
// entrypoint or importable package API. Test variants do not add product
// import edges; this distinguishes production dependencies from helpers that
// exist only to support tests.
func productImportClosure(initial []*packages.Package, public func(string) bool) map[string]bool {
	modulePackages := make(map[string]*packages.Package)
	packages.Visit(initial, nil, func(p *packages.Package) {
		if p.Module != nil && p.Module.Main && p.ForTest == "" &&
			!strings.HasSuffix(p.PkgPath, ".test") && len(p.Syntax) > 0 {
			modulePackages[p.PkgPath] = p
		}
	})
	product := make(map[string]bool)
	var queue []string
	for path, p := range modulePackages {
		if p.Name == "main" || public(path) {
			product[path] = true
			queue = append(queue, path)
		}
	}
	for len(queue) > 0 {
		path := queue[0]
		queue = queue[1:]
		for imported := range productImports(modulePackages[path]) {
			if _, isModule := modulePackages[imported]; isModule && !product[imported] {
				product[imported] = true
				queue = append(queue, imported)
			}
		}
	}
	return product
}

// productImports returns only imports written in non-test source files.
// packages.Load includes test imports on some package variants' Imports maps,
// so those maps alone are not a reliable product dependency graph.
func productImports(p *packages.Package) map[string]bool {
	imports := make(map[string]bool)
	for _, file := range p.Syntax {
		if strings.HasSuffix(p.Fset.File(file.Pos()).Name(), "_test.go") {
			continue
		}
		for _, spec := range file.Imports {
			path, err := strconv.Unquote(spec.Path.Value)
			if err == nil {
				imports[path] = true
			}
		}
	}
	return imports
}

// testSupportImportClosure returns internal packages imported by another
// package's test files, plus their internal production dependencies. Imports
// from a package's own external-test variant back to that package do not make
// the package itself test infrastructure.
func testSupportImportClosure(initial []*packages.Package, productPackages map[string]bool) map[string]bool {
	modulePackages := make(map[string]*packages.Package)
	packages.Visit(initial, nil, func(p *packages.Package) {
		if p.Module != nil && p.Module.Main && p.ForTest == "" &&
			!strings.HasSuffix(p.PkgPath, ".test") && len(p.Syntax) > 0 {
			modulePackages[p.PkgPath] = p
		}
	})
	testSupport := make(map[string]bool)
	var queue []string
	packages.Visit(initial, nil, func(p *packages.Package) {
		if p.ForTest == "" || modulePackages[p.ForTest] == nil {
			return
		}
		for _, file := range p.Syntax {
			if !strings.HasSuffix(p.Fset.File(file.Pos()).Name(), "_test.go") {
				continue
			}
			for _, spec := range file.Imports {
				path, err := strconv.Unquote(spec.Path.Value)
				if err != nil || path == p.ForTest || !containsInternalPath(path) {
					continue
				}
				if _, isModule := modulePackages[path]; isModule && !productPackages[path] && !testSupport[path] {
					testSupport[path] = true
					queue = append(queue, path)
				}
			}
		}
	})
	for len(queue) > 0 {
		path := queue[0]
		queue = queue[1:]
		for imported := range productImports(modulePackages[path]) {
			if _, isModule := modulePackages[imported]; isModule && containsInternalPath(imported) &&
				!productPackages[imported] && !testSupport[imported] {
				testSupport[imported] = true
				queue = append(queue, imported)
			}
		}
	}
	return testSupport
}

func containsInternalPath(pkgPath string) bool {
	return slices.Contains(strings.Split(pkgPath, "/"), "internal")
}

// declarations lists every function the repository's own packages declare
// outside generated files.
func declarations(initial []*packages.Package, prog *ssa.Program, public func(string) bool) []declared {
	var source []declared
	packages.Visit(initial, nil, func(p *packages.Package) {
		if p.Module == nil || !p.Module.Main || len(p.Syntax) == 0 {
			return
		}
		interfaces := interfacesOf(p.Types)
		aliases := exportedAliasTargets(p)
		importable := p.Name != "main" && public(p.PkgPath)
		for _, file := range p.Syntax {
			if ast.IsGenerated(file) {
				continue
			}
			inTest := strings.HasSuffix(p.Fset.File(file.Pos()).Name(), "_test.go")
			for _, decl := range file.Decls {
				fd, ok := decl.(*ast.FuncDecl)
				if !ok {
					continue
				}
				obj, ok := p.TypesInfo.Defs[fd.Name].(*types.Func)
				if !ok {
					continue
				}
				if fn := prog.FuncValue(obj); fn != nil {
					source = append(source, declared{fn: fn, marker: isMarker(fn, fd, interfaces),
						api: importable && !inTest && exportedAPI(obj, aliases)})
				}
			}
		}
	})
	return source
}

// judge sorts the declared functions into the report: public API no test
// reached, and everything else no program reached. Package test variants
// repeat source files, so shared declaration positions are counted once.
func judge(source []declared, fset *token.FileSet, absRoot string, live, tested map[token.Position]bool, testSupportPackages map[string]bool) Report {
	var report Report
	seen := map[token.Position]bool{}
	for _, d := range source {
		posn := fset.Position(d.fn.Pos())
		if seen[posn] || d.marker {
			continue
		}
		seen[posn] = true
		if strings.HasSuffix(posn.Filename, "_test.go") {
			continue
		}
		file := posn.Filename
		if resolved, evalErr := filepath.EvalSymlinks(file); evalErr == nil {
			file = resolved
		}
		rel, err := filepath.Rel(absRoot, file)
		if err != nil || strings.HasPrefix(rel, "..") {
			continue
		}
		finding := Finding{File: filepath.ToSlash(rel), Line: posn.Line, Func: funcName(d.fn), Tested: tested[posn]}
		if !d.api && testSupportPackages[d.fn.Pkg.Pkg.Path()] && tested[posn] {
			continue
		}
		switch {
		case d.api:
			if !tested[posn] {
				report.Untested = append(report.Untested, finding)
			}
		case !live[posn]:
			report.Unreachable = append(report.Unreachable, finding)
		}
	}
	for _, list := range [][]Finding{report.Unreachable, report.Untested} {
		sort.Slice(list, func(i, j int) bool {
			if list[i].File != list[j].File {
				return list[i].File < list[j].File
			}
			return list[i].Line < list[j].Line
		})
	}
	return report
}

// exportedAliasTargets finds receiver types made publicly nameable by aliases
// declared in production files. Test variants can also contain aliases that
// external callers cannot use.
func exportedAliasTargets(p *packages.Package) map[*types.TypeName]bool {
	targets := make(map[*types.TypeName]bool)
	scope := p.Types.Scope()
	for _, name := range scope.Names() {
		alias, ok := scope.Lookup(name).(*types.TypeName)
		if !ok || !alias.Exported() || !alias.IsAlias() {
			continue
		}
		if strings.HasSuffix(p.Fset.PositionFor(alias.Pos(), false).Filename, "_test.go") {
			continue
		}
		if target := receiverTypeName(alias.Type()); target != nil {
			targets[target] = true
		}
	}
	return targets
}

func receiverTypeName(t types.Type) *types.TypeName {
	t = types.Unalias(t)
	if pointer, ok := t.(*types.Pointer); ok {
		t = types.Unalias(pointer.Elem())
	}
	named, ok := t.(*types.Named)
	if !ok {
		return nil
	}
	return named.Obj()
}

// exportedAPI reports whether a function is one another package can call:
// an exported function, or an exported method of an exported type or a type
// made public by a same-package production alias.
func exportedAPI(obj *types.Func, aliases map[*types.TypeName]bool) bool {
	if !obj.Exported() {
		return false
	}
	sig, ok := obj.Type().(*types.Signature)
	if !ok || sig.Recv() == nil {
		return true
	}
	receiver := receiverTypeName(sig.Recv().Type())
	return receiver != nil && (receiver.Exported() || aliases[receiver])
}

// receiverTypeParams counts the type parameters of a method's receiver.
func receiverTypeParams(fn *ssa.Function) int {
	if fn.Signature.Recv() == nil {
		return 0
	}
	return fn.Signature.RecvTypeParams().Len()
}

// firstError returns the first load or type error among the packages.
func firstError(initial []*packages.Package) error {
	var first error
	packages.Visit(initial, nil, func(p *packages.Package) {
		if first == nil && len(p.Errors) > 0 {
			first = fmt.Errorf("trussreach: %s: %s", p.PkgPath, p.Errors[0].Msg)
		}
	})
	return first
}

// interfacesOf returns the named interface types a package declares.
func interfacesOf(pkg *types.Package) []*types.Interface {
	var out []*types.Interface
	scope := pkg.Scope()
	for _, name := range scope.Names() {
		if tn, ok := scope.Lookup(name).(*types.TypeName); ok && types.IsInterface(tn.Type()) {
			if iface, ok := tn.Type().Underlying().(*types.Interface); ok {
				out = append(out, iface)
			}
		}
	}
	return out
}

// isMarker reports whether fn is an empty unexported method with no
// parameters or results that makes its type implement an interface of its
// own package: it exists to be declared, not to be called.
func isMarker(fn *ssa.Function, decl *ast.FuncDecl, interfaces []*types.Interface) bool {
	sig := fn.Signature
	if sig.Recv() == nil || ast.IsExported(fn.Name()) || sig.Params().Len() != 0 || sig.Results().Len() != 0 {
		return false
	}
	if decl.Body == nil || len(decl.Body.List) > 0 {
		return false
	}
	return slices.ContainsFunc(interfaces, func(iface *types.Interface) bool {
		return types.Implements(sig.Recv().Type(), iface)
	})
}

// funcName is the function's name as a reader writes it: Name, or
// Recv.Name for a method.
func funcName(fn *ssa.Function) string {
	recv := fn.Signature.Recv()
	if recv == nil {
		return fn.Name()
	}
	t := recv.Type()
	if ptr, ok := t.(*types.Pointer); ok {
		t = ptr.Elem()
	}
	if named, ok := types.Unalias(t).(*types.Named); ok {
		return named.Obj().Name() + "." + fn.Name()
	}
	return fn.Name()
}

// Patterns returns the package patterns of every module the go command
// treats as the main module at root: the module itself, and with a
// workspace file the modules it lists. A plugin built from a sibling
// module is a program too, and what it calls is not dead.
func Patterns(ctx context.Context, root string) ([]string, error) {
	return PatternsEnv(ctx, root, nil)
}

// PatternsEnv returns the main-module package patterns at root using environ
// (or the current process environment when environ is empty).
func PatternsEnv(ctx context.Context, root string, environ []string) ([]string, error) {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("trussreach: %w", err)
	}
	if resolved, evalErr := filepath.EvalSymlinks(absRoot); evalErr == nil {
		absRoot = resolved
	}
	cmd := exec.CommandContext(ctx, "go", "list", "-m", "-f", "{{.Dir}}")
	cmd.Dir = absRoot
	bindGoCommandEnv(cmd, environ)
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("trussreach: list modules: %w", err)
	}
	var patterns []string
	for dir := range strings.FieldsFuncSeq(string(out), func(r rune) bool { return r == '\n' || r == '\r' }) {
		if resolved, evalErr := filepath.EvalSymlinks(dir); evalErr == nil {
			dir = resolved
		}
		rel, err := filepath.Rel(absRoot, dir)
		if err != nil || strings.HasPrefix(rel, "..") {
			continue
		}
		patterns = append(patterns, "./"+filepath.ToSlash(filepath.Join(rel, "...")))
	}
	if len(patterns) == 0 {
		return nil, fmt.Errorf("trussreach: no module at %s", root)
	}
	return patterns, nil
}

// stdlibToolchainConfig queries `go env` in absRoot (with module toolchain
// selection active) and returns an environment plus a ParseFile hook that stamps
// untagged files under the active GOROOT/src with the toolchain's Go language
// version. x/tools/go/packages probes ReleaseTags with GO111MODULE=off, which
// disables go.mod toolchain switching and would otherwise apply an older host
// Go language version to newer standard-library syntax.
func stdlibToolchainConfig(
	ctx context.Context,
	absRoot string,
	environ []string,
) ([]string, func(*token.FileSet, string, []byte) (*ast.File, error)) {
	var env []string
	if len(environ) > 0 {
		env = slices.Clone(environ)
	}
	cmd := exec.CommandContext(ctx, "go", "env", "-json", "GOROOT", "GOVERSION")
	cmd.Dir = absRoot
	bindGoCommandEnv(cmd, env)
	out, err := cmd.Output()
	if err != nil {
		return env, nil
	}
	var resolved struct {
		GOROOT    string `json:"GOROOT"`
		GOVERSION string `json:"GOVERSION"`
	}
	if err := json.Unmarshal(out, &resolved); err != nil {
		return env, nil
	}
	stdLang := version.Lang(resolved.GOVERSION)
	if stdLang == "" || resolved.GOROOT == "" {
		return env, nil
	}
	roots := stdlibSourceRoots(resolved.GOROOT)
	parseFile := func(fset *token.FileSet, filename string, src []byte) (*ast.File, error) {
		file, parseErr := parser.ParseFile(fset, filename, src, parser.AllErrors|parser.ParseComments)
		if file != nil && file.GoVersion == "" {
			adjusted := fset.PositionFor(file.Package, true).Filename
			if inAnyRoot(filename, roots) || inAnyRoot(adjusted, roots) {
				file.GoVersion = stdLang
			}
		}
		return file, parseErr
	}
	return env, parseFile
}

func stdlibSourceRoots(goroot string) []string {
	src := filepath.Clean(filepath.Join(goroot, "src"))
	roots := []string{src}
	if resolved, err := filepath.EvalSymlinks(src); err == nil {
		resolved = filepath.Clean(resolved)
		if resolved != src {
			roots = append(roots, resolved)
		}
	}
	return roots
}

func inAnyRoot(filename string, roots []string) bool {
	if filename == "" {
		return false
	}
	clean := filepath.Clean(filename)
	sep := string(filepath.Separator)
	for _, root := range roots {
		if clean == root || strings.HasPrefix(clean, root+sep) {
			return true
		}
	}
	return false
}

func checkGoInEnv(environ []string) error {
	if len(environ) == 0 {
		return nil
	}
	pathVal, hasPath := lookupEnvVar(environ, "PATH")
	if !hasPath {
		return nil
	}
	for _, dir := range filepath.SplitList(pathVal) {
		if _, ok := findGoExecutable(dir); ok {
			return nil
		}
	}
	return exec.ErrNotFound
}

func bindGoCommandEnv(cmd *exec.Cmd, environ []string) {
	if len(environ) == 0 {
		return
	}
	cmd.Env = slices.Clone(environ)
	pathVal, hasPath := lookupEnvVar(environ, "PATH")
	if !hasPath {
		return
	}
	for _, dir := range filepath.SplitList(pathVal) {
		if exe, ok := findGoExecutable(dir); ok {
			cmd.Path = exe
			cmd.Args[0] = exe
			cmd.Err = nil
			return
		}
	}
	cmd.Path = "go"
	cmd.Err = exec.ErrNotFound
}

func findGoExecutable(dir string) (string, bool) {
	if dir == "" {
		return "", false
	}
	names := []string{"go"}
	if runtime.GOOS == "windows" {
		names = []string{"go.exe", "go.bat", "go.cmd", "go"}
	}
	for _, name := range names {
		candidate := filepath.Join(dir, name)
		info, err := os.Stat(candidate)
		if err != nil || info.IsDir() {
			continue
		}
		if runtime.GOOS != "windows" && info.Mode()&0o111 == 0 {
			continue
		}
		if abs, absErr := filepath.Abs(candidate); absErr == nil {
			return abs, true
		}
		return candidate, true
	}
	return "", false
}

func lookupEnvVar(environ []string, key string) (string, bool) {
	found, val := false, ""
	for _, entry := range environ {
		k, v, ok := strings.Cut(entry, "=")
		if ok && strings.EqualFold(k, key) {
			found, val = true, v
		}
	}
	return val, found
}
