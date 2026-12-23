//go:build ignore

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/jrepp/overtruss/truss"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func writeTestFile(t *testing.T, root, path, content string) {
	t.Helper()
	file := filepath.Join(root, path)
	require.NoError(t, os.MkdirAll(filepath.Dir(file), 0755))
	require.NoError(t, os.WriteFile(file, []byte(content), 0644))
}

func testCatalog(t *testing.T, root string) truss.PolicyCatalog {
	t.Helper()
	for _, lang := range []string{"go", "rust"} {
		fixtures, err := fixtureRoot(lang)
		require.NoError(t, err)
		index := nativeIndex{Schema: "truss-acceptance/v1", Language: lang, Fixtures: fixtures,
			Cases: []nativeCase{{Truss: nativeCode(lang + ".concurrency.native-owner"), Kind: "typed", Negative: "owner/bad", Positive: "owner/good"}},
		}
		if lang == "rust" {
			index.Cases[0].Kind = "program"
		}
		data, err := yaml.Marshal(index)
		require.NoError(t, err)
		writeTestFile(t, root, lang+"/acceptance.yml", string(data))
		writeTestFile(t, root, fixtures+"/owner/bad/example.txt", "violation")
		writeTestFile(t, root, fixtures+"/owner/good/example.txt", "clean")
	}
	return truss.PolicyCatalog{Languages: []string{"go", "java", "rust"}, Rules: map[string]truss.SharedRule{
		"concurrency.owned-tasks": {Usage: "Give tasks an owner.", Implementations: map[string]truss.Implementation{
			"go":   {Code: "go.concurrency.native-owner", Scope: "goroutines"},
			"rust": {Code: "rust.concurrency.native-owner", Scope: "handles"},
		}},
		"architecture.missing": {Usage: "A missing claim."},
		"hygiene.jvm":          {AppliesTo: []string{"java"}},
	}}
}

func TestAuditLinksAndDetectsBrokenEvidence(t *testing.T) {
	root := t.TempDir()
	catalog := testCatalog(t, root)
	var out bytes.Buffer
	require.NoError(t, auditAcceptance(&out, root, catalog, "go", true))
	var report struct {
		Links []acceptanceLink `json:"links"`
	}
	require.NoError(t, json.Unmarshal(out.Bytes(), &report))
	require.Len(t, report.Links, 3)
	require.Equal(t, "missing", report.Links[0].State)
	require.Equal(t, "linked", report.Links[1].State)
	require.Equal(t, "go/testdata/acceptance/owner/bad", report.Links[1].Negative)
	require.Equal(t, "n/a", report.Links[2].State)
	require.NoError(t, os.RemoveAll(filepath.Join(root, "go/testdata/acceptance/owner/good")))
	out.Reset()
	require.Error(t, auditAcceptance(&out, root, catalog, "go", true))
	require.Contains(t, out.String(), `"state": "broken"`)
}

func TestAuditRejectsDuplicateAndEscapingCases(t *testing.T) {
	for _, body := range []string{
		"cases:\n  - {truss: go.concurrency.native-owner, kind: typed, negative: ../../escape, positive: owner/good}\n",
		"cases:\n  - {truss: go.concurrency.native-owner, kind: typed}\n  - {truss: go.concurrency.native-owner, kind: typed}\n",
		"cases:\n  - {truss: go.concurrency.native-owner, kind: unvalidated}\n",
	} {
		root := t.TempDir()
		catalog := testCatalog(t, root)
		writeTestFile(t, root, "go/acceptance.yml", "schema: truss-acceptance/v1\nlanguage: go\nfixtures: go/testdata/acceptance\n"+body)
		require.Error(t, auditAcceptance(io.Discard, root, catalog, "go", false))
	}
}

func TestInitDraftIsLinkedWithoutAdvertisingImplementation(t *testing.T) {
	root := t.TempDir()
	catalog := testCatalog(t, root)
	require.NoError(t, initAcceptance(io.Discard, root, catalog, "rust", "architecture.missing", "rust.architecture.native-name", "program"))
	dir := filepath.Join(root, "rust/tests/fixtures/rust.architecture.native-name")
	data, err := os.ReadFile(filepath.Join(dir, "acceptance.draft.yml"))
	require.NoError(t, err)
	var draft acceptanceDraft
	require.NoError(t, yaml.Unmarshal(data, &draft))
	require.Equal(t, "architecture.missing", draft.SharedPolicy)
	require.Equal(t, nativeCode("rust.architecture.native-name"), draft.Case.Truss)
	require.FileExists(t, filepath.Join(dir, "bad/Cargo.toml"))
	require.FileExists(t, filepath.Join(dir, "good/src/lib.rs"))
	_, _, err = checkAcceptance(root, "rust", draft.Case.Truss)
	require.ErrorContains(t, err, "found 0")
	require.Error(t, initAcceptance(io.Discard, root, catalog, "rust", "architecture.missing", string(draft.Case.Truss), "program"))
	again, err := os.ReadFile(filepath.Join(dir, "acceptance.draft.yml"))
	require.NoError(t, err)
	require.Equal(t, data, again)
}

func TestInitValidationDoesNotWrite(t *testing.T) {
	root := t.TempDir()
	catalog := testCatalog(t, root)
	for _, c := range [][4]string{
		{"go", "unknown.rule", "", "typed"},
		{"go", "hygiene.jvm", "", "typed"},
		{"go", "concurrency.owned-tasks", "", "typed"},
		{"go", "architecture.missing", "../../escape", "typed"},
		{"go", "architecture.missing", "rust.architecture.missing", "typed"},
		{"go", "architecture.missing", "", "program"},
		{"typescript", "architecture.missing", "", "syntax"},
	} {
		require.Error(t, initAcceptance(io.Discard, root, catalog, c[0], c[1], c[2], c[3]))
	}
	_, err := os.Stat(filepath.Join(root, "go/testdata/acceptance/go.architecture.missing"))
	require.True(t, os.IsNotExist(err))
}

func TestInitUsesNativeInputsForEachRunner(t *testing.T) {
	for _, c := range []struct{ language, kind, input string }{
		{"go", "typed", "bad/example.go"},
		{"go", "coverage", "bad.out"},
		{"go", "review", "bad.json"},
		{"java", "syntax", "bad/Example.java"},
		{"kotlin", "syntax", "bad/Example.kt"},
		{"python", "ratchet", "bad/src/example.py"},
	} {
		t.Run(c.language+"/"+c.kind, func(t *testing.T) {
			root := t.TempDir()
			catalog := testCatalog(t, root)
			catalog.Languages = append(catalog.Languages, c.language)
			writeTestFile(t, root, acceptanceIndexRel(c.language), "schema: truss-acceptance/v1\nlanguage: "+acceptanceIndexLanguage(c.language)+"\ncases: []\n")
			require.NoError(t, initAcceptance(io.Discard, root, catalog, c.language, "architecture.missing", "", c.kind))
			fixtures, err := fixtureRoot(c.language)
			require.NoError(t, err)
			require.FileExists(t, filepath.Join(root, fixtures, c.language+".architecture.missing", c.input))
		})
	}
}

func TestCrossLanguageReplayUsesBindingsAndContinuesAfterFailure(t *testing.T) {
	root := t.TempDir()
	catalog := testCatalog(t, root)
	var commands [][]string
	run := func(_ string, _, _ io.Writer, args []string) error {
		commands = append(commands, args)
		return errors.New("checker failed")
	}
	require.Error(t, testAcceptance(io.Discard, io.Discard, root, catalog, "", "concurrency.owned-tasks", run))
	require.Equal(t, [][]string{{"regression", "go.concurrency.native-owner"}, {"regression", "rust.concurrency.native-owner"}}, commands)
	commands = nil
	require.Error(t, testAcceptance(io.Discard, io.Discard, root, catalog, "rust", "concurrency.owned-tasks", run))
	require.Len(t, commands, 1)
	require.ErrorContains(t, testAcceptance(io.Discard, io.Discard, root, catalog, "java", "architecture.missing", run), "no native bindings")
	require.ErrorContains(t, testAcceptance(io.Discard, io.Discard, root, catalog, "", "typo", run), "unknown shared control")
}

func TestCommandHelpDocsAndValidation(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, root, "docs/dev/trusses.md", "Maintainer guide\n")
	var out bytes.Buffer
	require.NoError(t, maintainerCmd(&out, io.Discard, root, []string{"docs"}, nil))
	require.Equal(t, "Maintainer guide\n", out.String())
	out.Reset()
	require.NoError(t, maintainerCmd(&out, io.Discard, root, nil, nil))
	require.Contains(t, out.String(), "init-test")
	for _, args := range [][]string{{"unknown"}, {"audit", "extra"}, {"test", "--language", "typo"}, {"init-test"}, {"docs", "extra"}} {
		require.Error(t, maintainerCmd(io.Discard, io.Discard, root, args, nil))
	}
}
