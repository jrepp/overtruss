package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"

	"github.com/jrepp/overtruss/internal/apicontract"
	"github.com/jrepp/overtruss/internal/engine"
	"github.com/stretchr/testify/require"
)

var buildNodeCLIOnce = sync.OnceValues(func() (string, error) {
	target := os.Getenv("CARGO_TARGET_DIR")
	if target == "" {
		target = filepath.Join(repoRoot, "target")
	} else if !filepath.IsAbs(target) {
		target = filepath.Join(repoRoot, target)
	}
	bin := filepath.Join(target, "debug", "overtruss-node")
	if _, err := os.Stat(bin); err == nil {
		return bin, nil
	}
	cmd := exec.Command("cargo", "build", "--quiet", "--locked", "-p", "overtruss-node")
	cmd.Dir = repoRoot
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", &os.PathError{Op: "cargo build overtruss-node", Path: string(out), Err: err}
	}
	return bin, nil
})

func nodeContractCLI(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("cargo"); err != nil {
		t.Skip("cargo is not on PATH")
	}
	bin, err := buildNodeCLIOnce()
	require.NoError(t, err)
	return bin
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
