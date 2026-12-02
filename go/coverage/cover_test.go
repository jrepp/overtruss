package coverage

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

const profile = `mode: set
example.test/m/a/a.go:3.1,5.2 4 1
example.test/m/a/a.go:7.1,9.2 6 0
example.test/m/a/b.go:1.1,2.2 10 3
example.test/m/b/b.go:1.1,2.2 3 0
example.test/m/c/c.go:1.1,2.2 5 1

example.test/m/a/a.go:7.1,9.2 6 0
example.test/m/b/b.go:1.1,2.2 3 2
`

func TestParseCountsEachBlockOnce(t *testing.T) {
	stats, err := Parse(strings.NewReader(profile))
	require.NoError(t, err)
	require.Equal(t, map[string]Stat{
		"example.test/m/a": {Covered: 14, Total: 20},
		"example.test/m/b": {Covered: 3, Total: 3},
		"example.test/m/c": {Covered: 5, Total: 5},
	}, stats, "a block listed twice counts once, and is covered if either listing hit it")
}

func TestShortfalls(t *testing.T) {
	stats := map[string]Stat{
		"a": {Covered: 14, Total: 20},
		"b": {Covered: 799, Total: 1000},
		"c": {Covered: 4, Total: 5},
		"d": {},
		"e": {Covered: 0, Total: 9},
	}
	cases := []struct {
		name   string
		target int
		want   map[string]int
	}{
		{"a package below the target is short by the difference", 80, map[string]int{"a": 10, "b": 1, "e": 80}},
		{"a percentage is rounded down, never up", 79, map[string]int{"a": 9, "e": 79}},
		{"no target, no shortfall", 0, map[string]int{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, Shortfalls(stats, tc.target))
		})
	}
}

func TestParseRejectsWhatIsNotAProfile(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"no mode line", "a/a.go:1.1,2.2 3 1\n", "mode header"},
		{"block before mode", "a/a.go:1.1,2.2 3 1\nmode: set\n", "block appears before the mode header"},
		{"unrecognized mode name", "mode: bogus\na/a.go:1.1,2.2 3 1\n", "unsupported mode"},
		{"malformed mode header", "mode:set\na/a.go:1.1,2.2 3 1\n", "malformed mode header"},
		{"extra mode whitespace", "mode:  set\na/a.go:1.1,2.2 3 1\n", "unsupported mode"},
		{"duplicate mode header", "mode: set\nmode: atomic\na/a.go:1.1,2.2 3 1\n", "duplicate mode header"},
		{"wrong shape", "mode: set\nnot a block\n", "doesn't match expected format"},
		{"bad statement count", "mode: set\na/a.go:1.1,2.2 x 1\n", "NumStmt"},
		{"negative statement count", "mode: set\na/a.go:1.1,2.2 -3 1\n", "negative values are not allowed for NumStmt"},
		{"bad hit count", "mode: set\na/a.go:1.1,2.2 3 y\n", "Count"},
		{"negative hit count", "mode: count\na/a.go:1.1,2.2 3 -1\n", "negative values are not allowed for Count"},
		{"conflicting duplicate statements", "mode: count\na/a.go:1.1,2.2 3 0\na/a.go:1.1,2.2 4 1\n", "inconsistent NumStmt"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse(strings.NewReader(tc.in))
			require.ErrorContains(t, err, tc.want)
		})
	}
}

func TestParseAcceptsGoCoverageModesAndMergedBlocks(t *testing.T) {
	for _, mode := range []string{"set", "count", "atomic"} {
		t.Run(mode, func(t *testing.T) {
			input := "mode: " + mode + "\na/a.go:1.1,2.2 3 0\na/a.go:1.1,2.2 3 1\n"
			stats, err := Parse(strings.NewReader(input))
			require.NoError(t, err)
			require.Equal(t, map[string]Stat{"a": {Covered: 3, Total: 3}}, stats)
		})
	}
}

func TestParseHandlesCoveragePathsWithSpacesAndDriveColons(t *testing.T) {
	input := `mode: atomic
/tmp/work tree/pkg/a.go:1.1,2.2 2 1
C:/work tree/pkg/b.go:1.1,2.2 3 0
`
	stats, err := Parse(strings.NewReader(input))
	require.NoError(t, err)
	require.Equal(t, map[string]Stat{
		"/tmp/work tree/pkg": {Covered: 2, Total: 2},
		"C:/work tree/pkg":   {Covered: 0, Total: 3},
	}, stats)
}

func TestParseMergesEquivalentBlockCoordinates(t *testing.T) {
	input := "mode: count\na/a.go:01.1,2.2 3 0\na/a.go:1.1,2.2 3 1\n"
	stats, err := Parse(strings.NewReader(input))
	require.NoError(t, err)
	require.Equal(t, map[string]Stat{"a": {Covered: 3, Total: 3}}, stats)
}
