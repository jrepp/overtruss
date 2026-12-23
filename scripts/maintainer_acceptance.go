//go:build ignore

package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/jrepp/overtruss/truss"
	"gopkg.in/yaml.v3"
)

type nativeCode string

type nativeCase struct {
	Truss    nativeCode `yaml:"truss"`
	Kind     string     `yaml:"kind"`
	Negative string     `yaml:"negative"`
	Positive string     `yaml:"positive"`
	Generate string     `yaml:"generate,omitempty"`
}

type nativeIndex struct {
	Schema   string       `yaml:"schema"`
	Language string       `yaml:"language"`
	Fixtures string       `yaml:"fixtures"`
	Cases    []nativeCase `yaml:"cases"`
}

func acceptanceIndexRel(language string) string {
	switch language {
	case "javascript", "typescript":
		return "rust/node/acceptance.yml"
	case "css", "html":
		return "rust/web/acceptance.yml"
	case "python":
		return "rust/python/acceptance.yml"
	default:
		return language + "/acceptance.yml"
	}
}

func acceptanceIndexLanguage(language string) string {
	switch language {
	case "typescript":
		return "javascript"
	case "html":
		return "css"
	default:
		return language
	}
}

func fixtureRoot(language string) (string, error) {
	switch language {
	case "go":
		return "go/testdata/acceptance", nil
	case "rust", "java", "kotlin":
		return language + "/tests/fixtures", nil
	case "javascript", "typescript":
		return "rust/node/tests/fixtures", nil
	case "css", "html":
		return "rust/web/tests/fixtures", nil
	case "python":
		return "rust/python/tests/fixtures", nil
	default:
		return "", fmt.Errorf("%s has no native acceptance-index runner yet; add a language adapter first", language)
	}
}

func acceptanceKinds(language string) []string {
	switch language {
	case "go":
		return []string{"lint", "scan", "typed", "review", "coverage"}
	case "rust":
		return []string{"manifest", "program"}
	case "javascript", "typescript", "css", "html", "python":
		return []string{"ratchet", "structural"}
	default:
		return []string{"syntax", "typed"}
	}
}

// Resolve only checkout-relative paths; an index must not escape the checkout.
func checkoutPath(root string, parts ...string) (string, error) {
	for _, part := range parts {
		if !filepath.IsLocal(part) {
			return "", fmt.Errorf("not a checkout-relative path: %q", part)
		}
	}
	return filepath.Join(append([]string{root}, parts...)...), nil
}

func checkAcceptance(root, language string, code nativeCode) (string, string, error) {
	if _, err := fixtureRoot(language); err != nil {
		return "", "", err
	}
	data, err := os.ReadFile(filepath.Join(root, acceptanceIndexRel(language)))
	if err != nil {
		return "", "", err
	}
	var index nativeIndex
	if err := yaml.Unmarshal(data, &index); err != nil {
		return "", "", err
	}
	if index.Schema != "truss-acceptance/v1" || index.Language != acceptanceIndexLanguage(language) {
		return "", "", errors.New("acceptance index schema or language mismatch")
	}
	var matches []nativeCase
	for _, c := range index.Cases {
		if c.Truss == code {
			matches = append(matches, c)
		}
	}
	if len(matches) != 1 {
		return "", "", fmt.Errorf("expected one acceptance case for %s, found %d", code, len(matches))
	}
	c := matches[0]
	if !slices.Contains(acceptanceKinds(language), c.Kind) {
		return "", "", fmt.Errorf("unsupported acceptance kind %q", c.Kind)
	}
	if c.Generate != "" {
		if language != "go" || c.Generate != "package-files" || c.Kind != "scan" {
			return "", "", fmt.Errorf("unsupported fixture generator %q", c.Generate)
		}
		return "generated:" + c.Generate, "generated:" + c.Generate, nil
	}
	paths := []string{c.Negative, c.Positive}
	if c.Negative == c.Positive {
		return "", "", errors.New("negative and positive evidence must be distinct")
	}
	for i, rel := range paths {
		path, err := checkoutPath(root, index.Fixtures, rel)
		if err != nil {
			return "", "", err
		}
		info, err := os.Stat(path)
		if err != nil {
			return "", "", err
		}
		wantFile := c.Kind == "coverage" || c.Kind == "review"
		if info.IsDir() == wantFile {
			return "", "", fmt.Errorf("wrong fixture type: %s", path)
		}
		paths[i] = filepath.ToSlash(filepath.Join(index.Fixtures, rel))
	}
	return paths[0], paths[1], nil
}

// Keep drafts outside the index and shared bindings until native evidence works.
// The draft carries both sides of the join, including intentional native aliases.
type acceptanceDraft struct {
	SharedPolicy string               `yaml:"shared_policy"`
	Language     string               `yaml:"language"`
	Binding      truss.Implementation `yaml:"binding"`
	Case         nativeCase           `yaml:"case"`
}

func initAcceptance(out io.Writer, root string, catalog truss.PolicyCatalog, language, policy, code, kind string) error {
	rule, ok := catalog.Rules[policy]
	if !ok {
		return fmt.Errorf("unknown shared control %q", policy)
	}
	if !rule.Applies(language) {
		return fmt.Errorf("%s does not apply to %s", policy, language)
	}
	fixtures, err := fixtureRoot(language)
	if err != nil {
		return err
	}
	if _, ok := rule.Implementations[language]; ok {
		return fmt.Errorf("%s already has a %s binding; add a named regression instead", policy, language)
	}
	if code == "" {
		code = language + "." + policy
	}
	if !regexp.MustCompile(`^[a-z][a-z0-9]*\.[a-z][a-z0-9-]*\.[a-z][a-z0-9-]*$`).MatchString(code) || !strings.HasPrefix(code, language+".") {
		return fmt.Errorf("invalid native code %q for %s", code, language)
	}
	for _, other := range catalog.Rules {
		for _, binding := range other.Implementations {
			if binding.Code == code {
				return fmt.Errorf("native code %s is already bound", code)
			}
		}
	}
	if !slices.Contains(acceptanceKinds(language), kind) {
		return fmt.Errorf("choose --kind from: %s", strings.Join(acceptanceKinds(language), ", "))
	}
	data, err := os.ReadFile(filepath.Join(root, acceptanceIndexRel(language)))
	if err != nil {
		return err
	}
	var index nativeIndex
	if err := yaml.Unmarshal(data, &index); err != nil {
		return err
	}
	for _, c := range index.Cases {
		if c.Truss == nativeCode(code) {
			return fmt.Errorf("native code %s already has an acceptance case; link its existing evidence instead", code)
		}
	}
	dir := filepath.Join(root, fixtures, code)
	if _, err := os.Lstat(dir); err == nil || !os.IsNotExist(err) {
		return fmt.Errorf("refusing to replace existing fixture %s", dir)
	}
	draft := acceptanceDraft{
		SharedPolicy: policy, Language: language,
		Binding: truss.Implementation{Code: code, Scope: "TODO: describe native scope and exclusions"},
		Case:    nativeCase{Truss: nativeCode(code), Kind: kind, Negative: code + "/bad", Positive: code + "/good"},
	}
	files := map[string]string{}
	for _, side := range []string{"bad", "good"} {
		for path, content := range starterFiles(language) {
			files[side+"/"+path] = content
		}
		if language != "go" {
			files[side+"/findings.txt"] = ""
		}
	}
	if kind == "coverage" || kind == "review" {
		files = map[string]string{}
		ext, content := ".out", "mode: set\n"
		if kind == "review" {
			ext, content = ".json", "{}\n"
		}
		draft.Case.Negative += ext
		draft.Case.Positive += ext
		files["bad"+ext], files["good"+ext] = content, content
	}
	data, err = yaml.Marshal(draft)
	if err != nil {
		return err
	}
	files["acceptance.draft.yml"] = string(data)
	guide, err := filepath.Rel(dir, filepath.Join(root, "docs/dev/trusses.md"))
	if err != nil {
		return err
	}
	catalogPath, err := filepath.Rel(dir, filepath.Join(root, "truss/shared-policies.yml"))
	if err != nil {
		return err
	}
	files["README.md"] = fmt.Sprintf(`# Acceptance draft: %s

Shared control: [%s](%s). Claim: %s

This pair is unfinished and is not registered as an implementation.

1. Replace the starter inputs with a minimal violation and its closest passing counterpart. Define one finding and its expected count; fill bad/findings.txt for Rust and JVM cases.
2. Implement/register the native checker. Copy the draft's case into %s/acceptance.yml. Match the kind to the production worker.
3. Run just regression %s. Confirm the bad case fails with the expected evidence and the good case passes.
4. Replace the draft binding's TODO scope and copy it into rules.%s.implementations.%s in truss/shared-policies.yml. Keep this shared_policy ID as the join; native codes may differ.
5. Run just format-catalog, just maintainer audit, and just maintainer test %s. Add shared boundary workloads for portable settings, then run just shared-conformance and just ci.
6. Remove acceptance.draft.yml after registration. Keep useful fixture explanation here.

See [maintainer guidance](%s#building-acceptance-evidence).
`, code, policy, filepath.ToSlash(catalogPath), rule.Usage, language, code, policy, language, policy, filepath.ToSlash(guide))
	if err := os.MkdirAll(filepath.Dir(dir), 0755); err != nil {
		return err
	}
	if err := os.Mkdir(dir, 0755); err != nil {
		return err
	}
	for path, content := range files {
		target := filepath.Join(dir, path)
		if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
			return err
		}
		if err := os.WriteFile(target, []byte(content), 0644); err != nil {
			return err
		}
	}
	_, err = fmt.Fprintf(out, "Created draft %s\nShared control: %s\nFollow %s/README.md before registering the binding.\n", filepath.Join(fixtures, code), policy, filepath.Join(fixtures, code))
	return err
}

func starterFiles(language string) map[string]string {
	switch language {
	case "go":
		return map[string]string{"example.go": "// TODO: replace with acceptance evidence.\npackage example\n"}
	case "rust":
		return map[string]string{
			"Cargo.toml": "[workspace]\n\n[package]\nname = \"acceptance-example\"\nversion = \"0.1.0\"\nedition = \"2024\"\n",
			"src/lib.rs": "// TODO: replace with acceptance evidence.\npub fn example() {}\n",
		}
	case "java":
		return map[string]string{"Example.java": "// TODO: replace with acceptance evidence.\nclass Example {}\n"}
	case "javascript":
		return map[string]string{"src/example.js": "// TODO: replace with acceptance evidence.\nexport function example() {}\n"}
	case "typescript":
		return map[string]string{"src/example.ts": "// TODO: replace with acceptance evidence.\nexport function example(): void {}\n"}
	case "css":
		return map[string]string{"site.css": "/* TODO: replace with acceptance evidence. */\n"}
	case "html":
		return map[string]string{"index.html": "<!doctype html>\n<html lang=\"en\"><head><title>Example</title></head><body><main><h1>Example</h1></main></body></html>\n"}
	case "python":
		return map[string]string{"src/example.py": "# TODO: replace with acceptance evidence.\ndef example() -> None:\n    pass\n"}
	default:
		return map[string]string{"Example.kt": "// TODO: replace with acceptance evidence.\nclass Example\n"}
	}
}
