//go:build ignore

package main

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/jrepp/overtruss/truss"
)

func TestCatalogFormats(t *testing.T) {
	catalog, err := truss.ReadPolicyCatalog()
	require.NoError(t, err)
	var out, stderr bytes.Buffer
	require.NoError(t, capabilitiesCmd(&out, &stderr, []string{"--json"}))
	var decoded truss.PolicyCatalog
	require.NoError(t, json.Unmarshal(out.Bytes(), &decoded))
	require.Equal(t, catalog, decoded)
	out.Reset()
	require.NoError(t, capabilitiesCmd(&out, &stderr, []string{"--yaml"}))
	require.Equal(t, truss.SharedPolicies(), out.String())
	out.Reset()
	require.NoError(t, capabilitiesCmd(&out, &stderr, nil))
	for key := range catalog.Rules {
		require.Contains(t, out.String(), key)
	}
	require.Error(t, capabilitiesCmd(&out, &stderr, []string{"--unknown"}))
}

func TestMissingChecksExcludeImplementedAndInapplicableRules(t *testing.T) {
	const empty = "complete (0 missing)\n"
	catalog := truss.PolicyCatalog{
		Languages: []string{"complete", "partial"},
		Rules: map[string]truss.SharedRule{
			"one": {Implementations: map[string]truss.Implementation{"complete": {}}},
			"two": {AppliesTo: []string{"complete"}, Implementations: map[string]truss.Implementation{"complete": {}}},
		},
	}
	var out, stderr bytes.Buffer
	require.NoError(t, writeMissingChecks(&out, catalog, "", false))
	require.Equal(t, empty+"partial (1 missing)\n  one\n", out.String())
	out.Reset()
	require.NoError(t, writeMissingChecks(&out, catalog, "complete", true))
	require.JSONEq(t, `{"schema":"overtruss/missing-checks/v1","missing":{"complete":[]}}`, out.String())
	out.Reset()
	require.NoError(t, capabilitiesCmd(&out, &stderr, []string{"--missing", "--language", "java", "--json"}))
	require.Contains(t, out.String(), "architecture.acyclic-modules")
	require.NotContains(t, out.String(), "architecture.layered-imports")
	require.Error(t, capabilitiesCmd(&out, &stderr, []string{"--missing", "--language", "typo"}))
}
