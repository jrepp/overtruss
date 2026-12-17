package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/jrepp/overtruss/internal/engine"
)

// webAcceptanceCLI returns the binary `just web-acceptance` builds with cargo
// before running this test, honoring CARGO_TARGET_DIR when set.
func webAcceptanceCLI() string {
	target := os.Getenv("CARGO_TARGET_DIR")
	if target == "" {
		target = filepath.Join(repoRoot, "target")
	} else if !filepath.IsAbs(target) {
		target = filepath.Join(repoRoot, target)
	}
	return filepath.Join(target, "debug", "overtruss-web")
}

// TestWebAcceptance replays the web acceptance index through the released
// overtruss-web executable the way TestJVMAcceptance replays the JVM
// indexes: the negative root reports exactly its recorded findings, the
// positive one reports nothing, and the index covers every truss `list`
// prints.
func TestWebAcceptance(t *testing.T) {
	if os.Getenv("OVERTRUSS_WEB_ACCEPTANCE") != "1" {
		t.Skip("run just web-acceptance")
	}
	filter := os.Getenv("OVERTRUSS_REGRESSION_CODE")
	cli := webAcceptanceCLI()
	output, err := exec.Command(cli, "list").Output()
	require.NoError(t, err)
	var listed []string
	for _, line := range strings.Split(strings.TrimSpace(string(output)), "\n") {
		if fields := strings.Fields(line); len(fields) > 0 {
			listed = append(listed, fields[0])
		}
	}
	var indexed []string
	index := readAcceptanceIndex(t, filepath.Join("rust", "web", "acceptance.yml"), "css")
	for _, c := range index.Cases {
		code := string(c.Truss)
		require.True(t, strings.HasPrefix(code, "css.") || strings.HasPrefix(code, "html."))
		require.NotContains(t, indexed, code)
		indexed = append(indexed, code)
		require.Contains(t, []string{"ratchet", "structural"}, c.Kind)
		require.Positivef(t, c.Measurement, "%s records no measurement", code)
		validateRegressions(t, index.Fixtures, c)
		if filter != "" && code != filter {
			continue
		}
		c.expected = c.Measurement
		t.Run(c.Negative, func(t *testing.T) {
			dir := filepath.Join(repoRoot, index.Fixtures, c.Negative)
			want, err := os.ReadFile(filepath.Join(dir, "findings.txt"))
			require.NoError(t, err)
			lines := strings.Split(strings.TrimSpace(string(want)), "\n")
			require.NotEmpty(t, lines[0])
			c.checkCount(t, len(lines))
			checkWebFixture(t, c.Truss, dir, lines)
			checkWebFixture(t, c.Truss, filepath.Join(repoRoot, index.Fixtures, c.Positive), nil)
		})
		for _, r := range c.Regressions {
			reg := c.regression(r)
			t.Run(reg.Negative, func(t *testing.T) {
				dir := filepath.Join(repoRoot, index.Fixtures, reg.Negative)
				want, err := os.ReadFile(filepath.Join(dir, "findings.txt"))
				require.NoError(t, err)
				lines := strings.Split(strings.TrimSpace(string(want)), "\n")
				reg.checkCount(t, len(lines))
				checkWebFixture(t, c.Truss, dir, lines)
				checkWebFixture(t, c.Truss, filepath.Join(repoRoot, index.Fixtures, reg.Positive), nil)
			})
		}
	}
	require.ElementsMatch(t, listed, indexed, "every implemented web truss needs exactly one acceptance case")
	if filter != "" {
		require.Contains(t, listed, filter)
	}
}

// checkWebFixture runs one check and one audit over a fixture root. The
// check prints exactly the wanted finding lines: an empty want expects a
// clean exit 0, otherwise exit 1. The audit inventories the same root and
// reports the outcome the artifact consumers read.
func checkWebFixture(t *testing.T, code engine.Code, dir string, want []string) {
	t.Helper()
	cli := webAcceptanceCLI()
	status := "pass"
	if len(want) > 0 {
		status = "violation"
	}
	stdout, err := exec.Command(cli, "check", string(code), dir).Output()
	if status == "violation" {
		var exit *exec.ExitError
		require.ErrorAs(t, err, &exit, "%s", stdout)
		require.Equal(t, 1, exit.ExitCode(), "%s", stdout)
	} else {
		require.NoError(t, err, "%s", stdout)
	}
	var findings []string
	for _, line := range strings.Split(string(stdout), "\n") {
		if strings.HasPrefix(line, string(code)+" ") {
			findings = append(findings, line)
		}
	}
	require.Equal(t, want, findings)

	cmd := exec.Command(cli, "audit", "--json", dir)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	raw, err := cmd.Output()
	require.NoError(t, err, "%s", stderr.String())
	var audit engine.Result
	require.NoError(t, json.Unmarshal(raw, &audit))
	var matches []engine.TrussOutcome
	for _, outcome := range audit.Outcomes {
		if outcome.TrussCode == code {
			matches = append(matches, outcome)
		}
	}
	require.Len(t, matches, 1)
	require.Equal(t, status, string(matches[0].Status))
	require.Equal(t, len(want), matches[0].ExistingCount)
}
