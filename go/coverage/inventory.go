package coverage

import (
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

// ListedPackage is the subset of `go list -json` output used to compare a
// coverage profile with a module's package inventory.
type ListedPackage struct {
	ImportPath string
	Dir        string
	Match      []string
	GoFiles    []string
	CgoFiles   []string
	Module     *struct {
		Main bool
	}
}

// Inventory summarizes which active packages in a `go list` stream are
// represented in a coverage profile.
type Inventory struct {
	Targets       []string
	Packages      []string
	Missing       []string
	OutsideModule []string
	Complete      bool
	Detail        string
}

// Packages returns the sorted import paths present in stats.
func Packages(stats map[string]Stat) []string {
	pkgs := make([]string, 0, len(stats))
	for pkg := range stats {
		pkgs = append(pkgs, pkg)
	}
	sort.Strings(pkgs)
	return pkgs
}

// EvaluateInventory decodes `go list -json` records from r and compares
// main-module packages that contain executable statements against stats.
func EvaluateInventory(r io.Reader, stats map[string]Stat, targets []string, scoped bool) Inventory {
	inv := Inventory{}
	if scoped {
		inv.Targets = append([]string(nil), targets...)
	}

	decoder := json.NewDecoder(r)
	var packages []ListedPackage
	for {
		var pkg ListedPackage
		if err := decoder.Decode(&pkg); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			inv.Detail = fmt.Sprintf("package inventory unavailable: decode go list output: %v", err)
			return inv
		}
		packages = append(packages, pkg)
	}
	if scoped {
		matched := make(map[string]bool, len(targets))
		for _, pkg := range packages {
			for _, pattern := range pkg.Match {
				matched[normalizePattern(pattern)] = true
			}
		}
		var unmatched []string
		for _, pattern := range targets {
			if !matched[normalizePattern(pattern)] {
				unmatched = append(unmatched, pattern)
			}
		}
		if len(unmatched) > 0 {
			inv.Detail = "package inventory unavailable: patterns matched no packages: " + strings.Join(unmatched, ", ")
			return inv
		}
	}
	modulePackages := make([]ListedPackage, 0, len(packages))
	for _, pkg := range packages {
		if pkg.Module != nil && pkg.Module.Main {
			modulePackages = append(modulePackages, pkg)
		}
	}
	if len(modulePackages) == 0 {
		inv.Detail = "package inventory unavailable: go list found no packages in the selected main-module scope"
		return inv
	}
	moduleImports := make(map[string]bool, len(modulePackages))
	for _, pkg := range modulePackages {
		moduleImports[pkg.ImportPath] = true
		if _, ok := stats[pkg.ImportPath]; ok {
			inv.Packages = append(inv.Packages, pkg.ImportPath)
			continue
		}
		if HasStatements(pkg) {
			inv.Missing = append(inv.Missing, pkg.ImportPath)
		}
	}
	if !scoped {
		for pkg := range stats {
			if !moduleImports[pkg] {
				inv.OutsideModule = append(inv.OutsideModule, pkg)
			}
		}
	}
	sort.Strings(inv.Packages)
	sort.Strings(inv.Missing)
	sort.Strings(inv.OutsideModule)
	inv.Complete = len(inv.Missing) == 0 && len(inv.OutsideModule) == 0
	return inv
}

func normalizePattern(pattern string) string {
	return path.Clean(filepath.ToSlash(pattern))
}

// HasStatements reports whether pkg contains at least one function body or
// function literal. Parse errors return true so incomplete syntax never
// masks missing coverage.
func HasStatements(pkg ListedPackage) bool {
	files := append(append([]string(nil), pkg.GoFiles...), pkg.CgoFiles...)
	for _, name := range files {
		file, err := parser.ParseFile(token.NewFileSet(), filepath.Join(pkg.Dir, name), nil, 0)
		if err != nil {
			return true
		}
		for node := range ast.Preorder(file) {
			switch node := node.(type) {
			case *ast.FuncDecl:
				if node.Body != nil {
					return true
				}
			case *ast.FuncLit:
				return true
			}
		}
	}
	return false
}

// FailedPackages extracts sorted, unique package import paths from `go test`
// failure summary lines ("FAIL\t<pkg>...").
func FailedPackages(output string) []string {
	seen := map[string]bool{}
	var failed []string
	for _, line := range strings.Split(output, "\n") {
		if !strings.HasPrefix(line, "FAIL\t") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		pkg := fields[1]
		if !seen[pkg] {
			seen[pkg] = true
			failed = append(failed, pkg)
		}
	}
	sort.Strings(failed)
	return failed
}

// FilterFailedPackages parses failed packages from `go test` output and strips
// their statement blocks from data, returning the filtered profile, the sorted
// failed package paths, and the number of retained statement lines.
func FilterFailedPackages(data []byte, testOutput string) ([]byte, []string, int) {
	failed := FailedPackages(testOutput)
	filtered, kept := FilterProfile(data, failed)
	return filtered, failed, kept
}

// FilterProfile removes statement lines belonging to failed packages and
// returns the filtered profile content along with the number of retained
// statement lines.
func FilterProfile(data []byte, failed []string) ([]byte, int) {
	excluded := make(map[string]bool, len(failed))
	for _, pkg := range failed {
		excluded[pkg] = true
	}
	lines := strings.Split(string(data), "\n")
	var out []string
	kept := 0
	for _, line := range lines {
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "mode:") {
			out = append(out, line)
			continue
		}
		if excluded[linePackage(line)] {
			continue
		}
		out = append(out, line)
		kept++
	}
	if kept == 0 {
		return nil, 0
	}
	return []byte(strings.Join(out, "\n") + "\n"), kept
}

func linePackage(line string) string {
	colon := strings.IndexByte(line, ':')
	if colon <= 0 {
		return ""
	}
	return packageOf(line[:colon])
}
