package main

import (
	"fmt"
	"path"
	"strings"

	"github.com/jrepp/overtruss/go/scan"
)

// Coverage is measured per package. A file selects its own package, while
// a directory selects the represented packages in that subtree.
func coverageFindingsScope(under []resolvedPath, measured tally) ([]string, int, error) {
	if len(under) == 0 {
		return scan.FindingTexts(measured.lines), len(measured.coveragePackages), nil
	}
	selected := make(map[string]bool)
	for _, operand := range under {
		dir := operand.Path
		if !operand.IsDir {
			dir = path.Dir(operand.Path)
		}
		found := false
		for pkg := range measured.coverageDirs {
			if pkg == dir || (operand.IsDir && (dir == "." || strings.HasPrefix(pkg, dir+"/"))) {
				selected[pkg] = true
				found = true
			}
		}
		if !found {
			return nil, 0, fmt.Errorf("coverage profile contains no package data for %q", operand.Path)
		}
	}

	var lines []string
	for _, finding := range measured.lines {
		if selected[finding.Path] {
			lines = append(lines, finding.Text)
		}
	}
	return lines, len(selected), nil
}
