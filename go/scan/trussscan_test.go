package scan

import (
	"context"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/jrepp/overtruss/internal/limits"
	"github.com/jrepp/overtruss/internal/testgit"
)

func parse(t *testing.T, src string) *ast.File {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), "scratch.go", src, parser.SkipObjectResolution)
	require.NoError(t, err)
	return f
}

func TestTerminationCallsWithParenthesesAndDotImports(t *testing.T) {
	f := parse(t, `package worker
import (. "log"; stdos "os")
func Fatality() {}
func fatal() {}
func work() {
	Fatality()
	(Fatal)("fatal")
	((Fatalf))("%s", "formatted")
	(Fatalln)("line")
	(stdos.Exit)(1)
	(fatal)()
	(panic)("broken invariant")
}`)
	fatal, logFatal, osExit := Exits(f)
	require.Equal(t, []int{1, 3, 1}, []int{fatal, logFatal, osExit})
	require.Len(t, panicSites(f), 1)
}

func TestOnlyExecutableMainMayExit(t *testing.T) {
	for _, tc := range []struct {
		pkg  string
		want int
	}{{"main", 0}, {"library", 1}} {
		t.Run(tc.pkg, func(t *testing.T) {
			f := parse(t, "package "+tc.pkg+"\nimport \"os\"\nfunc main() { os.Exit(1) }")
			_, _, exits := Exits(f)
			require.Equal(t, tc.want, exits)
		})
	}
}

// The counters see the shapes they exist to ban and spare the allowed ones.
func TestCountersRecognizeBannedShapes(t *testing.T) {
	f := parse(t, `package main
import ("log"; stdos "os")
func main() { fatal("ok in main"); log.Fatal("ok in main"); stdos.Exit(1); go func() {}() }
func helper() { fatal("a"); fatal("b"); log.Fatalf("x"); log.Fatal("y"); stdos.Exit(2); go work(); go func() { go inner() }() }
type T struct{}
func (T) main() { fatal("a method named main is not func main"); panic("counted") }
func other(os exiter) { panicky(); os.Exit(3) }
`)
	fatal, logFatal, osExit := Exits(f)
	require.Equal(t, []int{3, 2, 1}, []int{fatal, logFatal, osExit},
		"an aliased os import is still os; a parameter named os is not the package")
	require.Equal(t, 4, GoStatements(f))
	require.Len(t, panicSites(f), 1, "panicky is an ordinary call")

	dot := parse(t, "package p\nimport . \"os\"\nfunc f() { Exit(1) }\n")
	_, _, osExit = Exits(dot)
	require.Equal(t, 1, osExit, "a dot import calls os.Exit by its bare name")
}

func TestStoreAssertionsRecognizeBannedShapes(t *testing.T) {
	f := parse(t, `package p
func f() {
	_, _ = h.store.(*agfworkspace.FederationStore)
	_, _ = tm.kv.(*taskWatchKV)
	_, _ = backend.(enrollmentStore)
	_, _ = runtime.Backend.(hubNamedSessions)
	_, _ = store.(interface{ Revoke() error })
	switch store.(type) {
	}
	_, _ = any(h.store).(revoker)
	_, _ = interface{}(store).(revoker)
	_, _ = err.(*os.PathError)
	_, _ = v.(string)
}`)
	require.Equal(t, 8, StoreAssertions(f))
}

func TestModulePathUsesGoModSyntax(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.test/m // root module\n\ngo 1.27.0\n"), 0o600))
	require.Equal(t, "example.test/m", ModulePath(root))

	require.NoError(t, os.WriteFile(filepath.Join(root, "go.mod"), []byte("module\n"), 0o600))
	require.Empty(t, ModulePath(root), "malformed module files do not produce a guessed import path")
}

// tree writes a small module and returns its root.
func tree(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for rel, src := range map[string]string{
		goModFile:                     "module example.test/m\n\ngo 1.24\n",
		testAppMainGo:                 "package main\nimport \"example.test/m/internal/a\"\nfunc main() { a.A() }\nfunc run() { go a.A() }\n",
		testAppHubGo:                  "package main\n//line generated.go:800\nfunc hub() { go work(); panic(\"x\") }\n",
		"internal/a/a.go":             "package a\nimport (\"fmt\"; \"example.test/m/internal/b\")\nfunc A() { fmt.Println(b.B()) }\n",
		"internal/a/a_test.go":        "package a\nimport \"example.test/m/internal/c\"\nvar _ = c.C\nfunc helper() { panic(\"in a test\") }\n",
		"internal/b/b.go":             "package b\nfunc B() int { return 1 } //nolint:unused\n",
		"internal/c/c.go":             "package c\nfunc C() {}\n",
		"internal/a/testdata/skip.go": "package broken {{{\n",
		"vendor/v/v.go":               "package v\nfunc V() { panic(\"vendored\") }\n",
		"plugin/go.mod":               "module example.test/plugin\n",
		"plugin/p.go":                 "package plugin\nimport \"example.test/m/internal/b\"\nvar _ = b.B\nfunc P() { panic(\"nested module\") }\n",
	} {
		require.NoError(t, os.MkdirAll(filepath.Dir(filepath.Join(root, rel)), 0o750))
		require.NoError(t, os.WriteFile(filepath.Join(root, rel), []byte(src), 0o600))
	}
	return root
}

func count(t *testing.T, tr *Tree, check string, include ...string) map[string]int {
	t.Helper()
	got, err := tr.Count(check, include)
	require.NoError(t, err)
	return got
}

// TestScanSkipsUntrackedFiles pins the git-backed file list: a stray
// untracked file cannot fail a local scan that CI, which checks out only
// tracked files, never sees; staging the file makes it count.
func TestScanSkipsUntrackedFiles(t *testing.T) {
	testgit.RequireGit(t)
	root := tree(t)
	run := func(args ...string) {
		t.Helper()
		testgit.Run(t, os.Environ(), root, args...)
	}
	run("init", "-q", ".")
	run("add", "-A")
	run("commit", "-q", "-m", "baseline")

	require.NoError(t, os.WriteFile(filepath.Join(root, "stray.go"), []byte("package main\nfunc stray() { panic(\"untracked\") }\n"), 0o600))
	tr, err := Scan(root, "")
	require.NoError(t, err)
	require.NotContains(t, tr.Files, "stray.go", "an untracked file is not scanned: CI never sees it")
	require.Contains(t, tr.Files, testAppMainGo)
	require.Equal(t, []string{"plugin"}, tr.Nested, "tracked nested modules are still recorded")

	run("add", "stray.go")
	tr, err = Scan(root, "")
	require.NoError(t, err)
	require.Contains(t, tr.Files, "stray.go", "a staged file counts: git add declares it")
}

func TestScanContextReturnsCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := ScanContext(ctx, ".", "")
	require.ErrorIs(t, err, context.Canceled)
}

func TestScanChecks(t *testing.T) {
	tr, err := Scan(tree(t), "")
	require.NoError(t, err)
	require.Equal(t, "example.test/m", tr.Module)
	require.Equal(t, []string{"plugin"}, tr.Nested)
	require.NotContains(t, tr.Files, "vendor/v/v.go")
	require.NotContains(t, tr.Files, "internal/a/testdata/skip.go", "fixtures are not source, and need not parse")

	require.Equal(t, map[string]int{testAppHubGo: 1, "plugin/p.go": 1}, count(t, tr, "panics"),
		"test files are not counted; a nested module's files are")
	require.Equal(t, map[string]int{testAppMainGo: 1, testAppHubGo: 1}, count(t, tr, checkGoStatements))
	require.Equal(t, map[string]int{testAppHubGo: 1}, count(t, tr, checkGoStatements, testAppDir+"/hub*.go"))
	require.Equal(t, map[string]int{testAppMainGo: 1, testAppHubGo: 1}, count(t, tr, checkGoStatements, "cmd/"))
	suppressions := count(t, tr, checkSuppressions)
	require.Len(t, suppressions, 1)
	for key := range suppressions {
		require.Contains(t, key, "suppression-v3:nolint:unused:internal%2Fb%2Fb.go#func:B:")
	}
	require.Empty(t, count(t, tr, "package-files"))

	require.Equal(t, map[string]int{"cmd/app -> internal/a": 1, "internal/a -> internal/b": 1}, count(t, tr, "import-edges"),
		"a test's imports and another module's imports are not the module's structure")

	sites, err := tr.Findings("panics", nil)
	require.NoError(t, err)
	require.Equal(t, []string{testAppHubGo + ":3 panic", "plugin/p.go:4 panic"}, FindingTexts(sites), "a site is a file and a line")
	sites, err = tr.Findings("suppressions", nil)
	require.NoError(t, err)
	require.Equal(t, []string{"internal/b/b.go:2 nolint directive"}, FindingTexts(sites))
	sites, err = tr.Findings("import-edges", nil)
	require.NoError(t, err)
	require.Equal(t, []string{"cmd/app -> internal/a (1)", "internal/a -> internal/b (1)"}, FindingTexts(sites), "an edge has no line")

	_, err = tr.Count("no-such-check", nil)
	require.ErrorContains(t, err, "unknown check")
	_, err = tr.Count("panics", []string{"[bad"})
	require.ErrorContains(t, err, "include pattern")
}

// Importers is one step of the reverse import graph, tests included: the
// packages a change can break without touching them.
func TestImporters(t *testing.T) {
	tr, err := Scan(tree(t), "")
	require.NoError(t, err)
	require.Equal(t, []string{testInternalA}, tr.Importers([]string{"internal/b"}))
	require.Equal(t, []string{testInternalA}, tr.Importers([]string{"internal/c"}), "a test file's import counts")
	require.Equal(t, []string{testAppDir}, tr.Importers([]string{"internal/a"}), "one step, not the closure")
	require.Empty(t, tr.Importers([]string{testAppDir}))
	require.Equal(t, []string{testAppDir, testInternalA, "internal/b", "internal/c"}, tr.PackageDirs())
}

// A package's size is the files a reader sees: per-platform variants of one
// file share a stem and count once, and a file that needs a test build tag
// is a test helper, not a file of the package.
func TestPackageFilesCountsVariantsAndTaggedOnce(t *testing.T) {
	fill := func(files map[string]FileFacts, dir string, n int) {
		for i := range n {
			files[fmt.Sprintf("%s/u%02d.go", dir, i)] = FileFacts{Package: "p"}
		}
	}
	for _, tc := range []struct {
		name string
		add  func(files map[string]FileFacts)
		want map[string]int
	}{
		{
			name: "per-platform variants count once",
			add: func(files map[string]FileFacts) {
				fill(files, "big", 20)
				for _, rel := range []string{
					"big/hub.go", "big/hub_unix.go", "big/hub_windows.go", "big/hub_other.go",
					"big/hub_darwin.go", "big/hub_linux.go", "big/hub_test.go",
				} {
					files[rel] = FileFacts{Package: "p"}
				}
			},
			want: map[string]int{"big": 21},
		},
		{
			name: "files behind a test build tag do not count",
			add: func(files map[string]FileFacts) {
				fill(files, "big", 20)
				files["big/seam.go"] = FileFacts{Package: "p", TestTagged: true}
				files["big/cert.go"] = FileFacts{Package: "p", TestTagged: true}
				files["big/keeper.go"] = FileFacts{Package: "p"}
			},
			want: map[string]int{"big": 21},
		},
		{
			name: "a directory under the limit is not reported, merged stems or not",
			add: func(files map[string]FileFacts) {
				fill(files, "calm", 5)
				files["calm/pair.go"] = FileFacts{Package: "p"}
				files["calm/pair_windows.go"] = FileFacts{Package: "p"}
			},
			want: map[string]int{},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string]FileFacts{}
			tc.add(files)
			require.Equal(t, tc.want, packageFiles(&Tree{Files: files}, nil, limits.Config{}))
		})
	}
}

// fileStem strips one trailing platform suffix, and only one: a file named
// for a platform with no underscore before it is itself.
func TestFileStem(t *testing.T) {
	for _, tc := range []struct{ name, want string }{
		{"hub_up_unix.go", "hub_up"},
		{"hub_up_windows.go", "hub_up"},
		{"service_install_other.go", "service_install"},
		{"service_install_linux.go", "service_install"},
		{testMainGo, "main"},
		{"windows.go", "windows"},
		{"tool_unix_unix.go", "tool_unix"},
		{"hub_windows_amd64.go", "hub_windows_amd64"},
	} {
		require.Equal(t, tc.want, fileStem(tc.name), tc.name)
	}
}

// A build tag matters when the file needs it: a file behind
// migration_test is a test helper, its negated partner is production
// code, and a constraint naming platforms says where a file builds, never
// whether it counts.
func TestScanMarksTestTaggedFiles(t *testing.T) {
	root := t.TempDir()
	for rel, src := range map[string]string{
		"go.mod":      "module example.test/m\n\ngo 1.24\n",
		"p/seam.go":   "//go:build migration_test\n\npackage p\nfunc S() {}\n",
		"p/cert.go":   "//go:build certificate_test\n\npackage p\nfunc C() {}\n",
		"p/pair.go":   "//go:build (darwin || linux) && migration_test\n\npackage p\nfunc Q() {}\n",
		"p/keeper.go": "//go:build !migration_test\n\npackage p\nfunc K() {}\n",
		"p/unix.go":   "//go:build unix\n\npackage p\nfunc U() {}\n",
		"p/rest.go":   "//go:build !darwin && !linux\n\npackage p\nfunc R() {}\n",
		"p/plain.go":  "package p\nfunc P() {}\n",
	} {
		require.NoError(t, os.MkdirAll(filepath.Dir(filepath.Join(root, rel)), 0o750))
		require.NoError(t, os.WriteFile(filepath.Join(root, rel), []byte(src), 0o600))
	}
	tr, err := Scan(root, "")
	require.NoError(t, err)

	require.False(t, tr.Files["p/plain.go"].TestTagged)
	require.False(t, tr.Files["p/unix.go"].TestTagged, "a platform constraint says where a file builds, not that it is a test")
	require.False(t, tr.Files["p/rest.go"].TestTagged)
	require.False(t, tr.Files["p/keeper.go"].TestTagged, "the file a tag excludes is production code; the file the tag needs is the test")
	require.True(t, tr.Files["p/seam.go"].TestTagged)
	require.True(t, tr.Files["p/cert.go"].TestTagged)
	require.True(t, tr.Files["p/pair.go"].TestTagged, "a tag required under any platform makes the file a test helper")
}

// A file whose content is unchanged is answered from the cache; an edited
// one is parsed again, and the answers are the same either way.
func TestScanReusesFactsByContent(t *testing.T) {
	root := tree(t)
	cache := filepath.Join(t.TempDir(), "nested", "scan.json")

	first, err := Scan(root, cache)
	require.NoError(t, err)
	require.Zero(t, first.Reused)
	require.Equal(t, len(first.Files), first.Parsed)

	second, err := Scan(root, cache)
	require.NoError(t, err)
	require.Zero(t, second.Parsed)
	require.Equal(t, first.Files, second.Files)

	require.NoError(t, os.WriteFile(filepath.Join(root, "internal", "c", "c.go"), []byte("package c\nfunc C() { panic(\"new\") }\n"), 0o600))
	third, err := Scan(root, cache)
	require.NoError(t, err)
	require.Equal(t, 1, third.Parsed, "only the edited file is parsed")
	require.Equal(t, 1, count(t, third, "panics")["internal/c/c.go"])

	require.NoError(t, os.WriteFile(cache, []byte("not json"), 0o600))
	fourth, err := Scan(root, cache)
	require.NoError(t, err, "a damaged cache is ignored, never trusted")
	require.Equal(t, third.Files, fourth.Files)
}

// A file that does not parse fails the scan: a count over part of the tree
// is not a count.
func TestScanFailsOnUnparsableSource(t *testing.T) {
	root := tree(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, "internal", "c", "broken.go"), []byte("package c\nfunc {\n"), 0o600))
	_, err := Scan(root, "")
	require.ErrorContains(t, err, "internal/c/broken.go")
}

// A test is a table written out by hand when it calls one function three
// times or more with nothing but literals.
func TestRepeatedCases(t *testing.T) {
	f := parse(t, `package p
import ("strings"; "testing"; "github.com/stretchr/testify/require"; "example.test/m/shape")
func TestByHand(t *testing.T) {
	require.Equal(t, 1, parse("a"))
	require.Equal(t, 2, parse("bb"))
	if parse("ccc") != 3 { t.Fatal("ccc") }
}
func TestImported(t *testing.T) {
	_ = shape.Area(1, 2); _ = shape.Area(2, 3); _ = shape.Area(3, 4)
}
func TestTable(t *testing.T) {
	for _, tc := range []string{"a", "bb", "ccc"} { _ = parse(tc) }
	t.Run("x", func(t *testing.T) { _ = parse("a"); _ = parse("b"); _ = parse("c") })
}
func TestTwice(t *testing.T) { _ = parse("a"); _ = parse("b") }
func TestHelpers(t *testing.T) {
	_ = strings.Repeat("a", 2); _ = strings.Repeat("b", 2); _ = strings.Repeat("c", 2)
	require.True(t, true); require.True(t, true); require.True(t, true)
	x := 1
	_ = parse2(x); _ = parse2(x); _ = parse2(x)
	step := func(n int) int { return n }
	_ = step(1); _ = step(2); _ = step(3)
	var sb builder
	sb.WriteString("a"); sb.WriteString("b"); sb.WriteString("c")
}
func helperNotATest() { _ = parse("a"); _ = parse("b"); _ = parse("c") }
`)
	var qualifying int
	for _, fact := range repeatedCaseCounts(f, nil) {
		if fact.Calls >= RepeatedCaseLimit {
			qualifying++
		}
	}
	require.Equal(t, 2, qualifying, "TestByHand and TestImported")
}
