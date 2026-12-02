package scan

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"go/build/constraint"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"

	"golang.org/x/mod/modfile"
)

// factsVersion names the shape and meaning of FileFacts. Changing a counter
// or what a fact answers changes what a cached entry means, so it changes
// this too.
const factsVersion = "trussscan-facts/18"
const goModFile = "go.mod"
const maxScanErrors = 3
const cacheDirectoryMode = 0o750

// Counter names, as stored in FileFacts.
const (
	countGo          = "go"
	countFatal       = "fatal"
	countLogFatal    = "log.Fatal"
	countOSExit      = "os.Exit"
	countPanic       = "panic"
	countStoreAssert = "store-assert"
	countNolint      = "nolint"
	countNosec       = "nosec"
	countTerminal    = "ambient-terminal"
	countCases       = "repeated-cases"
	countComment     = "loose-comment"
)

// FileFacts is everything the checks need from one file. It depends only on
// the file's content, never on its path, so it can be remembered by content
// hash.
type FileFacts struct {
	PhysicalLines int      `json:"physicalLines"`
	Package       string   `json:"package"`
	Imports       []string `json:"imports,omitempty"`
	// Lines holds, per counter, the line of every occurrence. The count is
	// its length.
	Lines map[string][]int `json:"lines,omitempty"`
	// RepeatedCases records each test's largest repeated call group, so a
	// project can change the threshold without rescanning source text.
	RepeatedCases []RepeatedCaseFact `json:"repeatedCases,omitempty"`
	// Suppressions records stable rule and source anchors, with the line kept
	// only for display. Inventory keys deliberately exclude line numbers.
	Suppressions []SuppressionFact `json:"suppressions,omitempty"`
	// TestTagged reports whether a file requires a build tag ending in _test.
	TestTagged bool `json:"testTagged,omitempty"`
}

// RepeatedCaseFact is a test function and the number of repeated calls it has.
type RepeatedCaseFact struct {
	Line  int       `json:"line"`
	Calls int       `json:"calls"`
	Pos   token.Pos `json:"-"`
}

// SuppressionFact is one waiver's path-independent source anchor. Its
// inventory key is bound to the current file path when counts are built.
type SuppressionFact struct {
	Line     int             `json:"line"`
	Kind     suppressionKind `json:"kind"`
	Rules    []string        `json:"rules,omitempty"`
	Anchor   string          `json:"anchor"`
	SiteHash string          `json:"siteHash"`
}

// analyze computes a file's facts from its source. Empty facts are left nil,
// as they are after a cache round trip, so remembered and parsed facts compare
// equal.
func analyze(name string, src []byte) (FileFacts, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, name, src, parser.SkipObjectResolution|parser.ParseComments)
	if err != nil {
		return FileFacts{}, fmt.Errorf("parse %s: %w", name, err)
	}
	lines := func(sites []token.Pos) []int {
		out := make([]int, 0, len(sites))
		for _, pos := range sites {
			out = append(out, fset.PositionFor(pos, false).Line)
		}
		return out
	}
	fatal, logFatal, osExit := exitSites(f)
	var nolint, nosec []int
	facts := FileFacts{PhysicalLines: fset.File(f.Pos()).LineCount(), Package: f.Name.Name, TestTagged: !productionBuildable(goBuildLine(src))}
	facts.Suppressions = suppressionFacts(f, fset, src)
	for _, suppression := range facts.Suppressions {
		switch suppression.Kind {
		case suppressionNolint:
			nolint = append(nolint, suppression.Line)
		case suppressionNosec:
			nosec = append(nosec, suppression.Line)
		}
	}
	if imports := Imports(f); len(imports) > 0 {
		facts.Imports = imports
	}
	facts.RepeatedCases = repeatedCaseCounts(f, fset)
	var caseLines []int
	for _, item := range facts.RepeatedCases {
		if item.Calls >= RepeatedCaseLimit {
			caseLines = append(caseLines, item.Line)
		}
	}
	for name, found := range map[string][]int{
		countGo: lines(goSites(f)), countFatal: lines(fatal), countLogFatal: lines(logFatal), countOSExit: lines(osExit),
		countPanic: lines(panicSites(f)), countStoreAssert: lines(storeAssertSites(f)), countNolint: nolint, countNosec: nosec,
		countCases: caseLines, countTerminal: lines(terminalSites(f)), countComment: lines(looseCommentSites(f)),
	} {
		if len(found) > 0 {
			if facts.Lines == nil {
				facts.Lines = map[string][]int{}
			}
			facts.Lines[name] = found
		}
	}
	return facts, nil
}

// Tree is the scanned source tree: facts for every Go file under a root.
type Tree struct {
	// Files maps a slash-separated path relative to the root to its facts.
	Files map[string]FileFacts
	// Module is the module path declared by the root's go.mod, or "".
	Module string
	// Nested lists directories below the root that are modules of their own.
	Nested []string
	// Parsed and Reused count the files analyzed and the files answered
	// from the cache in this scan.
	Parsed, Reused int
}

// cacheFile is the on-disk shape of the facts cache.
type cacheFile struct {
	Version string               `json:"version"`
	Facts   map[string]FileFacts `json:"facts"`
}

// ignoredName identifies hidden and underscore-prefixed entries, fixtures,
// and dependency directories outside the scanned tree.
func ignoredName(name string) bool {
	return strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") ||
		name == "node_modules" || name == "vendor" || name == "testdata"
}

// IsGoSourcePath reports whether rel is a repository-relative Go source path
// that the scanner includes. It accepts a basename for callers that only
// have a directory entry name.
func IsGoSourcePath(rel string) bool {
	if !filepath.IsLocal(rel) || !strings.HasSuffix(rel, ".go") {
		return false
	}
	for part := range strings.SplitSeq(filepath.ToSlash(filepath.Clean(rel)), "/") {
		if ignoredName(part) {
			return false
		}
	}
	return true
}

// goFiles lists every Go file under root, as slash-separated relative
// paths, with the nested modules found on the way. In a git checkout the
// list is the tracked and staged files (`git ls-files`) that still exist
// in the working tree — a move deletes its source files before staging the
// deletion, and the index can keep listing a path whose file is gone,
// which the scan cannot open — so a stray untracked file cannot fail a
// local scan that CI, which never sees one, passes; anywhere else the list
// comes from a filesystem walk.
func goFilesContext(ctx context.Context, root string) (files, nested []string, err error) {
	if files, nested, err = gitFilesContext(ctx, root); err == nil {
		return files, nested, nil
	}
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, walkErr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if walkErr != nil {
			return walkErr
		}
		rel, relErr := filepath.Rel(root, p)
		if relErr != nil {
			return relErr
		}
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if p != root && ignoredName(d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		switch {
		case d.Name() == goModFile && rel != goModFile:
			nested = append(nested, path.Dir(rel))
		case IsGoSourcePath(d.Name()):
			files = append(files, rel)
		}
		return nil
	})
	return files, nested, err
}

// gitFiles lists the tracked and staged files git sees under root, as
// slash paths relative to root, with the nested modules found among them.
// An error means root is not a git checkout or git is unavailable, and the
// caller falls back to walking the filesystem.
func gitFilesContext(ctx context.Context, root string) (files, nested []string, err error) {
	cmd := exec.CommandContext(ctx, "git", "ls-files", "-z")
	cmd.Dir = root
	out, err := cmd.Output()
	if err != nil {
		return nil, nil, err
	}
	for _, rel := range strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00") {
		if rel == "" {
			continue
		}
		if _, statErr := os.Stat(filepath.Join(root, filepath.FromSlash(rel))); statErr != nil {
			continue
		}
		switch {
		case path.Base(rel) == goModFile && rel != goModFile:
			nested = append(nested, path.Dir(rel))
		case IsGoSourcePath(rel):
			files = append(files, rel)
		}
	}
	sort.Strings(files)
	sort.Strings(nested)
	return files, nested, nil
}

// Scan reads every Go file under root and returns its facts. Use ScanContext
// when the caller needs cancellation. cachePath names a file that remembers
// facts by content hash between scans; "" scans without one. A cache that
// cannot be read is ignored and one that cannot be written is not an error:
// the cache only ever saves work.
func Scan(root, cachePath string) (*Tree, error) {
	return ScanContext(context.Background(), root, cachePath)
}

// ScanContext reads Go files under root until they have been analyzed or ctx
// is canceled. cachePath names a file that remembers facts by content hash.
func ScanContext(ctx context.Context, root, cachePath string) (*Tree, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("scan %s: %w", root, err)
	}
	files, nested, err := goFilesContext(ctx, root)
	if err != nil {
		return nil, fmt.Errorf("trussscan: walk %s: %w", root, err)
	}
	known := readCache(cachePath)
	tree := &Tree{Files: make(map[string]FileFacts, len(files)), Module: ModulePath(root), Nested: nested}
	fresh := make(map[string]FileFacts, len(files))

	var mu sync.Mutex
	var errs []error
	jobs := make(chan string)
	var wg sync.WaitGroup
	for range max(1, runtime.NumCPU()) {
		wg.Go(func() {
			for rel := range jobs {
				if ctx.Err() != nil {
					continue
				}
				src, readErr := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
				if readErr != nil {
					mu.Lock()
					errs = append(errs, readErr)
					mu.Unlock()
					continue
				}
				sum := sha256.Sum256(src)
				key := hex.EncodeToString(sum[:])
				facts, hit := known[key]
				var parseErr error
				if !hit {
					facts, parseErr = analyze(rel, src)
				}
				mu.Lock()
				switch {
				case parseErr != nil:
					errs = append(errs, parseErr)
				case hit:
					tree.Reused++
				default:
					tree.Parsed++
				}
				if parseErr == nil {
					tree.Files[rel] = facts
					fresh[key] = facts
				}
				mu.Unlock()
			}
		})
	}
feed:
	for _, rel := range files {
		select {
		case jobs <- rel:
		case <-ctx.Done():
			break feed
		}
	}
	close(jobs)
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("scan %s: %w", root, err)
	}
	if len(errs) > 0 {
		sort.Slice(errs, func(i, j int) bool { return errs[i].Error() < errs[j].Error() })
		return nil, fmt.Errorf("trussscan: %w", errors.Join(errs[:min(len(errs), maxScanErrors)]...))
	}
	if tree.Parsed > 0 {
		writeCache(cachePath, fresh)
	}
	return tree, nil
}

func readCache(file string) map[string]FileFacts {
	if file == "" {
		return nil
	}
	data, err := os.ReadFile(filepath.Clean(file))
	if err != nil {
		return nil
	}
	var c cacheFile
	if json.Unmarshal(data, &c) != nil || c.Version != factsVersion {
		return nil
	}
	return c.Facts
}

// writeCache replaces the cache with the facts of this scan, through a
// rename so a concurrent reader never sees half a file.
func writeCache(file string, facts map[string]FileFacts) {
	if file == "" {
		return
	}
	data, err := json.Marshal(cacheFile{Version: factsVersion, Facts: facts})
	if err != nil || os.MkdirAll(filepath.Dir(file), cacheDirectoryMode) != nil {
		return
	}
	tmp, err := os.CreateTemp(filepath.Dir(file), ".scan-*")
	if err != nil {
		return
	}
	_, writeErr := tmp.Write(data)
	if closeErr := tmp.Close(); writeErr != nil || closeErr != nil || os.Rename(tmp.Name(), file) != nil {
		_ = os.Remove(tmp.Name())
	}
}

// ModulePath reads the module path from the root go.mod, or returns "" when
// the file is absent or malformed.
func ModulePath(root string) string {
	data, err := os.ReadFile(filepath.Join(root, goModFile))
	if err != nil {
		return ""
	}
	return modfile.ModulePath(data)
}

// inRootModule reports whether a file belongs to the root's own module and
// not to a module nested below it.
func (t *Tree) inRootModule(rel string) bool {
	for _, dir := range t.Nested {
		if strings.HasPrefix(rel, dir+"/") {
			return false
		}
	}
	return true
}

// isTest reports whether rel is a test file.
func isTest(rel string) bool { return strings.HasSuffix(rel, "_test.go") }

const (
	goosAIX       = "aix"
	goosAndroid   = "android"
	goosDarwin    = "darwin"
	goosDragonfly = "dragonfly"
	goosFreeBSD   = "freebsd"
	goosIllumos   = "illumos"
	goosIOS       = "ios"
	goosJS        = "js"
	goosLinux     = "linux"
	goosNetBSD    = "netbsd"
	goosOpenBSD   = "openbsd"
	goosPlan9     = "plan9"
	goosSolaris   = "solaris"
	goosWASIP1    = "wasip1"
	goosWindows   = "windows"
)

// buildGOOS lists every GOOS a production build can target.
func buildGOOS() []string {
	return []string{
		goosAIX, goosAndroid, goosDarwin, goosDragonfly, goosFreeBSD, goosIllumos, goosIOS, goosJS,
		goosLinux, goosNetBSD, goosOpenBSD, goosPlan9, goosSolaris, goosWASIP1, goosWindows,
	}
}

func isBuildGOOS(name string) bool {
	switch name {
	case goosAIX, goosAndroid, goosDarwin, goosDragonfly, goosFreeBSD, goosIllumos, goosIOS, goosJS,
		goosLinux, goosNetBSD, goosOpenBSD, goosPlan9, goosSolaris, goosWASIP1, goosWindows:
		return true
	default:
		return false
	}
}

func isUnixGOOS(name string) bool {
	switch name {
	case goosAIX, goosAndroid, goosDarwin, goosDragonfly, goosFreeBSD, goosIllumos, goosIOS, goosLinux, goosNetBSD, goosOpenBSD, goosSolaris:
		return true
	default:
		return false
	}
}

func isPlatformSuffix(name string) bool {
	return name == "other" || name == "unix" || isBuildGOOS(name)
}

// goBuildLine returns the //go:build line before the package clause, or "".
// The constraint is part of the file's content, so the answer is remembered
// with the rest of the facts. The scan stops at the first non-comment line,
// the package clause.
func goBuildLine(src []byte) string {
	for _, line := range strings.Split(string(src), "\n") {
		line = strings.TrimSpace(line)
		switch {
		case line == "":
			continue
		case strings.HasPrefix(line, "//"):
			if constraint.IsGoBuild(line) {
				return line
			}
		default:
			return ""
		}
	}
	return ""
}

// productionBuildable reports whether a file with this //go:build line
// compiles in a production build: under some GOOS, without a test build
// tag. The question is whether the file is part of the package a reader
// sees, not which platform it serves, so every GOOS is tried, the unix
// tag follows that GOOS, and every other tag is treated as available. A
// file without a constraint, or with one that cannot be parsed (the build
// fails elsewhere), is production code.
func productionBuildable(line string) bool {
	if !constraint.IsGoBuild(line) {
		return true
	}
	expr, err := constraint.Parse(line)
	if err != nil {
		return true
	}
	for _, name := range buildGOOS() {
		if expr.Eval(func(tag string) bool {
			if strings.HasSuffix(tag, "_test") {
				return false
			}
			if tag == "unix" {
				return isUnixGOOS(name)
			}
			return tag == name || !isBuildGOOS(tag)
		}) {
			return true
		}
	}
	return false
}
