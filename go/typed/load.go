package typed

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
)

// Package is one type-checked package of the module under analysis.
type Package struct {
	ImportPath string
	// Dir is the package directory relative to the module root, slash
	// separated ("." for the root package).
	Dir   string
	Fset  *token.FileSet
	Files []*ast.File
	Types *types.Package
	Info  *types.Info
	// Module is the path of the module under analysis.
	Module string
}

// listed is the part of `go list -json` output the loader reads.
type listed struct {
	ImportPath string
	Dir        string
	Export     string
	GoFiles    []string
	CgoFiles   []string
	Standard   bool
	DepOnly    bool
	ImportMap  map[string]string
	Module     *struct {
		Path string
		Main bool
	}
	Error *struct{ Err string }
}

// goList runs the go command for the patterns and returns every package it
// names with the export data of each. -export makes the go command build
// what is not already in its cache; that is where a cold run's time goes.
func goList(ctx context.Context, root string, patterns []string) ([]listed, error) {
	args := append([]string{"list", "-buildvcs=false", "-e", "-export", "-deps",
		"-json=ImportPath,Dir,Export,GoFiles,CgoFiles,Standard,DepOnly,ImportMap,Module,Error"}, patterns...)
	// #nosec G204 -- fixed arguments; patterns are package paths the caller verified.
	cmd := exec.CommandContext(ctx, "go", args...)
	cmd.Dir = root
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("go list: %w: %s", err, firstLine(stderr.String()))
	}
	var out []listed
	dec := json.NewDecoder(&stdout)
	for {
		var p listed
		if err := dec.Decode(&p); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return nil, fmt.Errorf("go list output: %w", err)
		}
		out = append(out, p)
	}
	return out, nil
}

// firstLine returns the first line of a tool's message that says something:
// the go command heads a build failure with "# package", and the cause is
// the line after it.
func firstLine(s string) string {
	for line := range strings.SplitSeq(strings.TrimSpace(s), "\n") {
		if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "#") {
			return line
		}
	}
	return strings.TrimSpace(s)
}

// Load type-checks the packages matching patterns in the module at root.
// Test files are not loaded: the checks here judge production code.
//
// A package that does not compile is an error, never a package with fewer
// findings: a check that could not see the code decided nothing about it.
// Package directories from the go command and the selected root are resolved
// before building module-relative file names, including through symlinks.
func Load(ctx context.Context, root string, patterns []string) ([]*Package, error) {
	all, err := goList(ctx, root, patterns)
	if err != nil {
		return nil, err
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("resolve module root %q: %w", root, err)
	}
	if resolved, evalErr := filepath.EvalSymlinks(absRoot); evalErr == nil {
		absRoot = resolved
	}
	exports := make(map[string]string, len(all))
	exportErrors := make(map[string]string)
	var targets []listed
	for _, p := range all {
		if p.Export != "" {
			exports[p.ImportPath] = p.Export
		} else if p.Error != nil {
			exportErrors[p.ImportPath] = firstLine(p.Error.Err)
		}
		if p.DepOnly || p.Standard {
			continue
		}
		if p.Error != nil {
			return nil, fmt.Errorf("%s: %s", p.ImportPath, firstLine(p.Error.Err))
		}
		if len(p.GoFiles)+len(p.CgoFiles) > 0 {
			targets = append(targets, p)
		}
	}

	out := make([]*Package, len(targets))
	errs := make([]error, len(targets))
	jobs := make(chan int)
	var wg sync.WaitGroup
	for range max(1, runtime.NumCPU()) {
		wg.Go(func() {
			for i := range jobs {
				out[i], errs[i] = check(targets[i], absRoot, exports, exportErrors)
			}
		})
	}
	for i := range targets {
		jobs <- i
	}
	close(jobs)
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ImportPath < out[j].ImportPath })
	return out, nil
}

// check parses and type-checks one package from source. Its imports come
// from export data, so no dependency is type-checked twice. It resolves the
// package directory before making it relative to the already resolved root.
func check(p listed, absRoot string, exports, exportErrors map[string]string) (*Package, error) {
	fset := token.NewFileSet()
	names := append(append([]string(nil), p.GoFiles...), p.CgoFiles...)
	files := make([]*ast.File, 0, len(names))
	for _, name := range names {
		f, err := parser.ParseFile(fset, filepath.Join(p.Dir, name), nil, parser.SkipObjectResolution|parser.ParseComments)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", p.ImportPath, err)
		}
		files = append(files, f)
	}
	lookup := func(path string) (io.ReadCloser, error) {
		if mapped, ok := p.ImportMap[path]; ok {
			path = mapped
		}
		file, ok := exports[path]
		if !ok {
			if reason := exportErrors[path]; reason != "" {
				return nil, fmt.Errorf("no export data for %s: %s", path, reason)
			}
			return nil, fmt.Errorf("no export data for %s", path)
		}
		return os.Open(filepath.Clean(file))
	}
	var first error
	conf := types.Config{
		Importer:    importer.ForCompiler(fset, "gc", lookup),
		FakeImportC: true,
		Error: func(err error) {
			if first == nil {
				first = err
			}
		},
	}
	info := &types.Info{Uses: map[*ast.Ident]types.Object{}, Defs: map[*ast.Ident]types.Object{}, Types: map[ast.Expr]types.TypeAndValue{}}
	pkg, _ := conf.Check(p.ImportPath, fset, files, info)
	if first != nil {
		return nil, fmt.Errorf("%s does not type-check: %w", p.ImportPath, first)
	}
	pkgDir := p.Dir
	if resolved, evalErr := filepath.EvalSymlinks(pkgDir); evalErr == nil {
		pkgDir = resolved
	}
	dir, err := filepath.Rel(absRoot, pkgDir)
	if err != nil {
		return nil, err
	}
	module := ""
	if p.Module != nil {
		module = p.Module.Path
	}
	return &Package{ImportPath: p.ImportPath, Dir: filepath.ToSlash(dir), Fset: fset, Files: files, Types: pkg, Info: info, Module: module}, nil
}
