package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/jrepp/overtruss/internal/engine"
)

func TestJVMAcceptance(t *testing.T) {
	if os.Getenv("OVERTRUSS_JVM_ACCEPTANCE") != "1" {
		t.Skip("run just jvm-acceptance")
	}
	filter := os.Getenv("OVERTRUSS_REGRESSION_CODE")
	cli := filepath.Join(repoRoot, "java", "overtruss-jvm")
	output, err := exec.Command(cli, "list").Output()
	require.NoError(t, err)
	listed := strings.Fields(string(output))
	var indexed []string
	for _, language := range []string{"java", "kotlin"} {
		index := readAcceptanceIndex(t, filepath.Join(language, "acceptance.yml"), language)
		for _, c := range index.Cases {
			code := string(c.Truss)
			require.True(t, strings.HasPrefix(code, language+"."))
			require.NotContains(t, indexed, code)
			indexed = append(indexed, code)
			require.Contains(t, []string{"syntax", "typed"}, c.Kind)
			validateRegressions(t, index.Fixtures, c)
		}
		for _, c := range index.measuredCases() {
			if filter != "" && string(c.Truss) != filter {
				continue
			}
			t.Run(c.Negative, func(t *testing.T) {
				dir := filepath.Join(repoRoot, index.Fixtures, c.Negative)
				want, err := os.ReadFile(filepath.Join(dir, "findings.txt"))
				require.NoError(t, err)
				lines := strings.Split(strings.TrimSpace(string(want)), "\n")
				require.NotEmpty(t, lines[0])
				c.checkCount(t, len(lines))
				checkJVMFixture(t, cli, c.Truss, dir, lines)
				checkJVMFixture(t, cli, c.Truss, filepath.Join(repoRoot, index.Fixtures, c.Positive), nil)
			})
		}
	}
	require.ElementsMatch(t, listed, indexed, "every JVM rule needs exactly one acceptance case")
	if filter == "" || filter == "java.architecture.file-size-limit" {
		t.Run("shared-file-line-threshold", func(t *testing.T) {
			const code = "java.architecture.file-size-limit"
			var limit int
			for _, truss := range loadRepoRegistry(t).Trusses {
				if truss.ID == "go.architecture.file-size-limit" {
					limit = truss.Control.Limits.FileLines
				}
			}
			require.Positive(t, limit)
			dir := t.TempDir()
			file := filepath.Join(dir, "Example.java")
			source := strings.Repeat("// line\n", limit-1) + "class Example {}\n"
			require.NoError(t, os.WriteFile(file, []byte(source), 0600))
			checkJVMFixture(t, cli, code, dir, nil)
			require.NoError(t, os.WriteFile(file, []byte(source+"// line\n"), 0600))
			want := fmt.Sprintf("Example.java:1 %s %d lines (limit %d)", code, limit+1, limit)
			checkJVMFixture(t, cli, code, dir, []string{want})
		})
	}
	if filter != "" {
		require.Contains(t, listed, filter)
	}
}

func checkJVMFixture(t *testing.T, cli string, code engine.Code, dir string, want []string) {
	t.Helper()
	stdout, err := exec.Command(cli, "check", string(code), dir).CombinedOutput()
	status := "pass"
	if len(want) > 0 {
		var exit *exec.ExitError
		require.ErrorAs(t, err, &exit, "%s", stdout)
		require.Equal(t, 1, exit.ExitCode(), "%s", stdout)
		status = "violation"
	} else {
		require.NoError(t, err, "%s", stdout)
	}
	var findings []string
	for _, line := range strings.Split(string(stdout), "\n") {
		if strings.Contains(line, " "+string(code)+" ") {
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
	o := matches[0]
	require.Equal(t, status, string(o.Status))
	require.Equal(t, len(want), o.ExistingCount)
	require.Len(t, o.Sites, len(want))
	for i, site := range o.Sites {
		require.Equal(t, strings.Replace(want[i], " "+string(code)+" ", " ", 1), site.Label)
		file, _, found := strings.Cut(want[i], ":")
		require.True(t, found)
		require.Equal(t, []string{file}, site.Files)
		require.Equal(t, 1, site.Count)
	}
}
