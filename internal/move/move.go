// Package move applies Go package relocations to a module tree through an
// afero filesystem. It is the engine behind the move tool that consumes
// overtruss architecture plans; the filesystem seam lets acceptance tests run
// moves in memory and then compile the materialized result.
package move

import (
	"bytes"
	"fmt"
	"go/format"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/spf13/afero"
	"golang.org/x/mod/modfile"
)

// Result reports what one move changed. Every path is slash-separated and
// relative to the module root.
type Result struct {
	Module    string   // module path read from go.mod
	Moved     []string // files relocated from the source directory
	Rewritten []string // files whose import paths changed
}

// MovePackage relocates the package directory fromDir to toDir under root and
// rewrites every import of that package and its subpackages across the module.
// root is an absolute directory holding go.mod; fromDir and toDir are
// slash-separated, module-relative directories, neither the module root.
//
// MovePackage is idempotent: a second run after the files have already moved
// relocates nothing and rewrites nothing, so a plan can be replayed after a
// partial run.
func MovePackage(fsys afero.Fs, root, fromDir, toDir string) (*Result, error) {
	module, err := modulePath(fsys, root)
	if err != nil {
		return nil, err
	}
	fromDir = cleanDir(fromDir)
	toDir = cleanDir(toDir)
	if fromDir == "" || toDir == "" {
		return nil, fmt.Errorf("move-package: source and destination directories must not be the module root")
	}
	if fromDir == toDir {
		return nil, fmt.Errorf("move-package: source and destination are the same directory %q", fromDir)
	}

	fromAbs := filepath.Join(root, filepath.FromSlash(fromDir))
	toAbs := filepath.Join(root, filepath.FromSlash(toDir))
	srcHasFiles, err := dirHasFiles(fsys, fromAbs)
	if err != nil {
		return nil, err
	}
	dstExists := pathExists(fsys, toAbs)
	if srcHasFiles && dstExists {
		return nil, fmt.Errorf("move-package: both source and destination exist: %s and %s", fromDir, toDir)
	}
	if !srcHasFiles && !dstExists {
		return nil, fmt.Errorf("move-package: source directory does not exist: %s", fromDir)
	}

	var moved []string
	if srcHasFiles {
		moved, err = relocate(fsys, fromAbs, toAbs)
		if err != nil {
			return nil, err
		}
	}
	rewritten, err := rewriteImports(fsys, root, module+"/"+fromDir, module+"/"+toDir)
	if err != nil {
		return nil, err
	}
	return &Result{Module: module, Moved: moved, Rewritten: rewritten}, nil
}

// pathExists reports whether dir exists in fsys.
func pathExists(fsys afero.Fs, dir string) bool {
	_, err := fsys.Stat(dir)
	return err == nil
}

// dirHasFiles reports whether dir exists and contains at least one file. A
// missing directory is not an error: it simply has no files.
func dirHasFiles(fsys afero.Fs, dir string) (bool, error) {
	if !pathExists(fsys, dir) {
		return false, nil
	}
	count := 0
	err := afero.Walk(fsys, dir, func(path string, info fs.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if !info.IsDir() {
			count++
		}
		return nil
	})
	if err != nil {
		return false, err
	}
	return count > 0, nil
}

// cleanDir normalizes a module-relative directory to slash form with no
// leading or trailing separators; the module root becomes "".
func cleanDir(dir string) string {
	dir = filepath.ToSlash(dir)
	dir = strings.Trim(dir, "/")
	if dir == "." {
		return ""
	}
	return dir
}

// modulePath reads the module path from go.mod at root.
func modulePath(fsys afero.Fs, root string) (string, error) {
	data, err := afero.ReadFile(fsys, filepath.Join(root, "go.mod"))
	if err != nil {
		return "", fmt.Errorf("read go.mod: %w", err)
	}
	f, err := modfile.Parse("go.mod", data, nil)
	if err != nil {
		return "", fmt.Errorf("parse go.mod: %w", err)
	}
	if f.Module == nil {
		return "", fmt.Errorf("go.mod has no module directive")
	}
	return f.Module.Mod.Path, nil
}

// relocate copies every file under fromAbs to the same path under toAbs and
// removes the source. It returns the moved files as paths relative to fromAbs.
func relocate(fsys afero.Fs, fromAbs, toAbs string) ([]string, error) {
	var files []string
	err := afero.Walk(fsys, fromAbs, func(path string, info fs.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(fromAbs, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		files = append(files, rel)

		dst := filepath.Join(toAbs, filepath.FromSlash(rel))
		if err := fsys.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		data, err := afero.ReadFile(fsys, path)
		if err != nil {
			return err
		}
		if err := afero.WriteFile(fsys, dst, data, 0o644); err != nil {
			return err
		}
		return fsys.Remove(path)
	})
	if err != nil {
		return nil, fmt.Errorf("relocate %s: %w", fromAbs, err)
	}
	sort.Strings(files)
	if len(files) == 0 {
		return nil, fmt.Errorf("move-package: source directory has no files: %s", fromAbs)
	}
	// Remove the now-empty source tree so a replay sees the move as complete.
	if err := fsys.RemoveAll(fromAbs); err != nil {
		return nil, fmt.Errorf("clean %s: %w", fromAbs, err)
	}
	return files, nil
}

// rewriteImports rewrites every import of oldImport (or one of its
// subpackages) to the corresponding path under newImport, across all Go files
// in the module. It returns the files it changed, relative to root.
func rewriteImports(fsys afero.Fs, root, oldImport, newImport string) ([]string, error) {
	var rewritten []string
	err := afero.Walk(fsys, root, func(path string, info fs.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() || !strings.HasSuffix(path, ".go") {
			return nil
		}
		changed, err := rewriteFileImports(fsys, path, oldImport, newImport)
		if err != nil {
			return err
		}
		if changed {
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			rewritten = append(rewritten, filepath.ToSlash(rel))
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("rewrite imports: %w", err)
	}
	sort.Strings(rewritten)
	return rewritten, nil
}

// rewriteFileImports rewrites matching import paths in one file, reprinting it
// in canonical gofmt form. It reports whether anything changed.
func rewriteFileImports(fsys afero.Fs, path, oldImport, newImport string) (bool, error) {
	data, err := afero.ReadFile(fsys, path)
	if err != nil {
		return false, err
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, path, data, parser.ParseComments)
	if err != nil {
		return false, fmt.Errorf("parse %s: %w", path, err)
	}

	changed := false
	for _, imp := range f.Imports {
		impPath, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			continue // non-literal import paths are not something a move rewrites
		}
		if newPath, ok := replaceImport(impPath, oldImport, newImport); ok {
			imp.Path.Value = strconv.Quote(newPath)
			changed = true
		}
	}
	if !changed {
		return false, nil
	}

	var buf bytes.Buffer
	if err := format.Node(&buf, fset, f); err != nil {
		return false, fmt.Errorf("format %s: %w", path, err)
	}
	src, err := format.Source(buf.Bytes())
	if err != nil {
		return false, fmt.Errorf("format %s: %w", path, err)
	}
	if err := afero.WriteFile(fsys, path, src, 0o644); err != nil {
		return false, err
	}
	return true, nil
}

// replaceImport maps an import path under oldImport to one under newImport.
func replaceImport(impPath, oldImport, newImport string) (string, bool) {
	if impPath == oldImport {
		return newImport, true
	}
	if strings.HasPrefix(impPath, oldImport+"/") {
		return newImport + strings.TrimPrefix(impPath, oldImport), true
	}
	return "", false
}
