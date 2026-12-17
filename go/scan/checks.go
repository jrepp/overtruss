package scan

import (
	"fmt"
	"path"
	"sort"
	"strings"

	"github.com/jrepp/overtruss/internal/limits"
)

// PackageFileLimit is the number of production Go files past which a
// package directory is recorded by the package-files check. Twenty is
// about what a reader can hold as one thing: nine in ten packages of a
// healthy module are well under it.
const PackageFileLimit = 20

const (
	checkGoStatements    = "go-statements"
	checkProcessExits    = "process-exits"
	checkPanics          = "panics"
	checkStoreAssertions = "store-assertions"
	checkSuppressions    = "suppressions"
	checkAmbientTerminal = "ambient-terminal"
	checkTableTests      = "table-tests"
	checkBodyComments    = "body-comments"
	checkPackageFiles    = "package-files"
	CheckImportEdges     = "import-edges"
)

type counterSpec struct {
	name   string
	prefix string
	word   string
}

// SiteKind describes how a scan check aggregates finding paths into unit sites.
type SiteKind int

// The scan site aggregation kinds.
const (
	SiteParentDir SiteKind = iota
	SitePathCount
	SitePathTotal
)

// CheckSpec registers one syntactic scan check, its counters, and how its
// findings aggregate into package sites.
type CheckSpec struct {
	Name     string
	Site     SiteKind
	counters []counterSpec
}

func registeredScanChecks() []CheckSpec {
	return []CheckSpec{
		{Name: checkGoStatements, Site: SiteParentDir, counters: []counterSpec{{countGo, "", "go statement"}}},
		{Name: checkProcessExits, Site: SiteParentDir, counters: []counterSpec{
			{countFatal, "fatal:", "fatal(...) ends the process outside func main"},
			{countLogFatal, "log.Fatal:", "log.Fatal ends the process outside func main"},
			{countOSExit, "os.Exit:", "os.Exit ends the process outside func main"},
		}},
		{Name: checkPanics, Site: SiteParentDir, counters: []counterSpec{{countPanic, "", countPanic}}},
		{Name: checkStoreAssertions, Site: SiteParentDir, counters: []counterSpec{{countStoreAssert, "", "type assertion on a store value"}}},
		{Name: checkSuppressions, Site: SiteParentDir, counters: []counterSpec{
			{countNolint, "nolint:", "nolint directive"},
			{countNosec, "nosec:", "nosec annotation"},
		}},
		{Name: checkAmbientTerminal, Site: SiteParentDir, counters: []counterSpec{{countTerminal, "", "ambient terminal output in a managed process path"}}},
		{Name: checkTableTests, Site: SiteParentDir, counters: []counterSpec{{countCases, "", "test repeats one call with literal inputs; make the cases a table"}}},
		{Name: checkBodyComments, Site: SiteParentDir, counters: []counterSpec{{countComment, "", "comment that is not a container doc comment; put the contract in the doc comment of the enclosing declaration"}}},
		{Name: checkPackageFiles, Site: SitePathTotal},
		{Name: CheckImportEdges, Site: SitePathCount},
		{Name: CheckLayerEdges, Site: SitePathCount},
	}
}

func scanSpecFor(check string) (CheckSpec, bool) {
	for _, spec := range registeredScanChecks() {
		if spec.Name == check {
			return spec, true
		}
	}
	return CheckSpec{}, false
}

// SiteAggregation returns how check aggregates findings into package sites.
func SiteAggregation(check string) SiteKind {
	if spec, ok := scanSpecFor(check); ok {
		return spec.Site
	}
	return SiteParentDir
}

func countersFor(check string) ([]counterSpec, bool) {
	spec, ok := scanSpecFor(check)
	if !ok || len(spec.counters) == 0 {
		return nil, false
	}
	return spec.counters, true
}

// Finding pairs the displayed evidence row with the source path that produced
// it. Path is a file for site checks, a package directory for package-files,
// and the importing package directory for import-edges.
type Finding struct {
	Path string
	Text string
}

// FindingTexts returns the reader-facing rows in the worker's order.
func FindingTexts(findings []Finding) []string {
	var rows []string
	for _, finding := range findings {
		rows = append(rows, finding.Text)
	}
	return rows
}

// Findings returns ordered display rows paired with the source path that
// produced each row. include has the same path matching semantics as Count.
func (t *Tree) Findings(check string, include []string) ([]Finding, error) {
	return t.FindingsWithLimits(check, include, limits.Config{})
}

// FindingsWithLimits returns findings using project thresholds and path overrides.
func (t *Tree) FindingsWithLimits(check string, include []string, configured limits.Config) ([]Finding, error) {
	if err := validateCheckInclude(check, include); err != nil {
		return nil, err
	}
	if counters, ok := countersFor(check); ok {
		return t.siteFindings(counters, include, configured), nil
	}
	var out []Finding
	switch check {
	case checkPackageFiles:
		for dir, n := range packageFiles(t, include, configured) {
			out = append(out, Finding{Path: dir, Text: fmt.Sprintf("%s (%d)", dir, n)})
		}
	case CheckImportEdges:
		for from, tos := range t.edges(false, include) {
			for to := range tos {
				out = append(out, Finding{Path: from, Text: fmt.Sprintf("%s -> %s (1)", from, to)})
			}
		}
	case CheckLayerEdges:
		return nil, ErrNeedsLayerPolicy
	default:
		return nil, fmt.Errorf("trussscan: cannot list findings for %q", check)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Text < out[j].Text })
	return out, nil
}

func (t *Tree) siteFindings(counters []counterSpec, include []string, configured limits.Config) []Finding {
	files := make([]string, 0, len(t.Files))
	for rel := range t.Files {
		if included(rel, include) {
			files = append(files, rel)
		}
	}
	sort.Strings(files)
	var out []Finding
	type site struct {
		line int
		what string
	}
	for _, rel := range files {
		var sites []site
		for _, counter := range counters {
			if !countsIn(counter.name, rel) {
				continue
			}
			lines := t.Files[rel].Lines[counter.name]
			if counter.name == countCases {
				lines = repeatedCaseLines(t.Files[rel], configured.Value(limits.TableTestCases, rel, RepeatedCaseLimit))
			}
			for _, line := range lines {
				sites = append(sites, site{line, counter.word})
			}
		}
		sort.Slice(sites, func(i, j int) bool {
			if sites[i].line != sites[j].line {
				return sites[i].line < sites[j].line
			}
			return sites[i].what < sites[j].what
		})
		for _, s := range sites {
			out = append(out, Finding{Path: rel, Text: fmt.Sprintf("%s:%d %s", rel, s.line, s.what)})
		}
	}
	return out
}

// countsIn reports whether a counter reads the file: the case counter reads
// test files, the comment counter reads every file, and any other reads
// production files.
func countsIn(counter, rel string) bool {
	switch counter {
	case countCases:
		return isTest(rel)
	case countComment:
		return true
	}
	return !isTest(rel)
}

// Checks lists the check names, sorted.
func Checks() []string {
	specs := registeredScanChecks()
	names := make([]string, 0, len(specs))
	for _, spec := range specs {
		names = append(names, spec.Name)
	}
	sort.Strings(names)
	return names
}

// Known reports whether name is a check this package runs.
func Known(name string) bool {
	_, ok := scanSpecFor(name)
	return ok
}

// Count runs one check over the tree. include narrows it to matching
// paths; none means every file. A pattern ending in "/" matches a
// directory tree, any other is a path.Match pattern on the whole path.
func (t *Tree) Count(check string, include []string) (map[string]int, error) {
	return t.CountWithLimits(check, include, limits.Config{})
}

// CountWithLimits returns the measurements used by findings and baselines,
// applying project thresholds and path overrides.
func (t *Tree) CountWithLimits(check string, include []string, configured limits.Config) (map[string]int, error) {
	if err := validateCheckInclude(check, include); err != nil {
		return nil, err
	}
	if check == checkSuppressions {
		return t.suppressionCounts(include), nil
	}
	if counters, ok := countersFor(check); ok {
		return perFileWithLimits(counters, configured)(t, include), nil
	}
	switch check {
	case checkPackageFiles:
		return packageFiles(t, include, configured), nil
	case CheckImportEdges:
		return importEdges(t, include), nil
	case CheckLayerEdges:
		return nil, ErrNeedsLayerPolicy
	default:
		return nil, fmt.Errorf("trussscan: unknown check %q", check)
	}
}

func (t *Tree) suppressionCounts(include []string) map[string]int {
	out := map[string]int{}
	for rel, facts := range t.Files {
		if !included(rel, include) || !countsIn(countNolint, rel) {
			continue
		}
		for _, suppression := range facts.Suppressions {
			out[suppressionInventoryKey(rel, suppression)]++
		}
	}
	return out
}

func validateCheckInclude(check string, include []string) error {
	if !Known(check) {
		return fmt.Errorf("trussscan: unknown check %q (known: %s)", check, strings.Join(Checks(), ", "))
	}
	for _, pattern := range include {
		if _, err := path.Match(pattern, ""); err != nil {
			return fmt.Errorf("trussscan: include pattern %q: %w", pattern, err)
		}
	}
	return nil
}

// included reports whether rel is in scope of the include patterns.
func included(rel string, include []string) bool {
	if len(include) == 0 {
		return true
	}
	for _, pattern := range include {
		if strings.HasSuffix(pattern, "/") {
			if strings.HasPrefix(rel, pattern) {
				return true
			}
			continue
		}
		if ok, err := path.Match(pattern, rel); err == nil && ok {
			return true
		}
	}
	return false
}

// perFileWithLimits reports named counters of each file, applying the
// project-configured repeated-case threshold where relevant.
func perFileWithLimits(prefixes []counterSpec, configured limits.Config) func(*Tree, []string) map[string]int {
	return func(t *Tree, include []string) map[string]int {
		out := map[string]int{}
		for rel, facts := range t.Files {
			if !included(rel, include) {
				continue
			}
			for _, counter := range prefixes {
				if !countsIn(counter.name, rel) {
					continue
				}
				lines := facts.Lines[counter.name]
				if counter.name == countCases {
					lines = repeatedCaseLines(facts, configured.Value(limits.TableTestCases, rel, RepeatedCaseLimit))
				}
				if n := len(lines); n > 0 {
					out[counter.prefix+rel] = n
				}
			}
		}
		return out
	}
}

func repeatedCaseLines(facts FileFacts, threshold int) []int {
	var lines []int
	for _, item := range facts.RepeatedCases {
		if item.Calls >= threshold {
			lines = append(lines, item.Line)
		}
	}
	return lines
}

// packageFiles reports the production Go file count of every directory
// over the limit. Test files are not counted: a well-tested package is not
// a larger thing to understand. Neither is a file that needs a test build
// tag. Per-platform variants of one file count once: hub_up_unix.go and
// hub_up_windows.go are one file to a reader, the stem hub_up.
func packageFiles(t *Tree, include []string, configured limits.Config) map[string]int {
	perDir := map[string]map[string]bool{}
	for rel, facts := range t.Files {
		if isTest(rel) || facts.TestTagged || !included(rel, include) {
			continue
		}
		dir := path.Dir(rel)
		if perDir[dir] == nil {
			perDir[dir] = map[string]bool{}
		}
		perDir[dir][fileStem(path.Base(rel))] = true
	}
	out := map[string]int{}
	for dir, stems := range perDir {
		if n := len(stems); n > configured.DirectoryValue(limits.PackageFiles, dir, PackageFileLimit) {
			out[dir] = n
		}
	}
	return out
}

// fileStem strips one trailing platform suffix from a Go file name: the
// per-platform variants of a file share a stem and count once. In a tree
// that compiles, two files of one directory sharing a stem are always
// variants: unconstrained files with the same declarations would not build.
func fileStem(name string) string {
	stem := strings.TrimSuffix(name, ".go")
	if i := strings.LastIndex(stem, "_"); i > 0 && isPlatformSuffix(stem[i+1:]) {
		stem = stem[:i]
	}
	return stem
}

// edges returns, for every package directory of the root module, the
// module-internal directories it imports. Test files count when withTests
// is set.
func (t *Tree) edges(withTests bool, include []string) map[string]map[string]bool {
	out := map[string]map[string]bool{}
	if t.Module == "" {
		return out
	}
	for rel, facts := range t.Files {
		if !t.inRootModule(rel) || (isTest(rel) && !withTests) {
			continue
		}
		from := path.Dir(rel)
		if !included(from+"/", include) && !included(from, include) {
			continue
		}
		for _, imp := range facts.Imports {
			to, ok := t.moduleDir(imp)
			if !ok || to == from {
				continue
			}
			if out[from] == nil {
				out[from] = map[string]bool{}
			}
			out[from][to] = true
		}
	}
	return out
}

// moduleDir maps an import path to its directory in the root module.
func (t *Tree) moduleDir(importPath string) (string, bool) {
	if importPath == t.Module {
		return ".", true
	}
	if rest, ok := strings.CutPrefix(importPath, t.Module+"/"); ok {
		return rest, t.inRootModule(rest + "/x.go")
	}
	return "", false
}

// importEdges reports each import between two packages of the module, once:
// the module's dependency structure, one line per edge. Tests are left out:
// what a test imports is not part of what the package depends on.
func importEdges(t *Tree, include []string) map[string]int {
	out := map[string]int{}
	for from, tos := range t.edges(false, include) {
		for to := range tos {
			out[from+" -> "+to] = 1
		}
	}
	return out
}

// Importers returns the package directories of the root module that import
// any of dirs, test files included, sorted, without dirs themselves. It is
// one step of the reverse dependency graph: the packages a change to dirs
// can break directly.
func (t *Tree) Importers(dirs []string) []string {
	changed := make(map[string]bool, len(dirs))
	for _, d := range dirs {
		changed[path.Clean(d)] = true
	}
	var out []string
	for from, tos := range t.edges(true, nil) {
		if changed[from] {
			continue
		}
		for to := range tos {
			if changed[to] {
				out = append(out, from)
				break
			}
		}
	}
	sort.Strings(out)
	return out
}

// PackageDirs lists the directories of the root module that hold Go files,
// sorted.
func (t *Tree) PackageDirs() []string {
	seen := map[string]bool{}
	for rel := range t.Files {
		if t.inRootModule(rel) {
			seen[path.Dir(rel)] = true
		}
	}
	out := make([]string, 0, len(seen))
	for dir := range seen {
		out = append(out, dir)
	}
	sort.Strings(out)
	return out
}
