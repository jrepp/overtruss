package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCombinedReportRetainsProducerAndIncompleteEvidence(t *testing.T) {
	dir := t.TempDir()
	first := filepath.Join(dir, "jvm.json")
	second := filepath.Join(dir, "ts.json")
	write := func(path, body string) {
		t.Helper()
		require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
	}
	write(first, `{"schema":"truss-result/v1","point":"nightly","kind":"audit","producer":{"tool":"jvm"},"scope":{"whole":true},"outcomes":[{"truss_code":"kotlin.hygiene.internal-jdk-imports","status":"violation","existing_count":1,"sites":[{"label":"App.kt:2","count":1}]}]}`)
	write(second, `{"schema":"truss-result/v1","point":"ci","kind":"audit","producer":{"tool":"ts"},"scope":{"whole":true},"outcomes":[{"truss_code":"typescript.architecture.restricted-named-imports","status":"not_run","detail":"invalid policy"}]}`)
	var out, errs bytes.Buffer
	require.Equal(t, 1, combinedReportCmd(&out, &errs, []string{first, second}))
	require.Contains(t, out.String(), "App.kt:2")
	require.Contains(t, out.String(), "invalid policy")
	out.Reset()
	require.Equal(t, 1, combinedReportCmd(&out, &errs, []string{"--json", first, second}))
	var report struct{ Inputs []auditInput }
	require.NoError(t, json.Unmarshal(out.Bytes(), &report))
	require.Len(t, report.Inputs, 2)
	for _, input := range report.Inputs {
		data, err := os.ReadFile(input.Source)
		require.NoError(t, err)
		require.JSONEq(t, string(data), string(input.Audit))
	}
	require.Zero(t, combinedReportCmd(&out, &errs, []string{first}))
	write(second, `{"schema":"other"}`)
	out.Reset()
	require.Equal(t, exitCommandError, combinedReportCmd(&out, &errs, []string{first, second}))
	require.Empty(t, out.String())
}
