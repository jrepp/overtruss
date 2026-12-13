package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/jrepp/overtruss/internal/apicontract"
	"github.com/jrepp/overtruss/internal/engine"
	"github.com/stretchr/testify/require"
)

func TestAPIContractWorkedAcceptance(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node is not on PATH")
	}
	repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
	require.NoError(t, err)
	tsCLI := filepath.Join(repoRoot, "typescript", "cli.mjs")
	if _, err := os.Stat(filepath.Join(repoRoot, "typescript", "node_modules")); err != nil {
		t.Skip("typescript dependencies not installed")
	}
	fixtureRoot := filepath.Join(repoRoot, "internal", "apicontract", "testdata", "acceptance")

	runCase := func(t *testing.T, name string) (int, engine.Result, int) {
		t.Helper()
		caseDir := filepath.Join(fixtureRoot, name)
		policyPath := filepath.Join(caseDir, "contracts.yml")

		var out, errOut bytes.Buffer
		require.Equal(t, 0, contractCmd(&out, &errOut, []string{"validate", "--root", caseDir, "--policy", policyPath}), errOut.String())

		out.Reset()
		errOut.Reset()
		require.Equal(t, 0, contractCmd(&out, &errOut, []string{"extract", "--go", filepath.Join(caseDir, "agent"), "--service", "agent"}), errOut.String())
		provFile := filepath.Join(t.TempDir(), "provider.json")
		require.NoError(t, os.WriteFile(provFile, out.Bytes(), 0o600))

		extractCmd := exec.Command("node", tsCLI, "contract-extract", filepath.Join(caseDir, "web"), "--service", "agent")
		obsBytes, extractErr := extractCmd.CombinedOutput()
		require.NoError(t, extractErr, string(obsBytes))
		obsFile := filepath.Join(t.TempDir(), "observations.json")
		require.NoError(t, os.WriteFile(obsFile, obsBytes, 0o600))

		tsValidateCmd := exec.Command("node", tsCLI, "check", "typescript.contract.validated-response-parse", filepath.Join(caseDir, "web"))
		tsOut, tsErr := tsValidateCmd.CombinedOutput()
		tsExit := 0
		if tsErr != nil {
			var exitErr *exec.ExitError
			require.ErrorAs(t, tsErr, &exitErr, string(tsOut))
			tsExit = exitErr.ExitCode()
		}

		out.Reset()
		errOut.Reset()
		code := contractCmd(&out, &errOut, []string{
			"check",
			"--root", caseDir,
			"--policy", policyPath,
			"--observations", obsFile,
			"--providers", provFile,
			"--json",
		})
		var res engine.Result
		require.NoError(t, json.Unmarshal(out.Bytes(), &res), out.String()+errOut.String())
		return code, res, tsExit
	}

	t.Run("bad", func(t *testing.T) {
		code, res, tsExit := runCase(t, "bad")
		require.Equal(t, 1, code)
		require.Equal(t, 1, tsExit)
		byCode := map[engine.Code]engine.TrussOutcome{}
		for _, o := range res.Outcomes {
			byCode[o.TrussCode] = o
		}
		for _, want := range []engine.Code{
			engine.Code(apicontract.RuleAllowedCallers),
			engine.Code(apicontract.RuleFrontDoorOnly),
			engine.Code(apicontract.RuleInteractionScope),
			engine.Code(apicontract.RuleRouteParity),
			engine.Code(apicontract.RuleShadowRoutes),
		} {
			o, ok := byCode[want]
			require.True(t, ok, "missing outcome for %s", want)
			require.Equal(t, engine.StatusViolation, o.Status, "expected violation for %s", want)
			require.Positive(t, o.NewCount, "expected findings for %s", want)
		}
	})

	t.Run("good", func(t *testing.T) {
		code, res, tsExit := runCase(t, "good")
		require.Equal(t, 0, code)
		require.Equal(t, 0, tsExit)
		for _, o := range res.Outcomes {
			require.Equal(t, engine.StatusPass, o.Status, "expected pass for %s: %s", o.TrussCode, o.Detail)
		}
	})
}
