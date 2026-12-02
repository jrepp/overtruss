package main

import (
	"embed"
	"fmt"
	"html/template"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/jrepp/overtruss/go/reach"
	"github.com/jrepp/overtruss/go/scan"
	"github.com/jrepp/overtruss/internal/engine"
	"github.com/jrepp/overtruss/truss"
)

// manualPath and related values identify the generated truss manual. It has a
// section per truss with the rule, gate report, and before/after acceptance
// examples. TestTrussAcceptance checks that the page matches this run;
// `just truss-manual` writes an updated page.
const (
	manualPath   = "truss/manual.html"
	manualEnv    = "OVERTRUSS_MANUAL"
	manualUpdate = "update"
)

// manualFile is one example file as the reader sees it.
type manualFile struct {
	Name string
	Text string
}

// manualEntry is one truss's section.
type manualEntry struct {
	Regressions []regressionCase
	Truss       engine.Truss
	Reports     []string // what the gate said about the code before the fix
	Before      []manualFile
	After       []manualFile
	Note        string // said in place of code, when the example is not code
}

type manualFamily struct{ code, title string }

// manualFamilies names the registry's families in the order the manual lists them.
func manualFamilies() [22]manualFamily {
	return [22]manualFamily{
		{"architecture", "Architecture"},
		{"complexity", "Complexity"},
		{"concurrency", "Concurrency"},
		{"configuration", "Configuration"},
		{"context", "Context"},
		{"correctness", "Correctness"},
		{"determinism", "Determinism"},
		{"documentation", "Documentation"},
		{"errors", "Errors"},
		{"governance", "Governance"},
		{"lifecycle", "Lifecycle"},
		{"maintenance", "Maintenance"},
		{"output", "Output"},
		{"reachability", "Reachability"},
		{"readability", "Readability"},
		{"resources", "Resources"},
		{"review", "Review"},
		{"security", "Security"},
		{"state", "State"},
		{"style", "Style"},
		{"testing", "Testing"},
		{"types", "Types"},
	}
}

// exampleFiles reads a fixture directory, or a single fixture file, as the
// reader should see it: paths relative to the example, the license header
// dropped.
func exampleFiles(t *testing.T, root string) []manualFile {
	t.Helper()
	info, err := os.Stat(root)
	require.NoError(t, err)
	if !info.IsDir() {
		data, err := os.ReadFile(root)
		require.NoError(t, err)
		return []manualFile{{Name: filepath.Base(root), Text: string(data)}}
	}
	var files []manualFile
	require.NoError(t, filepath.WalkDir(root, func(file string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, file)
		if err != nil {
			return err
		}
		files = append(files, manualFile{Name: filepath.ToSlash(rel), Text: string(data)})
		return nil
	}))
	sort.Slice(files, func(i, j int) bool { return files[i].Name < files[j].Name })
	return files
}

// manualEntries builds one section per acceptance case from the evidence
// the acceptance run gathered.
func manualEntries(t *testing.T, ev acceptanceEvidence, idx acceptanceIndex) []manualEntry {
	t.Helper()
	fixture := func(rel string) string { return filepath.Join(ev.b.root, ev.fixtures, filepath.FromSlash(rel)) }
	entries := make([]manualEntry, 0, len(idx.Cases))
	for _, c := range idx.Cases {
		p := trussByID(ev.b.reg, c.Truss)
		entry := manualEntry{Truss: *p, Regressions: c.Regressions}
		prefix := ev.fixtures + "/" + c.Negative + "/"
		switch c.Kind {
		case caseLint:
			for _, issue := range ev.under(c.Negative) {
				if owner, _ := ev.b.claims.Attribute(issue.FromLinter, issue.Text); owner == p.ID {
					entry.Reports = append(entry.Reports, fmt.Sprintf("%s:%d %s: %s",
						strings.TrimPrefix(filepath.ToSlash(issue.Pos.Filename), prefix), issue.Pos.Line, issue.FromLinter, issue.Text))
				}
			}
		case caseTyped:
			for _, f := range ev.reachFindings(p.Control.Check) {
				if strings.HasPrefix(f.File, prefix) {
					what := "nothing calls it, not even a test"
					if p.Control.Check == reach.CheckUntested {
						what = "public API no test reaches"
					}
					entry.Reports = append(entry.Reports, fmt.Sprintf("%s:%d %s: %s", strings.TrimPrefix(f.File, prefix), f.Line, f.Func, what))
				}
			}
			for _, f := range ev.typed {
				if f.Check == p.Control.Check && strings.HasPrefix(f.File, prefix) {
					entry.Reports = append(entry.Reports, fmt.Sprintf("%s:%d %s", strings.TrimPrefix(f.File, prefix), f.Line, f.Message))
				}
			}
		case caseScan:
			source := fixture(c.Negative)
			if c.Generate != "" {
				entry.Note = fmt.Sprintf("A package directory may hold at most %d production Go files; test files are not counted. The example is generated: a directory of %d files is reported, and the same package split so no directory holds more than %d is not.",
					scan.PackageFileLimit, scan.PackageFileLimit+1, scan.PackageFileLimit)
				source = packageOfSize(t, scan.PackageFileLimit+1)
			}
			tree, err := scan.Scan(source, "")
			require.NoError(t, err)
			findings, err := tree.Findings(p.Control.Check, nil)
			require.NoError(t, err)
			entry.Reports = scan.FindingTexts(findings)
		case caseCoverage:
			entry.Note = fmt.Sprintf("The gate runs no tests. It reads the coverage profile the test run wrote (`%s`) and compares each package with the truss's `target`, here %d%%. The example is two profiles of the same code: in the first the tests never reach one function of package cart; in the second a test was added for it.",
				coverageCommand(coverageDefault), p.Control.Target)
			b := ev.b
			b.coverage = ev.fixtures + "/" + c.Negative
			tallies, err := b.coverTallies([]engine.Code{p.ID})
			require.NoError(t, err)
			entry.Reports = scan.FindingTexts(tallies[p.ID].lines)
		case caseReview:
			entry.Note = "This rule is a judgment, so no tool decides it. The gate reads the review verdicts recorded for the pull request's head commit: an unresolved blocking verdict holds, a gate verdict passes, and no verdict at all is an outstanding review."
			entry.Reports = []string{"hold: a blocking review verdict is unresolved at the head commit"}
		}
		sortReports(entry.Reports)
		if c.Negative != "" && c.Generate == "" {
			entry.Before, entry.After = exampleFiles(t, fixture(c.Negative)), exampleFiles(t, fixture(c.Positive))
		}
		entries = append(entries, entry)
	}
	return entries
}

// sortReports orders report lines by file, then by line number as a
// number, so the page does not depend on the order a tool happened to
// print in.
func sortReports(lines []string) {
	site := func(line string) (string, int) {
		where, _, _ := strings.Cut(line, " ")
		file, num, _ := strings.Cut(where, ":")
		n, _ := strconv.Atoi(num)
		return file, n
	}
	sort.SliceStable(lines, func(i, j int) bool {
		fi, ni := site(lines[i])
		fj, nj := site(lines[j])
		if fi != fj {
			return fi < fj
		}
		if ni != nj {
			return ni < nj
		}
		return lines[i] < lines[j]
	})
}

// changedLines marks the lines of before that are not in after and the
// lines of after that are not in before, by longest common subsequence.
func changedLines(before, after []string) (removed, added []bool) {
	lcs := make([][]int, len(before)+1)
	for i := range lcs {
		lcs[i] = make([]int, len(after)+1)
	}
	for i := len(before) - 1; i >= 0; i-- {
		for j := len(after) - 1; j >= 0; j-- {
			if before[i] == after[j] {
				lcs[i][j] = lcs[i+1][j+1] + 1
			} else {
				lcs[i][j] = max(lcs[i+1][j], lcs[i][j+1])
			}
		}
	}
	removed, added = make([]bool, len(before)), make([]bool, len(after))
	i, j := 0, 0
	for i < len(before) && j < len(after) {
		switch {
		case before[i] == after[j]:
			i, j = i+1, j+1
		case lcs[i+1][j] >= lcs[i][j+1]:
			removed[i] = true
			i++
		default:
			added[j] = true
			j++
		}
	}
	for ; i < len(before); i++ {
		removed[i] = true
	}
	for ; j < len(after); j++ {
		added[j] = true
	}
	return removed, added
}

// sourceLines splits an example into display lines. Tabs become spaces:
// a browser measures tab stops from the line number, not from the code.
func sourceLines(text string) []string {
	return strings.Split(strings.ReplaceAll(strings.TrimRight(text, "\n"), "\t", "    "), "\n")
}

// proseParts splits inline code spans. The template escapes both text and code.
func proseParts(text string) []string {
	parts := strings.Split(text, "`")
	if len(parts)%2 == 0 {
		return []string{text}
	}
	return parts
}

// An example longer than exampleShownLines shows its first exampleHeadLines
// and last exampleTailLines; the middle is a count. A truss about size
// needs a large example, not a large page.
const (
	exampleShownLines = 400
	exampleHeadLines  = 40
	exampleTailLines  = 20
)

type exampleLine struct{ Gutter, Text, Class string }
type exampleFile struct {
	Name  string
	Lines []exampleLine
}
type exampleSide struct {
	Title string
	Files []exampleFile
}

func numberedExample(file manualFile, marked []bool, class, sign string) exampleFile {
	example := exampleFile{Name: file.Name}
	lines := sourceLines(file.Text)
	for i, text := range lines {
		if len(lines) > exampleShownLines && i >= exampleHeadLines && i < len(lines)-exampleTailLines {
			if i == exampleHeadLines {
				example.Lines = append(example.Lines, exampleLine{Gutter: "    ", Text: fmt.Sprintf("… %d lines …", len(lines)-exampleHeadLines-exampleTailLines)})
			}
			continue
		}
		row := exampleLine{Gutter: fmt.Sprintf("%3d  ", i+1), Text: text}
		if marked != nil && marked[i] {
			row.Class = class
			row.Gutter = fmt.Sprintf("%3d %s", i+1, sign)
		}
		example.Lines = append(example.Lines, row)
	}
	return example
}

func exampleSides(e manualEntry) []exampleSide {
	var removed, added []bool
	if len(e.Before) == 1 && len(e.After) == 1 {
		removed, added = changedLines(sourceLines(e.Before[0].Text), sourceLines(e.After[0].Text))
	}
	before, after := exampleSide{Title: "Before"}, exampleSide{Title: "After"}
	for _, file := range e.Before {
		before.Files = append(before.Files, numberedExample(file, removed, "del", "-"))
	}
	for _, file := range e.After {
		after.Files = append(after.Files, numberedExample(file, added, "add", "+"))
	}
	return []exampleSide{before, after}
}

// controlLine says what checks the truss, in the registry's terms.
func controlLine(p engine.Truss) string {
	switch p.Control.Tool {
	case engine.ToolGolangciLint:
		return "golangci-lint: " + strings.Join(p.Control.Linters, ", ")
	case engine.ToolScan, engine.ToolGoAnalysis:
		return string(p.Control.Tool) + " check " + p.Control.Check
	case engine.ToolCoverage:
		return fmt.Sprintf("coverage profile, target %d%%", p.Control.Target)
	case engine.ToolReviewGate:
		return "recorded review verdicts"
	case engine.ToolCodeQL:
		return "CodeQL queries (planned)"
	default:
		return "unknown control tool " + string(p.Control.Tool)
	}
}

//go:embed pages/manual.css pages/manual.html
var manualAssets embed.FS

func manualTemplate(t *testing.T) *template.Template {
	t.Helper()
	funcs := template.FuncMap{
		"parts": proseParts, "odd": func(i int) bool { return i%2 != 0 },
		"control": controlLine, "decision": func(p engine.Truss) string { return resolution(&p) },
		"join": strings.Join, "sides": exampleSides,
	}
	layout, err := reportTemplate(funcs)
	require.NoError(t, err)
	page, err := layout.ParseFS(manualAssets, "pages/manual.*")
	require.NoError(t, err)
	return page
}

func renderManual(t *testing.T, entries []manualEntry) string {
	t.Helper()
	type family struct {
		Title   string
		Entries []manualEntry
	}
	byFamily := map[string][]manualEntry{}
	for _, entry := range entries {
		byFamily[entry.Truss.Family] = append(byFamily[entry.Truss.Family], entry)
	}
	page := struct {
		Count    int
		Families []family
	}{Count: len(entries)}
	for _, f := range manualFamilies() {
		page.Families = append(page.Families, family{f.title, byFamily[f.code]})
	}
	var b strings.Builder
	require.NoError(t, manualTemplate(t).Execute(&b, page))
	return b.String()
}

// checkManual compares the page this run generates with the checked-in
// one, or writes it when the run was asked to.
func checkManual(t *testing.T, ev acceptanceEvidence, idx acceptanceIndex) {
	t.Helper()
	entries := manualEntries(t, ev, idx)
	known := map[string]bool{}
	for _, fam := range manualFamilies() {
		known[fam.code] = true
	}
	for _, e := range entries {
		require.Truef(t, known[e.Truss.Family], "%s: family %s has no title in the manual", e.Truss.ID, e.Truss.Family)
		require.NotEmptyf(t, e.Reports, "%s: the manual has no report to show for the example", e.Truss.ID)
	}
	page := renderManual(t, entries)
	file := filepath.Join(ev.b.root, filepath.FromSlash(manualPath))
	if os.Getenv(manualEnv) == manualUpdate {
		require.NoError(t, os.WriteFile(file, []byte(page), privateFileMode))
		return
	}
	current, err := os.ReadFile(file)
	require.NoError(t, err)
	require.Equalf(t, page, string(current), "%s is not what the registry and the fixtures generate; run `just truss-manual`", manualPath)
	require.Equal(t, page, string(truss.Manual()), "the binary carries the checked-in manual")
}

func TestChangedLines(t *testing.T) {
	removed, added := changedLines([]string{"a", "b", "c", "d"}, []string{"a", "x", "c", "d", "e"})
	require.Equal(t, []bool{false, true, false, false}, removed)
	require.Equal(t, []bool{false, true, false, false, true}, added)
	removed, added = changedLines(nil, []string{"a"})
	require.Empty(t, removed)
	require.Equal(t, []bool{true}, added)
}

func TestProseSetsQuotedSpansAsCode(t *testing.T) {
	page := manualTemplate(t)
	for input, want := range map[string]string{"run `a <b>` now": "run <code>a &lt;b&gt;</code> now", "a stray ` stays": "a stray ` stays"} {
		var b strings.Builder
		require.NoError(t, page.ExecuteTemplate(&b, "prose", input))
		require.Equal(t, want, b.String())
	}
}
