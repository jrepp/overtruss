package scan

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

const suppressionSecondFile = "b.go"

func TestSuppressionsUseCommentDirectivesAndReportTheirLines(t *testing.T) {
	src := []byte("package p\n" +
		"var quoted = `//nolint:fake #nosec`\n" +
		"var interpreted = \"//nolint:fake #nosec\"\n" +
		"func run() {}\n" +
		"//nolint:errcheck\n" +
		"func withNolint() {}\n" +
		"func inlineNolint() {} //nolint:staticcheck\n" +
		"// #nosec G204 -- line directive\n" +
		"func lineNoSec() {}\n" +
		"/* #nosec G101 */\n" +
		"func blockNoSec() {}\n" +
		"/*\n#nosec G115 -- multiline directive\n*/\n" +
		"func multilineNoSec() {}\n" +
		"/*\n#nosec G404\n#nosec G401\n*/\n" +
		"func multipleNoSec() {}\n" +
		"// prose mentions #nosec but does not start with it\n" +
		"// prose mentions //nolint but is not a directive\n")
	facts, err := analyze("suppressions.go", src)
	require.NoError(t, err)
	require.Equal(t, []int{5, 7}, facts.Lines[countNolint])
	require.Equal(t, []int{8, 10, 13, 17, 18}, facts.Lines[countNosec])
}

func TestSuppressionsRecognizePinnedGosecDisableDirective(t *testing.T) {
	src := []byte("package p\n" +
		"func f() {} //gosec:disable G204 -- controlled command\n" +
		"func g() {} //gosec:disable-extra\n" +
		"func h() {} // gosec:disable G204\n")
	facts, err := analyze("gosec.go", src)
	require.NoError(t, err)
	require.Equal(t, []int{2}, facts.Lines[countNosec])
}

func TestSuppressionInventoryUsesRulesAndStableSourceAnchors(t *testing.T) {
	read := func(src string) FileFacts {
		t.Helper()
		facts, err := analyze("pkg/waive.go", []byte(src))
		require.NoError(t, err)
		return facts
	}
	key := func(fact SuppressionFact) string { return suppressionInventoryKey("pkg/waive.go", fact) }

	original := read("package p\nfunc Run() {\n\twork() //nolint:zeta,alpha\n}\n")
	inserted := read("package p\n\n// a harmless line insertion\nfunc Run() {\n\twork() //nolint:zeta,alpha\n}\n")
	require.Len(t, original.Suppressions, 1)
	require.Len(t, inserted.Suppressions, 1)
	require.Equal(t, key(original.Suppressions[0]), key(inserted.Suppressions[0]))
	require.NotEqual(t, original.Suppressions[0].Line, inserted.Suppressions[0].Line)
	require.Contains(t, key(original.Suppressions[0]), ":alpha,zeta:")

	replacedSite := read("package p\nfunc Run() {\n\tother() //nolint:zeta,alpha\n}\n")
	require.NotEqual(t, key(original.Suppressions[0]), key(replacedSite.Suppressions[0]),
		"replacing a suppressed call in the same file and declaration creates a new inventory entry")

	replacedRules := read("package p\nfunc Run() {\n\twork() //nolint:staticcheck\n}\n")
	require.NotEqual(t, key(original.Suppressions[0]), key(replacedRules.Suppressions[0]),
		"changing the waived rules creates a new inventory entry")

	tree := &Tree{Files: map[string]FileFacts{"pkg/waive.go": original}}
	counts, err := tree.Count(checkSuppressions, nil)
	require.NoError(t, err)
	require.Equal(t, map[string]int{key(original.Suppressions[0]): 1}, counts)
}

func TestSuppressionSourceFileDecodesReservedPathCharacters(t *testing.T) {
	facts, err := analyze("pkg/#part:one file.go", []byte("package p\nfunc Run() {} //nolint:errcheck\n"))
	require.NoError(t, err)
	require.Len(t, facts.Suppressions, 1)
	key := suppressionInventoryKey("pkg/#part:one file.go", facts.Suppressions[0])
	file, ok := SuppressionSourceFile(key)
	require.True(t, ok)
	require.Equal(t, "pkg/#part:one file.go", file)
	require.NotContains(t, key, "#part")

	_, ok = SuppressionSourceFile("nolint:pkg/a.go")
	require.False(t, ok, "the old file-only key has no v3 source anchor")
}

func TestSuppressionAnchorsBindToCurrentPathAcrossCacheReuse(t *testing.T) {
	root := t.TempDir()
	cache := filepath.Join(root, ".cache", "scan.json")
	for name, contents := range map[string]string{
		goModFile:             "module example.test/suppressions\n\ngo 1.24\n",
		"a.go":                "package p\nfunc Run() {} //nolint:errcheck\n",
		suppressionSecondFile: "package p\nfunc Run() {} //nolint:errcheck\n",
	} {
		require.NoError(t, os.WriteFile(filepath.Join(root, name), []byte(contents), 0o600))
	}

	first, err := Scan(root, cache)
	require.NoError(t, err)
	firstCounts, err := first.Count(checkSuppressions, nil)
	require.NoError(t, err)
	require.Len(t, firstCounts, 2)
	for key := range firstCounts {
		file, ok := SuppressionSourceFile(key)
		require.True(t, ok)
		require.Contains(t, []string{"a.go", suppressionSecondFile}, file)
	}

	require.NoError(t, os.Rename(filepath.Join(root, "a.go"), filepath.Join(root, "renamed.go")))
	second, err := Scan(root, cache)
	require.NoError(t, err)
	require.Positive(t, second.Reused, "identical source is served from the content cache")
	secondCounts, err := second.Count(checkSuppressions, nil)
	require.NoError(t, err)
	require.Len(t, secondCounts, 2)
	var files []string
	for key := range secondCounts {
		file, ok := SuppressionSourceFile(key)
		require.True(t, ok)
		files = append(files, file)
	}
	require.ElementsMatch(t, []string{suppressionSecondFile, "renamed.go"}, files)
}
