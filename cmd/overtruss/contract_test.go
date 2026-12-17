package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/jrepp/overtruss/internal/apicontract"
	"github.com/jrepp/overtruss/internal/engine"
	"github.com/stretchr/testify/require"
)

func nodeContractCLI(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("cargo"); err != nil {
		t.Skip("cargo is not on PATH")
	}
	target := os.Getenv("CARGO_TARGET_DIR")
	if target == "" {
		target = filepath.Join(repoRoot, "target")
	} else if !filepath.IsAbs(target) {
		target = filepath.Join(repoRoot, target)
	}
	bin := filepath.Join(target, "debug", "overtruss-node")
	if _, err := os.Stat(bin); err == nil {
		return bin
	}
	cmd := exec.CommandContext(t.Context(), "cargo", "build", "--quiet", "--locked", "-p", "overtruss-node")
	cmd.Dir = repoRoot
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, string(out))
	return bin
}

// TestResolveCommandExecutablePinsRelativePath covers a control found on a
// relative PATH entry. The caller runs the control with the working directory
// set to the scanned root, so a relative path would resolve there and fail to
// exec — the guard is that resolution pins the executable to an absolute path.
func TestResolveCommandExecutablePinsRelativePath(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script stubs require POSIX")
	}
	root := t.TempDir()
	binDir := t.TempDir()
	writeFakeExecutable(t, filepath.Join(binDir, "relative-control"), "#!/bin/sh\nexit 0\n")
	cwd, err := os.Getwd()
	require.NoError(t, err)
	relativeToCwd, err := filepath.Rel(cwd, binDir)
	require.NoError(t, err)

	b := newBindingsContext(t.Context(), root, &engine.Registry{}, []string{"PATH=" + relativeToCwd})
	exe, err := b.resolveCommandExecutable("relative-control")
	require.NoError(t, err)
	require.True(t, filepath.IsAbs(exe), "resolved executable %q must be absolute", exe)

	cmd := exec.CommandContext(t.Context(), exe)
	cmd.Dir = root
	require.NoError(t, cmd.Run(), "the resolved executable must run from the scanned root")
}

func TestContractInspectAndCheck(t *testing.T) {
	dir := t.TempDir()
	smithySpec := `{
  "smithy": "2.0",
  "shapes": {
    "com.example#Agent": {
      "type": "service",
      "version": "1.0",
      "operations": [
        {"target": "com.example#ListSessions"},
        {"target": "com.example#DebugReplay"}
      ]
    },
    "com.example#ListSessions": {
      "type": "operation",
      "traits": {
        "smithy.api#http": {"method": "GET", "uri": "/api/sessions"},
        "smithy.api#tags": ["sessions"]
      }
    },
    "com.example#DebugReplay": {
      "type": "operation",
      "traits": {
        "smithy.api#http": {"method": "POST", "uri": "/api/debug/replay"},
        "smithy.api#tags": ["debug"]
      }
    }
  }
}`
	specFile := filepath.Join(dir, "agent.smithy.json")
	require.NoError(t, os.WriteFile(specFile, []byte(smithySpec), 0o600))

	var out, errOut bytes.Buffer
	code := contractCmd(&out, &errOut, []string{"inspect", "--spec", specFile, "--service", "agent"})
	require.Equal(t, 0, code, errOut.String())
	bundle, err := apicontract.ParseBundle(out.Bytes())
	require.NoError(t, err)
	require.Len(t, bundle.Services, 1)
	require.Len(t, bundle.Services[0].Operations, 2)

	policy := `schema: overtruss/api-policy/v1
scopes:
  front_door:
    paths:
      - packages/platform-api/**
  ui:
    paths:
      - apps/**
services:
  agent:
    specs:
      - format: smithy-ast-2
        path: agent.smithy.json
    surfaces:
      public:
        tags: [sessions]
      debug:
        tags: [debug]
    front_door:
      allowed_scopes: [front_door]
    access_rules:
      - match:
          tags: [debug]
        allow_callers:
          - packages/platform-api/src/debug/**
interactions:
  front_door:
    may_call:
      - service: agent
        surfaces: [public]
  ui:
    may_call: []
`
	policyFile := filepath.Join(dir, "contracts.yml")
	require.NoError(t, os.WriteFile(policyFile, []byte(policy), 0o600))

	out.Reset()
	errOut.Reset()
	code = contractCmd(&out, &errOut, []string{"validate", "--root", dir, "--policy", policyFile})
	require.Equal(t, 0, code, errOut.String())
	require.Contains(t, out.String(), "policy is sound")

	obsJSON := `{
  "schema": "overtruss/api-contract/v1",
  "observations": [
    {"language":"typescript","file":"packages/platform-api/src/client.ts","line":10,"transport":"apiFetch","method":"GET","path":"/api/sessions"},
    {"language":"typescript","file":"apps/chat/src/View.tsx","line":20,"transport":"fetch","method":"GET","path":"/api/sessions"},
    {"language":"typescript","file":"packages/platform-api/src/client.ts","line":30,"transport":"apiFetch","method":"POST","path":"/api/debug/replay"},
    {"language":"typescript","file":"packages/platform-api/src/client.ts","line":40,"transport":"apiFetch","method":"DELETE","path":"/api/unknown"}
  ]
}`
	obsFile := filepath.Join(dir, "obs.json")
	require.NoError(t, os.WriteFile(obsFile, []byte(obsJSON), 0o600))

	out.Reset()
	errOut.Reset()
	code = contractCmd(&out, &errOut, []string{"check", "--root", dir, "--policy", policyFile, "--observations", obsFile, "--json"})
	require.Equal(t, 1, code, errOut.String())

	var res engine.Result
	require.NoError(t, json.Unmarshal(out.Bytes(), &res))
	require.Equal(t, engine.ResultSchema, res.Schema)
	require.Len(t, res.Outcomes, 5)
	for _, outcome := range res.Outcomes {
		if outcome.TrussCode == engine.Code(apicontract.RuleShadowRoutes) {
			require.Equal(t, engine.StatusPass, outcome.Status)
			continue
		}
		require.Equal(t, engine.StatusViolation, outcome.Status, "expected violation for %s", outcome.TrussCode)
		require.Positive(t, outcome.NewCount, "expected findings for %s", outcome.TrussCode)
	}
}

func TestTypeScriptContractExtractorEndToEnd(t *testing.T) {
	nodeCLI := nodeContractCLI(t)

	webDir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(webDir, "packages/platform-api/src"), 0o750))
	require.NoError(t, os.MkdirAll(filepath.Join(webDir, "apps/chat/src"), 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(webDir, "packages/platform-api/src/client.ts"), []byte(`
export async function getSession(id: string) {
  return apiFetch(`+"`/api/sessions/${id}`"+`, { method: 'GET' });
}
`), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(webDir, "apps/chat/src/Chat.tsx"), []byte(`
export async function bypass(base: string) {
  return fetch(`+"`${base}/api/debug/replay`"+`, { method: 'POST' });
}
`), 0o600))

	cmd := exec.Command(nodeCLI, "contract-extract", webDir, "--service", "agent")
	raw, err := cmd.CombinedOutput()
	require.NoError(t, err, string(raw))

	bundle, err := apicontract.ParseBundle(raw)
	require.NoError(t, err)
	require.Len(t, bundle.Observations, 2)
	require.Equal(t, "apps/chat/src/Chat.tsx", bundle.Observations[0].File)
	require.Equal(t, "fetch", bundle.Observations[0].Transport)
	require.Equal(t, "POST", bundle.Observations[0].Method)
	require.Equal(t, "/api/debug/replay", bundle.Observations[0].Path)
	require.Equal(t, "packages/platform-api/src/client.ts", bundle.Observations[1].File)
	require.Equal(t, "apiFetch", bundle.Observations[1].Transport)
	require.Equal(t, "GET", bundle.Observations[1].Method)
	require.Equal(t, "/api/sessions/{param}", bundle.Observations[1].Path)
}

func TestCommandControlEndToEndAndFailClosed(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not on PATH")
	}
	absRepo, err := filepath.Abs(repoRoot)
	require.NoError(t, err)
	impactScript := filepath.Join(absRepo, "examples", "import-impact", "check.py")

	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, moduleManifestFile), []byte("module example.test/impact\n\ngo 1.27.0\n"), 0o600))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "shared"), 0o750))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "a"), 0o750))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "b"), 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(root, "shared/s.go"), []byte("package shared\nconst V = 1\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, "a/a.go"), []byte("package a\nimport \"example.test/impact/shared\"\nconst X = shared.V\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, "b/b.go"), []byte("package b\nimport \"example.test/impact/shared\"\nconst Y = shared.V\n"), 0o600))

	reg := &engine.Registry{
		Schema: engine.RegistrySchema,
		Trusses: []engine.Truss{
			{
				ID:         "custom.architecture.import-impact",
				Family:     "architecture",
				Title:      "Bounded package dependents",
				Rule:       "shared has at most 1 dependent package.",
				Fix:        "Decouple callers.",
				Mode:       engine.ModeBlock,
				Points:     []engine.Point{engine.PointCI},
				WaiverRole: "review",
				Control: engine.Control{
					Tool:    engine.ToolCommand,
					Command: []string{"python3", impactScript, "shared", "--max-dependents", "1", "--findings"},
					Input:   engine.CommandInputGoGraph,
				},
			},
			{
				ID:         "custom.architecture.bad-json",
				Family:     "architecture",
				Title:      "Malformed command output",
				Rule:       "Fails closed.",
				Mode:       engine.ModeBlock,
				Points:     []engine.Point{engine.PointCI},
				WaiverRole: "review",
				Control: engine.Control{
					Tool:    engine.ToolCommand,
					Command: []string{"python3", "-c", "print('not-json')"},
				},
			},
			{
				ID:         "custom.architecture.exit-two",
				Family:     "architecture",
				Title:      "Command runtime error",
				Rule:       "Fails closed.",
				Mode:       engine.ModeBlock,
				Points:     []engine.Point{engine.PointCI},
				WaiverRole: "review",
				Control: engine.Control{
					Tool:    engine.ToolCommand,
					Command: []string{"python3", "-c", "import sys; sys.exit(2)"},
				},
			},
		},
	}

	b := newBindings(root, reg)
	outcomes, err := workerRunner(b)(t.Context(), engine.WorkerSpec{
		Kind:    engine.WorkerCommand,
		Run:     engine.KindEnforce,
		Trusses: []engine.Code{"custom.architecture.import-impact", "custom.architecture.bad-json", "custom.architecture.exit-two"},
	}, engine.Scope{Whole: true})
	require.NoError(t, err)
	require.Len(t, outcomes, 3)

	require.Equal(t, engine.StatusViolation, outcomes[0].Status)
	require.Equal(t, 1, outcomes[0].NewCount)
	require.Contains(t, outcomes[0].Detail, "2 dependent package(s) exceed limit 1")

	require.Equal(t, engine.StatusNotRun, outcomes[1].Status)
	require.Equal(t, engine.DecisionHold, decide(reg, engine.PointCI, engine.KindEnforce, outcomes[1]).Decision)

	require.Equal(t, engine.StatusNotRun, outcomes[2].Status)
	require.Equal(t, engine.DecisionHold, decide(reg, engine.PointCI, engine.KindEnforce, outcomes[2]).Decision)
}

func TestProducerWorkerAndPolyglotAudit(t *testing.T) {
	nodeCLI := nodeContractCLI(t)
	binDir := filepath.Dir(nodeCLI)

	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, moduleManifestFile), []byte("module example.test/poly\n\ngo 1.27.0\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, "main.go"), []byte("package main\nfunc main() {}\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, "package.json"), []byte(`{"name":"poly"}`), 0o600))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "src"), 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(root, "src/bad.ts"), []byte("export function f() { try { work(); } catch {} }\n"), 0o600))

	reg := &engine.Registry{
		Schema: engine.RegistrySchema,
		Trusses: []engine.Truss{
			{
				ID:         "javascript.errors.empty-catch",
				Family:     "errors",
				Title:      "Caught errors are handled",
				Rule:       "Catch blocks hold at least one statement.",
				Mode:       engine.ModeBlock,
				Points:     []engine.Point{engine.PointCI},
				WaiverRole: "review",
				Control:    engine.Control{Tool: engine.ToolProducer, Check: "overtruss-node"},
			},
			{
				ID:     "javascript.architecture.acyclic-modules",
				Family: "architecture",
				Title:  "Acyclic modules",
				Rule:   "No import cycles.",
				Mode:   engine.ModeObserve,
				Points: []engine.Point{engine.PointNightly},
				Control: engine.Control{
					Tool:  engine.ToolProducer,
					Check: "overtruss-node",
				},
			},
		},
	}

	env := append(os.Environ(), "PATH="+binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	b := newBindingsContext(t.Context(), root, reg, env)

	enforceOut, err := workerRunner(b)(t.Context(), engine.WorkerSpec{
		Kind:    engine.WorkerProducer,
		Run:     engine.KindEnforce,
		Trusses: []engine.Code{"javascript.errors.empty-catch"},
	}, engine.Scope{Whole: true})
	require.NoError(t, err)
	require.Len(t, enforceOut, 1)
	require.Equal(t, engine.StatusViolation, enforceOut[0].Status)
	require.Equal(t, 1, enforceOut[0].NewCount)

	auditOut, err := workerRunner(b)(t.Context(), engine.WorkerSpec{
		Kind:    engine.WorkerProducer,
		Run:     engine.KindAudit,
		Trusses: []engine.Code{"javascript.errors.empty-catch", "javascript.architecture.acyclic-modules"},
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
}
