package engine

import (
	"bufio"
	"fmt"
	"io"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Baseline is a frozen debt count per key: the shrink-only allowlist of a
// ratchet truss. A key is whatever the truss's control counts by: a file,
// a kind and a file, a directory, an import edge, or one lint finding's
// fingerprint. Ordinary rows use "<positive count> <key>". Keys that need
// escaping use a "quoted" prefix and a Go double-quoted string literal.
type Baseline map[string]int

// Total is the recorded debt.
func (b Baseline) Total() int {
	n := 0
	for _, c := range b {
		n += c
	}
	return n
}

// ParseBaseline reads a baseline file.
// Lint messages can exceed Scanner's default 64 KiB token limit.
func ParseBaseline(r io.Reader) (Baseline, error) {
	out := Baseline{}
	sc := bufio.NewScanner(r)
	sc.Buffer(nil, math.MaxInt)
	lineNumber := 0
	for sc.Scan() {
		lineNumber++
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		row, quoted := strings.CutPrefix(line, "quoted ")
		num, key, ok := strings.Cut(row, " ")
		n, err := strconv.Atoi(num)
		if !ok || err != nil || n <= 0 {
			return nil, fmt.Errorf("baseline: malformed line %q (want \"<positive count> <key>\")", line)
		}
		key = strings.TrimSpace(key)
		if quoted {
			if !strings.HasPrefix(key, "\"") {
				return nil, fmt.Errorf("baseline: expected a double-quoted key on line %d", lineNumber)
			}
			key, err = strconv.Unquote(key)
			if err != nil {
				return nil, fmt.Errorf("baseline: invalid quoted key on line %d: %w", lineNumber, err)
			}
		}
		if _, exists := out[key]; exists {
			return nil, fmt.Errorf("baseline: duplicate key %q on line %d", key, lineNumber)
		}
		out[key] = n
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("baseline: %w", err)
	}
	return out, nil
}

// FormatBaseline renders a baseline file with a comment header, sorted by key.
func FormatBaseline(header string, b Baseline) string {
	var sb strings.Builder
	for _, line := range strings.Split(strings.TrimSpace(header), "\n") {
		sb.WriteString("# " + line + "\n")
	}
	keys := make([]string, 0, len(b))
	for k := range b {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if k == "" || strings.TrimSpace(k) != k || strings.ContainsAny(k, "\r\n") {
			fmt.Fprintf(&sb, "quoted %d %q\n", b[k], k)
		} else {
			fmt.Fprintf(&sb, "%d %s\n", b[k], k)
		}
	}
	return sb.String()
}

// BaselineOf freezes counts into a baseline, leaving out empty keys.
func BaselineOf(counts map[string]int) Baseline {
	out := Baseline{}
	for key, n := range counts {
		if n > 0 {
			out[key] = n
		}
	}
	return out
}

// Split divides counted findings into new and existing debt. A key may hold
// at most its recorded count; anything above it, and anything at an
// unrecorded key, is new. A scoped run counts only the keys in scope, so a
// key absent from counts is not evidence that debt shrank.
func (b Baseline) Split(counts map[string]int) (grown, existing int) {
	for key, n := range counts {
		over := max(0, n-b[key])
		grown += over
		existing += n - over
	}
	return grown, existing
}

// Grown lists the keys holding more than the baseline allows, sorted, each
// with its count and allowance.
func (b Baseline) Grown(counts map[string]int) []string {
	var out []string
	for key, n := range counts {
		if n > b[key] {
			out = append(out, fmt.Sprintf("%s: %d, allowed %d", key, n, b[key]))
		}
	}
	sort.Strings(out)
	return out
}

// Stale lists the keys whose recorded count is above what a whole-module
// count found, sorted. Removing these allowances prevents future reuse.
// Only a whole-module count establishes that a row is stale.
func (b Baseline) Stale(counts map[string]int) []string {
	var out []string
	for key, allowed := range b {
		if counts[key] < allowed {
			out = append(out, fmt.Sprintf("%s: now %d, baseline says %d", key, counts[key], allowed))
		}
	}
	sort.Strings(out)
	return out
}

var digits = regexp.MustCompile(`[0-9]+`)

// Fingerprint is the baseline key of one lint finding: its file, linter
// and message. The line is left out so moving code does not make a finding
// new, and numbers in the message are blanked so a count or a position the
// linter quotes does not either.
func Fingerprint(file, linter, message string) string {
	return file + ": " + linter + ": " + digits.ReplaceAllString(strings.Join(strings.Fields(message), " "), "#")
}

// Evidence describes the baseline an audit actually read, including read failures.
func (b Baseline) Evidence(err error) *RatchetBaseline {
	if err != nil {
		return &RatchetBaseline{Error: err.Error()}
	}
	entries := len(b)
	return &RatchetBaseline{Entries: &entries}
}
