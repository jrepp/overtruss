// Package coverage reads a Go coverage profile and says how far each
// package is below a coverage target.
//
// It reads what `go test -coverprofile` wrote; it runs no tests. The
// package is pure: callers open the profile and decide what a shortfall
// means.
package coverage

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"

	"golang.org/x/tools/cover"
)

const (
	fullCoverage   = 100
	maxProfileLine = 4 << 20
)

// Stat is one package's statement coverage.
type Stat struct {
	Covered int
	Total   int
}

// Percent is the share of statements covered, rounded down so a package
// is never credited with a point it has not reached. An empty package is
// fully covered.
func (s Stat) Percent() int {
	if s.Total == 0 {
		return fullCoverage
	}
	return s.Covered * fullCoverage / s.Total
}

// Parse reads a coverage profile and returns statement coverage by package
// import path. A block listed more than once, as `-coverpkg` and merged
// profiles do, counts once and is covered if any listing covered it.
func Parse(r io.Reader) (map[string]Stat, error) {
	var normalized strings.Builder
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, bufio.MaxScanTokenSize), maxProfileLine)
	sawMode := false
	for line := 1; sc.Scan(); line++ {
		text := strings.TrimSpace(sc.Text())
		if text == "" {
			continue
		}
		if strings.HasPrefix(text, "mode:") {
			if sawMode {
				return nil, fmt.Errorf("coverage profile line %d: duplicate mode header", line)
			}
			if !strings.HasPrefix(text, "mode: ") {
				return nil, fmt.Errorf("coverage profile line %d: malformed mode header %q", line, text)
			}
			mode := strings.TrimPrefix(text, "mode: ")
			switch mode {
			case "set", "count", "atomic":
			default:
				return nil, fmt.Errorf("coverage profile line %d: unsupported mode %q; want set, count, or atomic", line, mode)
			}
			sawMode = true
			normalized.WriteString("mode: " + mode + "\n")
			continue
		}
		if !sawMode {
			return nil, fmt.Errorf("coverage profile line %d: block appears before the mode header", line)
		}
		normalized.WriteString(text)
		normalized.WriteByte('\n')
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("coverage profile: %w", err)
	}
	if !sawMode {
		return nil, errors.New("coverage profile: no `mode:` line; is this the file `go test -coverprofile` wrote?")
	}
	profiles, err := cover.ParseProfilesFromReader(strings.NewReader(normalized.String()))
	if err != nil {
		return nil, fmt.Errorf("coverage profile: %w", err)
	}
	stats := map[string]Stat{}
	for _, profile := range profiles {
		pkg := packageOf(profile.FileName)
		s := stats[pkg]
		for _, block := range profile.Blocks {
			s.Total += block.NumStmt
			if block.Count > 0 {
				s.Covered += block.NumStmt
			}
		}
		stats[pkg] = s
	}
	return stats, nil
}

func packageOf(fileName string) string {
	pkg := path.Dir(fileName)
	if pkg == "." {
		return ""
	}
	return pkg
}

// Shortfalls returns, for every package below the target, how many
// percentage points it is short. A package at or above the target, or
// with no statements, is not listed.
func Shortfalls(stats map[string]Stat, target int) map[string]int {
	out := map[string]int{}
	for pkg, s := range stats {
		if short := target - s.Percent(); s.Total > 0 && short > 0 {
			out[pkg] = short
		}
	}
	return out
}
