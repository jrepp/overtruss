package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/jrepp/overtruss/truss"
)

func TestCapabilitiesMatchNativeAcceptance(t *testing.T) {
	catalog, err := truss.ReadPolicyCatalog()
	require.NoError(t, err)
	claimed := map[string]bool{}
	indexes := map[string]acceptanceIndex{}
	for id, rule := range catalog.Rules {
		for _, language := range rule.AppliesTo {
			require.Contains(t, catalog.Languages, language, id)
		}
		for key, option := range rule.Config {
			require.LessOrEqual(t, option.Minimum, option.Default, "%s.%s", id, key)
			require.LessOrEqual(t, option.Default, option.Maximum, "%s.%s", id, key)
		}
		for lang, binding := range rule.Implementations {
			require.True(t, rule.Applies(lang), "%s binding outside applicability: %s", id, lang)
			require.Contains(t, catalog.Languages, lang)
			require.NotContains(t, claimed, binding.Code)
			claimed[binding.Code] = true
			if _, ok := indexes[lang]; !ok {
				indexes[lang] = readAcceptanceIndex(t, filepath.Join(lang, "acceptance.yml"), lang)
			}
			require.Regexp(t, "^"+lang+"[.]", binding.Code)
			var cases []string
			for _, c := range indexes[lang].Cases {
				cases = append(cases, string(c.Truss))
			}
			require.Contains(t, cases, binding.Code, "%s needs executable %s evidence", id, lang)
		}
	}
	var out, stderr bytes.Buffer
	require.Zero(t, capabilitiesCmd(&out, &stderr, []string{"--json"}))
	var decoded truss.PolicyCatalog
	require.NoError(t, json.Unmarshal(out.Bytes(), &decoded))
	require.Equal(t, catalog, decoded)
	out.Reset()
	require.Zero(t, capabilitiesCmd(&out, &stderr, []string{"--yaml"}))
	require.Equal(t, truss.SharedPolicies(), out.String())
	out.Reset()
	require.Zero(t, capabilitiesCmd(&out, &stderr, nil))
	for key := range catalog.Rules {
		require.Contains(t, out.String(), key)
	}
	require.Equal(t, exitCommandError, capabilitiesCmd(&out, &stderr, []string{"--unknown"}))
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
	require.Zero(t, capabilitiesCmd(&out, &stderr, []string{"--missing", "--language", "java", "--json"}))
	require.Contains(t, out.String(), "architecture.acyclic-modules")
	require.NotContains(t, out.String(), "architecture.layered-imports")
	require.Equal(t, exitCommandError, capabilitiesCmd(&out, &stderr, []string{"--missing", "--language", "typo"}))
}

func TestGeneratedRegistryUsesSharedDefault(t *testing.T) {
	catalog, err := truss.ReadPolicyCatalog()
	require.NoError(t, err)
	generated, err := generatedRegistry()
	require.NoError(t, err)
	want := catalog.Rules["architecture.file-size-limit"].Config["file_lines"].Default
	require.Contains(t, string(generated), fmt.Sprintf("file_lines: %d", want))
}
