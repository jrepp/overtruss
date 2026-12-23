package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/jrepp/overtruss/internal/engine"
)

// pythonAcceptanceCLI returns the binary `just python-acceptance` builds with
// cargo before running this test, honoring CARGO_TARGET_DIR when set.
func pythonAcceptanceCLI() string {
	target := os.Getenv("CARGO_TARGET_DIR")
	if target == "" {
		target = filepath.Join(repoRoot, "target")
	} else if !filepath.IsAbs(target) {
		target = filepath.Join(repoRoot, target)
	}
	return filepath.Join(target, "debug", "overtruss-python")
}

// TestPythonAcceptance replays the Python acceptance index and all named
// regression pairs through the built overtruss-python executable: negative
// roots report their exact recorded findings, positive roots report nothing,
// JSON audits deserialize cleanly into internal/engine outcomes and site counts,
// and the index covers every truss `overtruss-python list` prints.
func TestPythonAcceptance(t *testing.T) {
	if os.Getenv("OVERTRUSS_PYTHON_ACCEPTANCE") != "1" {
		t.Skip("run just python-acceptance")
	}
	filter := os.Getenv("OVERTRUSS_REGRESSION_CODE")
	cli := pythonAcceptanceCLI()
	output, err := exec.Command(cli, "list").Output()
	require.NoError(t, err)
	var listed []string
	for _, line := range strings.Split(strings.TrimSpace(string(output)), "\n") {
		if fields := strings.Fields(line); len(fields) > 0 {
			listed = append(listed, fields[0])
		}
	}

	var indexed []string
	index := readAcceptanceIndex(t, filepath.Join("rust", "python", "acceptance.yml"), "python")
	for _, c := range index.Cases {
		code := string(c.Truss)
		require.True(t, strings.HasPrefix(code, "python."), code)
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
			want, readErr := os.ReadFile(filepath.Join(dir, "findings.txt"))
			require.NoError(t, readErr)
			lines := strings.Split(strings.TrimSpace(string(want)), "\n")
			require.NotEmpty(t, lines[0])
			c.checkCount(t, len(lines))
			checkPythonFixture(t, c.Truss, dir, lines)
			checkPythonFixture(t, c.Truss, filepath.Join(repoRoot, index.Fixtures, c.Positive), nil)
		})
		for _, r := range c.Regressions {
			reg := c.regression(r)
			t.Run(reg.Negative, func(t *testing.T) {
				dir := filepath.Join(repoRoot, index.Fixtures, reg.Negative)
				want, readErr := os.ReadFile(filepath.Join(dir, "findings.txt"))
				require.NoError(t, readErr)
				lines := strings.Split(strings.TrimSpace(string(want)), "\n")
				require.NotEmpty(t, lines[0])
				reg.checkCount(t, len(lines))
				checkPythonFixture(t, c.Truss, dir, lines)
				checkPythonFixture(t, c.Truss, filepath.Join(repoRoot, index.Fixtures, reg.Positive), nil)
			})
		}
	}
	require.ElementsMatch(t, listed, indexed, "every implemented python truss needs exactly one acceptance case")
	if filter != "" {
		require.Contains(t, listed, filter)
	}
}

func checkPythonFixture(t *testing.T, code engine.Code, dir string, want []string) {
	t.Helper()
	cli := pythonAcceptanceCLI()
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
	prefix := string(code) + " "
	for _, line := range strings.Split(string(stdout), "\n") {
		if strings.HasPrefix(line, prefix) {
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
	require.Equal(t, engine.ResultSchema, audit.Schema)
	require.Equal(t, "overtruss-python", audit.Producer.Tool)

	var matches []engine.TrussOutcome
	for _, outcome := range audit.Outcomes {
		if outcome.TrussCode == code {
			matches = append(matches, outcome)
		}
	}
	require.Len(t, matches, 1)
	outcome := matches[0]
	require.Equal(t, status, string(outcome.Status))
	require.Equal(t, len(want), outcome.ExistingCount)
	if len(want) > 0 {
		siteTotal := 0
		wantDirs := map[string]int{}
		for _, row := range want {
			trimmed := strings.TrimPrefix(row, prefix)
			file, _, ok := strings.Cut(trimmed, ":")
			require.True(t, ok, row)
			wantDirs[path.Dir(file)]++
		}
		gotDirs := map[string]int{}
		for _, site := range outcome.Sites {
			siteTotal += site.Count
			gotDirs[site.Label] = site.Count
			require.NotEmpty(t, site.Files)
		}
		require.Equal(t, len(want), siteTotal)
		require.Equal(t, wantDirs, gotDirs)
	} else {
		require.Empty(t, outcome.Sites)
	}
}

// TestPythonProducerWorkerAndPolyglotAudit exercises live Go -> overtruss-python
// producer orchestration: block enforcement, baseline ratchet enforcement,
// observe auditing, and combined Go + Python `--polyglot` JSON audit reporting.
func TestPythonProducerWorkerAndPolyglotAudit(t *testing.T) {
	if os.Getenv("OVERTRUSS_PYTHON_ACCEPTANCE") != "1" {
		t.Skip("run just python-acceptance")
	}
	if os.Getenv("OVERTRUSS_REGRESSION_CODE") != "" {
		t.Skip("skipping polyglot integration during single-code regression replay")
	}
	cli, err := filepath.Abs(pythonAcceptanceCLI())
	require.NoError(t, err)
	binDir := filepath.Dir(cli)

	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, moduleManifestFile), []byte("module example.test/pypoly\n\ngo 1.27.0\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, "main.go"), []byte("package main\nfunc main() {}\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, "pyproject.toml"), []byte("[project]\nname = \"pypoly\"\nversion = \"0.1.0\"\ndependencies = [\"httpx>=0.28,<1\"]\n"), 0o600))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "src"), 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(root, "src/handler.py"), []byte("def handle() -> None:\n    try:\n        work()\n    except ValueError:\n        pass\n"), 0o600))

	reg := &engine.Registry{
		Schema: engine.RegistrySchema,
		Trusses: []engine.Truss{
			{
				ID:         "python.errors.empty-catch",
				Family:     "errors",
				Title:      "Caught exceptions are handled or recorded",
				Rule:       "Except handlers hold a real statement.",
				Fix:        "Handle or re-raise the exception.",
				Mode:       engine.ModeBlock,
				Points:     []engine.Point{engine.PointCI},
				WaiverRole: "review",
				Control:    engine.Control{Tool: engine.ToolProducer, Check: "overtruss-python"},
			},
			{
				ID:      "python.architecture.acyclic-modules",
				Family:  "architecture",
				Title:   "Modules do not import each other in a cycle",
				Rule:    "No import cycles.",
				Fix:     "Break the cycle.",
				Mode:    engine.ModeObserve,
				Points:  []engine.Point{engine.PointNightly},
				Control: engine.Control{Tool: engine.ToolProducer, Check: "overtruss-python"},
			},
		},
	}

	env := append(os.Environ(), "PATH="+binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	b := newBindingsContext(t.Context(), root, reg, env)

	enforceOut, err := workerRunner(b)(t.Context(), engine.WorkerSpec{
		Kind:    engine.WorkerProducer,
		Run:     engine.KindEnforce,
		Trusses: []engine.Code{"python.errors.empty-catch"},
	}, engine.Scope{Whole: true})
	require.NoError(t, err)
	require.Len(t, enforceOut, 1)
	require.Equal(t, engine.StatusViolation, enforceOut[0].Status)
	require.Equal(t, 1, enforceOut[0].NewCount)

	// Record a native shrink-only baseline and verify ratchet enforcement passes.
	baseOut, baseErr := exec.Command(cli, "baseline", "python.errors.empty-catch", root).CombinedOutput()
	require.NoError(t, baseErr, string(baseOut))
	reg.Trusses[0].Mode = engine.ModeRatchet
	reg.Trusses[0].Baseline = "truss/baselines/python.errors.empty-catch.txt"
	ratchetOut, err := workerRunner(b)(t.Context(), engine.WorkerSpec{
		Kind:    engine.WorkerProducer,
		Run:     engine.KindEnforce,
		Trusses: []engine.Code{"python.errors.empty-catch"},
	}, engine.Scope{Whole: true})
	require.NoError(t, err)
	require.Len(t, ratchetOut, 1)
	require.Equal(t, engine.StatusPass, ratchetOut[0].Status)

	auditOut, err := workerRunner(b)(t.Context(), engine.WorkerSpec{
		Kind:    engine.WorkerProducer,
		Run:     engine.KindAudit,
		Trusses: []engine.Code{"python.errors.empty-catch", "python.architecture.acyclic-modules"},
	}, engine.Scope{Whole: true})
	require.NoError(t, err)
	require.Len(t, auditOut, 2)
	require.Equal(t, engine.StatusViolation, auditOut[0].Status)
	require.Equal(t, engine.StatusPass, auditOut[1].Status)

	var stdout, stderr bytes.Buffer
	code := auditCmdWithConfig(t.Context(), &stdout, &stderr, []string{"--polyglot", "--json", "--root", root}, processConfig{environ: env})
	require.Equal(t, 0, code, stderr.String())
	var report struct {
		Schema string       `json:"schema"`
		Inputs []auditInput `json:"inputs"`
	}
	require.NoError(t, json.Unmarshal(stdout.Bytes(), &report))
	require.Equal(t, "overtruss/audit-report/v1", report.Schema)
	require.Len(t, report.Inputs, 2)
	require.Equal(t, "go", report.Inputs[0].Source)
	require.Equal(t, "python", report.Inputs[1].Source)
}
