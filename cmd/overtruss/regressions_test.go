package main

import (
	"os"
	"path"
	"path/filepath"
	"sort"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/jrepp/overtruss/internal/limits"
)

// regression uses the same input format and worker as the canonical case.
func (c acceptanceCase) regression(r regressionCase) acceptanceCase {
	dir := path.Join(string(c.Truss), "regressions", r.Name)
	bad, good := "bad", "good"
	switch c.Kind {
	case caseCoverage:
		bad, good = "bad.out", "good.out"
	case caseReview:
		bad, good = "bad.json", "good.json"
	}
	return acceptanceCase{Truss: c.Truss, Kind: c.Kind, Negative: path.Join(dir, bad), Positive: path.Join(dir, good), expected: r.Count, limits: r.Limits}
}

func (idx acceptanceIndex) measuredCases() []acceptanceCase {
	out := append([]acceptanceCase(nil), idx.Cases...)
	for _, c := range idx.Cases {
		for _, r := range c.Regressions {
			out = append(out, c.regression(r))
		}
	}
	return out
}

func (c acceptanceCase) checkCount(t *testing.T, n int) {
	t.Helper()
	if c.expected > 0 {
		require.Equalf(t, c.expected, n, "%s negative measurement in %s", c.Truss, c.Negative)
	}
}

// validateRegressions binds every named record to a fixture pair and rejects
// unregistered fixture directories so a newly contributed case cannot be skipped.
func validateRegressions(t *testing.T, fixtures string, c acceptanceCase) {
	t.Helper()
	dir := filepath.Join(repoRoot, fixtures, string(c.Truss), "regressions")
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) && len(c.Regressions) == 0 {
		return
	}
	require.NoError(t, err)
	var names, dirs []string
	for _, entry := range entries {
		require.True(t, entry.IsDir(), entry.Name())
		dirs = append(dirs, entry.Name())
	}
	for _, r := range c.Regressions {
		require.Regexp(t, "^[a-z][a-z0-9-]*$", r.Name)
		require.Positive(t, r.Count, r.Name)
		require.NoError(t, r.Limits.Validate(), r.Name)
		if c.Kind != caseScan {
			require.Equal(t, limits.Config{}, r.Limits, "%s: fixture limits require a scan case", r.Name)
		}
		if c.Kind == caseReview {
			require.Equal(t, 1, r.Count, "review records measure one hold")
		}
		names = append(names, r.Name)
		pair := c.regression(r)
		for _, rel := range []string{pair.Negative, pair.Positive} {
			file := filepath.Join(repoRoot, fixtures, rel)
			if c.Kind == caseReview || c.Kind == caseCoverage {
				require.FileExists(t, file)
			} else {
				require.DirExists(t, file)
			}
		}
	}
	sort.Strings(names)
	require.Equal(t, dirs, names, "registered regression names must match fixture directories for %s", c.Truss)
}
