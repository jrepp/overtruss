package move

import (
	"fmt"
	"go/parser"
	"go/token"
	"path/filepath"
	"sort"
	"strings"

	"github.com/spf13/afero"
)

// MergePackage flattens the top-level files of fromDir into intoDir and
// rewrites imports of module/fromDir to module/intoDir across the module. It
// merges packages that share a package name; merging packages whose names
// differ renames every reference to the old package and needs type-aware
// rewriting, so it is refused here until that engine lands. A source directory
// that contains subpackages is refused: a merge moves one package's files, not
// a subtree.
//
// MergePackage is idempotent: once the source is empty it moves nothing and a
// replay only repairs any import rewrites a partial run left behind.
func MergePackage(fsys afero.Fs, root, fromDir, intoDir string) (*Result, error) {
	module, err := modulePath(fsys, root)
	if err != nil {
		return nil, err
	}
	fromDir = cleanDir(fromDir)
	intoDir = cleanDir(intoDir)
	if fromDir == "" || intoDir == "" {
		return nil, fmt.Errorf("merge-package: source and destination directories must not be the module root")
	}
	if fromDir == intoDir {
		return nil, fmt.Errorf("merge-package: source and destination are the same directory %q", fromDir)
	}

	fromAbs := filepath.Join(root, filepath.FromSlash(fromDir))
	toAbs := filepath.Join(root, filepath.FromSlash(intoDir))
	if !pathExists(fsys, toAbs) {
		return nil, fmt.Errorf("merge-package: destination directory does not exist: %s", intoDir)
	}

	srcHasFiles, err := dirHasFiles(fsys, fromAbs)
	if err != nil {
		return nil, err
	}
	if !srcHasFiles {
		// Already merged; a replay still repairs any unwritten import rewrites.
		rewritten, err := rewriteImports(fsys, root, module+"/"+fromDir, module+"/"+intoDir)
		if err != nil {
			return nil, err
		}
		return &Result{Module: module, Rewritten: rewritten}, nil
	}

	files, err := flatFiles(fsys, fromAbs)
	if err != nil {
		return nil, err
	}
	srcName, err := packageName(fsys, fromAbs)
	if err != nil {
		return nil, err
	}
	dstName, err := packageName(fsys, toAbs)
	if err != nil {
		return nil, err
	}
	if srcName != dstName {
		return nil, fmt.Errorf("merge-package: source package %q and destination package %q have different names; merging across names needs type-aware reference rewriting", srcName, dstName)
	}

	if err := mergeFiles(fsys, fromAbs, toAbs, files); err != nil {
		return nil, err
	}
	rewritten, err := rewriteImports(fsys, root, module+"/"+fromDir, module+"/"+intoDir)
	if err != nil {
		return nil, err
	}
	return &Result{Module: module, Moved: files, Rewritten: rewritten}, nil
}

// flatFiles returns the top-level file names of dir, refusing subdirectories
// and empty directories.
func flatFiles(fsys afero.Fs, dir string) ([]string, error) {
	entries, err := afero.ReadDir(fsys, dir)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", dir, err)
	}
	var files []string
	for _, e := range entries {
		if e.IsDir() {
			return nil, fmt.Errorf("merge-package: %s has subdirectory %s; merge moves one package's files, not a subtree", dir, e.Name())
		}
		files = append(files, e.Name())
	}
	sort.Strings(files)
	if len(files) == 0 {
		return nil, fmt.Errorf("merge-package: source directory has no files: %s", dir)
	}
	return files, nil
}

// packageName reads the package clause of the first non-test Go file in dir.
func packageName(fsys afero.Fs, dir string) (string, error) {
	entries, err := afero.ReadDir(fsys, dir)
	if err != nil {
		return "", fmt.Errorf("read %s: %w", dir, err)
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		name, err := parsePackageName(fsys, filepath.Join(dir, e.Name()))
		if err != nil {
			return "", err
		}
		return name, nil
	}
	return "", fmt.Errorf("no non-test Go files in %s", dir)
}

func parsePackageName(fsys afero.Fs, path string) (string, error) {
	data, err := afero.ReadFile(fsys, path)
	if err != nil {
		return "", err
	}
	f, err := parser.ParseFile(token.NewFileSet(), path, data, parser.PackageClauseOnly)
	if err != nil {
		return "", fmt.Errorf("parse %s: %w", path, err)
	}
	return f.Name.Name, nil
}

// mergeFiles moves each named file from fromAbs into toAbs, refusing a name
// collision, then removes the emptied source directory.
func mergeFiles(fsys afero.Fs, fromAbs, toAbs string, files []string) error {
	for _, name := range files {
		src := filepath.Join(fromAbs, name)
		dst := filepath.Join(toAbs, name)
		if pathExists(fsys, dst) {
			return fmt.Errorf("merge-package: %s already exists in %s", name, toAbs)
		}
		data, err := afero.ReadFile(fsys, src)
		if err != nil {
			return err
		}
		if err := afero.WriteFile(fsys, dst, data, 0o644); err != nil {
			return err
		}
		if err := fsys.Remove(src); err != nil {
			return err
		}
	}
	if err := fsys.RemoveAll(fromAbs); err != nil {
		return fmt.Errorf("clean %s: %w", fromAbs, err)
	}
	return nil
}
