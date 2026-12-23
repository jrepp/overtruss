package main

import (
	"fmt"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/jrepp/overtruss/truss"
)

func TestSharedPoliciesMatchNativeAcceptance(t *testing.T) {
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
				indexPath, indexLang := filepath.Join(lang, "acceptance.yml"), lang
				switch lang {
				case "javascript", "typescript":
					indexPath, indexLang = filepath.Join("rust", "node", "acceptance.yml"), "javascript"
				case "css", "html":
					indexPath, indexLang = filepath.Join("rust", "web", "acceptance.yml"), "css"
				case "python":
					indexPath, indexLang = filepath.Join("rust", "python", "acceptance.yml"), "python"
				}
				indexes[lang] = readAcceptanceIndex(t, indexPath, indexLang)
			}
			require.Regexp(t, "^"+lang+"[.]", binding.Code)
			var cases []string
			for _, c := range indexes[lang].Cases {
				cases = append(cases, string(c.Truss))
			}
			require.Contains(t, cases, binding.Code, "%s needs executable %s evidence", id, lang)
		}
	}
}

func TestGeneratedRegistryUsesSharedDefault(t *testing.T) {
	catalog, err := truss.ReadPolicyCatalog()
	require.NoError(t, err)
	generated, err := generatedRegistryFor(true, false, false)
	require.NoError(t, err)
	want := catalog.Rules["architecture.file-size-limit"].Config["file_lines"].Default
	require.Contains(t, string(generated), fmt.Sprintf("file_lines: %d", want))
}
