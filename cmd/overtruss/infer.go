package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/jrepp/overtruss/go/scan"
	"github.com/jrepp/overtruss/internal/engine"
)

const baseEnv = "OVERTRUSS_BASE"

// resolvePoint resolves the enforcement point: the explicit flag wins, then
// the harness hook contract ($OVERTRUSS_POINT), then ci — the answer to
// "would CI hold this change?". An unknown point is an error: guessing a
// point would silently change which trusses are live.
func resolvePoint(flagValue, envValue string) (engine.Point, error) {
	for _, src := range []struct{ name, value string }{{"--point", flagValue}, {"$" + pointEnv, envValue}} {
		v := strings.TrimSpace(src.value)
		if v == "" {
			continue
		}
		if pt := engine.Point(v); pt.Valid() {
			return pt, nil
		}
		return "", fmt.Errorf("unknown point %q from %s (want editor, hook, pre-commit, ci, nightly or review)", v, src.name)
	}
	return engine.PointCI, nil
}

// gitFunc runs one git query in the repository root and returns its output.
type gitFunc func(args ...string) (string, error)

func gitIn(ctx context.Context, root string) gitFunc {
	return func(args ...string) (string, error) {
		// #nosec G204 -- fixed git queries built by this package against the explicit --root.
		out, err := exec.CommandContext(ctx, "git", append([]string{"-C", root}, args...)...).Output()
		if err != nil {
			return "", fmt.Errorf("git %s: %w", strings.Join(args, " "), err)
		}
		return string(out), nil
	}
}

// headState reports the commit a run describes and whether the working tree
// differs from it.
func headState(git gitFunc) (head string, dirty bool, err error) {
	head, err = git("rev-parse", "HEAD")
	if err != nil {
		return "", false, err
	}
	head = strings.TrimSpace(head)
	status, err := git("status", "--porcelain=v1", "--untracked-files=all", "-z")
	if err != nil {
		return "", false, err
	}
	return head, status != "", nil
}

// resolveBase picks the commit a change is measured against. An explicit
// base wins. The change-time points (editor, hook, pre-commit) measure the
// working tree against HEAD. Every other point measures the whole branch
// against its merge base with the main branch, so a clean CI checkout still
// sees the change it is gating.
func resolveBase(git gitFunc, explicit string, pt engine.Point) (string, error) {
	if explicit = strings.TrimSpace(explicit); explicit != "" {
		sha, err := git("rev-parse", "--verify", explicit+"^{commit}")
		if err != nil {
			return "", fmt.Errorf("base %q does not resolve: %w", explicit, err)
		}
		return strings.TrimSpace(sha), nil
	}
	head, err := git("rev-parse", "HEAD")
	if err != nil {
		return "", fmt.Errorf("cannot read the repository to infer a scope: %w", err)
	}
	head = strings.TrimSpace(head)
	switch pt {
	case engine.PointEditor, engine.PointHook, engine.PointPreCommit:
		return head, nil
	case engine.PointCI, engine.PointNightly, engine.PointReview:
	default:
		return "", fmt.Errorf("cannot infer a base for unknown enforcement point %q", pt)
	}
	for _, ref := range []string{"origin/main", "main"} {
		if sha, err := git("merge-base", "HEAD", ref); err == nil && strings.TrimSpace(sha) != "" {
			return strings.TrimSpace(sha), nil
		}
	}
	return "", errors.New("cannot find a base to diff against (no origin/main or main); pass --base <ref> or set $" + baseEnv)
}

// changedSince lists files that differ from base in the working tree, plus
// untracked files, relative to the root.
func changedSince(git gitFunc, base string) ([]string, error) {
	diff, err := git("diff", "--name-only", "-z", "--no-renames", "--relative", base)
	if err != nil {
		return nil, err
	}
	untracked, err := git("ls-files", "-o", "--exclude-standard", "-z")
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var files []string
	for _, output := range []string{diff, untracked} {
		for _, file := range splitGitPaths(output) {
			if file != "" && !seen[file] {
				seen[file] = true
				files = append(files, file)
			}
		}
	}
	sort.Strings(files)
	return files, nil
}

func splitGitPaths(output string) []string {
	if output == "" {
		return nil
	}
	paths := strings.Split(output, "\x00")
	if paths[len(paths)-1] == "" {
		paths = paths[:len(paths)-1]
	}
	return paths
}

// governsModule identifies changes to enforcement rules or to the Go
// dependency graph that can affect packages throughout the module.
func governsModule(file string) bool {
	switch file {
	case ".golangci.yml", ".golangci.yaml", ".golangci.json", ".golangci.toml", "go.mod", "go.sum", "go.work", "go.work.sum":
		return true
	}
	return strings.HasPrefix(file, "truss/")
}

// treeProbe answers the two filesystem questions scope classification asks.
type treeProbe struct {
	hasGoFiles   func(dir string) bool // dir (root-relative) holds at least one .go file
	nestedModule func(dir string) bool // dir belongs to a Go module below the root
}

// classifyChanged turns a changed-file list into a scope: the packages to
// check, whether the whole module must be checked, and the Go files the run
// cannot cover. If an entire package disappears, check the remaining module
// for broken imports. Fixtures under testdata are not part of any package.
func classifyChanged(files []string, probe treeProbe) engine.Scope {
	scope := engine.Scope{}
	dirs := map[string]bool{}
	for _, f := range files {
		if governsModule(f) {
			scope.Whole = true
			scope.Files = append(scope.Files, f)
			continue
		}
		if !scan.IsGoSourcePath(f) {
			continue
		}
		scope.Files = append(scope.Files, f)
		dir := path.Dir(f)
		switch {
		case probe.nestedModule(dir):
			scope.Skipped = append(scope.Skipped, f)
		case probe.hasGoFiles(dir):
			dirs[dir] = true
		default:
			scope.Whole = true
		}
	}
	if scope.Whole {
		return scope
	}
	for dir := range dirs {
		scope.Packages = append(scope.Packages, "./"+dir)
	}
	sort.Strings(scope.Packages)
	return scope
}

func diskProbe(root string) treeProbe {
	return treeProbe{
		hasGoFiles: func(dir string) bool {
			entries, err := os.ReadDir(filepath.Join(root, filepath.FromSlash(dir)))
			if err != nil {
				return false
			}
			for _, entry := range entries {
				if !entry.IsDir() && scan.IsGoSourcePath(entry.Name()) {
					return true
				}
			}
			return false
		},
		nestedModule: func(dir string) bool {
			for d := dir; d != "." && d != "/" && d != ""; d = path.Dir(d) {
				if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(d), "go.mod")); err == nil {
					return true
				}
			}
			return false
		},
	}
}

// explicitScope builds a scope from paths the user named. A directory means
// that package tree; a file means its package. A path that does not exist is
// an error: a check of nothing must not read as a clean check.
func explicitScope(root string, paths []string) (engine.Scope, error) {
	resolved, err := resolveExplicitPaths(root, paths, "scope")
	if err != nil {
		return engine.Scope{}, err
	}
	scope := engine.Scope{Files: make([]string, 0, len(resolved))}
	seen := map[string]bool{}
	for _, p := range resolved {
		clean := p.Path
		scope.Files = append(scope.Files, clean)
		if clean == "." {
			scope.Whole, scope.Packages = true, nil
		}
		if scope.Whole {
			continue
		}
		pattern := "./" + clean + "/..."
		if !p.IsDir {
			pattern = "./" + path.Dir(clean)
		}
		if !seen[pattern] {
			seen[pattern] = true
			scope.Packages = append(scope.Packages, pattern)
		}
	}
	sort.Strings(scope.Packages)
	return scope, nil
}

type resolvedPath struct {
	Path  string
	IsDir bool
}

func resolveExplicitPaths(root string, paths []string, purpose string) ([]resolvedPath, error) {
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("resolve --root %q: %w", root, err)
	}
	resolved := make([]resolvedPath, 0, len(paths))
	for _, raw := range paths {
		if raw == "" {
			return nil, fmt.Errorf("%s path cannot be empty", purpose)
		}
		candidate := filepath.Clean(raw)
		if !filepath.IsAbs(candidate) {
			candidate = filepath.Join(rootAbs, candidate)
		}
		rel, err := filepath.Rel(rootAbs, candidate)
		if err != nil || !filepath.IsLocal(rel) {
			return nil, fmt.Errorf("%s path %q is outside --root %q", purpose, raw, root)
		}
		info, err := os.Stat(candidate)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil, fmt.Errorf("%s path %q does not exist under --root %q", purpose, raw, root)
			}
			return nil, fmt.Errorf("stat %s path %q: %w", purpose, raw, err)
		}
		resolved = append(resolved, resolvedPath{Path: filepath.ToSlash(rel), IsDir: info.IsDir()})
	}
	return resolved, nil
}

// inferScope resolves what a check covers when no paths were given: the Go
// packages changed since the base.
func inferScope(root string, git gitFunc, baseFlag string, pt engine.Point) (engine.Scope, error) {
	base, err := resolveBase(git, baseFlag, pt)
	if err != nil {
		return engine.Scope{}, err
	}
	files, err := changedSince(git, base)
	if err != nil {
		return engine.Scope{}, err
	}
	scope := classifyChanged(files, diskProbe(root))
	if scopeEmpty(scope) && len(scope.Files) == 0 && len(files) > 0 {
		scope.Files = files
	}
	scope.DiffBase = base
	return scope, nil
}

// withDependents widens a scoped check to the packages that import what
// changed: the code a change can break without touching it. packageDirs
// lists the module's package directories and importers answers one step of
// the reverse import graph. One step is enough to catch a broken caller;
// what a caller's callers see is the caller's own package, unchanged.
func withDependents(scope engine.Scope, packageDirs []string, importers func(dirs []string) []string) engine.Scope {
	if scope.Whole || len(scope.Packages) == 0 {
		return scope
	}
	covered := map[string]bool{}
	for _, pattern := range scope.Packages {
		dir := strings.TrimPrefix(pattern, "./")
		if tree, ok := strings.CutSuffix(dir, "/..."); ok {
			for _, candidate := range packageDirs {
				if candidate == tree || strings.HasPrefix(candidate, tree+"/") {
					covered[candidate] = true
				}
			}
			continue
		}
		covered[dir] = true
	}
	changed := make([]string, 0, len(covered))
	for dir := range covered {
		changed = append(changed, dir)
	}
	for _, dir := range importers(changed) {
		if !covered[dir] {
			scope.Dependents = append(scope.Dependents, "./"+dir)
		}
	}
	sort.Strings(scope.Dependents)
	scope.Packages = append(scope.Packages, scope.Dependents...)
	sort.Strings(scope.Packages)
	return scope
}

// scopeEmpty reports whether a scope leaves nothing to check.
func scopeEmpty(s engine.Scope) bool {
	return !s.Whole && len(s.Packages) == 0
}

func describeScope(s engine.Scope) string {
	switch {
	case s.Whole:
		return "whole module"
	case s.DiffBase != "":
		return fmt.Sprintf("%d package(s) changed since %.12s%s", len(s.Packages)-len(s.Dependents), s.DiffBase, dependentNote(s))
	default:
		return fmt.Sprintf("%d path(s) given%s", len(s.Files), dependentNote(s))
	}
}

func dependentNote(s engine.Scope) string {
	if len(s.Dependents) == 0 {
		return ""
	}
	return fmt.Sprintf(", plus %d package(s) that import them", len(s.Dependents))
}
