package engine

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestParseBaselineRejectsDuplicateNormalizedKeys(t *testing.T) {
	_, err := ParseBaseline(strings.NewReader("# frozen\n2 path with spaces/file.go\n3   path with spaces/file.go  \n"))
	require.ErrorContains(t, err, `duplicate key "path with spaces/file.go"`)
	require.ErrorContains(t, err, "line 3")
}

func TestParseBaselineKeepsDistinctKeysWithSpaces(t *testing.T) {
	got, err := ParseBaseline(strings.NewReader("2 path with spaces/file.go\n1 another key with spaces\n"))
	require.NoError(t, err)
	require.Equal(t, Baseline{
		"path with spaces/file.go": 2,
		"another key with spaces":  1,
	}, got)
}

func TestBaselineRoundTripPreservesExceptionalKeys(t *testing.T) {
	want := Baseline{
		"pkg": 1, " pkg": 2, "pkg ": 3, "\tpkg\r": 4,
		"pkg\n9 unrelated": 5, `"literal quotes"`: 6, "quoted 7": 7,
		"long: " + strings.Repeat("x", 70_000): 8,
	}
	got, err := ParseBaseline(strings.NewReader(FormatBaseline("h", want)))
	require.NoError(t, err)
	require.Equal(t, want, got)
}

func TestParseBaselineValidatesQuotedRows(t *testing.T) {
	for _, row := range []string{`quoted 1 unfinished`, `quoted 1 'a'`, `quoted 1 "two" "strings"`, `quoted 0 "pkg "`} {
		_, err := ParseBaseline(strings.NewReader(row))
		require.Error(t, err, row)
	}
	_, err := ParseBaseline(strings.NewReader("1 pkg\nquoted 2 \"pkg\""))
	require.ErrorContains(t, err, `duplicate key "pkg" on line 2`)
}
