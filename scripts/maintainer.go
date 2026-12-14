//go:build ignore

// Checkout-only tools. Run with just maintainer, not the shipped CLI.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/jrepp/overtruss/truss"
)

const maintainerHelp = `Usage: just maintainer COMMAND [OPTIONS]

  audit [--language NAME] [--json]   Audit shared bindings and acceptance links
  init-test --language NAME --kind KIND [--code CODE] POLICY
                                   Scaffold a native acceptance pair for a shared control
  test [--language NAME] [POLICY]    Replay native acceptance; all shared controls by default
  docs                             Print the maintainer guide

Scaffolds are drafts until their native implementation and evidence are registered.
Use just capabilities --missing to see controls still needing a language binding.
`

func main() {
	if err := maintainerCmd(os.Stdout, os.Stderr, ".", os.Args[1:], runNative); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

type commandRunner func(root string, stdout, stderr io.Writer, args []string) error

func runNative(root string, stdout, stderr io.Writer, args []string) error {
	cmd := exec.Command("just", args...)
	cmd.Dir, cmd.Stdout, cmd.Stderr = root, stdout, stderr
	return cmd.Run()
}

func maintainerCmd(out, stderr io.Writer, root string, args []string, run commandRunner) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" {
		_, err := io.WriteString(out, maintainerHelp)
		return err
	}
	if args[0] == "docs" {
		if len(args) != 1 {
			return errors.New("usage: just maintainer docs")
		}
		data, err := os.ReadFile(filepath.Join(root, "docs/dev/trusses.md"))
		if err != nil {
			return err
		}
		_, err = out.Write(data)
		return err
	}
	catalog, err := truss.ReadPolicyCatalog()
	if err != nil {
		return err
	}
	fs := flag.NewFlagSet(args[0], flag.ContinueOnError)
	fs.SetOutput(stderr)
	language := fs.String("language", "", "native language")
	var asJSON bool
	var code, kind string
	switch args[0] {
	case "audit":
		fs.BoolVar(&asJSON, "json", false, "machine-readable acceptance links")
	case "init-test":
		fs.StringVar(&code, "code", "", "native code (defaults to LANGUAGE.POLICY)")
		fs.StringVar(&kind, "kind", "", "native acceptance kind")
	case "test":
	default:
		return fmt.Errorf("unknown maintainer command %q\n%s", args[0], maintainerHelp)
	}
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if *language != "" && !slices.Contains(catalog.Languages, *language) {
		return fmt.Errorf("unknown language %q", *language)
	}
	switch args[0] {
	case "audit":
		if fs.NArg() != 0 {
			return errors.New("usage: just maintainer audit [--language NAME] [--json]")
		}
		return auditAcceptance(out, root, catalog, *language, asJSON)
	case "init-test":
		if fs.NArg() != 1 || *language == "" {
			return errors.New("usage: just maintainer init-test --language NAME --kind KIND [--code CODE] POLICY")
		}
		return initAcceptance(out, root, catalog, *language, fs.Arg(0), code, kind)
	default:
		if fs.NArg() > 1 {
			return errors.New("usage: just maintainer test [--language NAME] [POLICY]")
		}
		return testAcceptance(out, stderr, root, catalog, *language, fs.Arg(0), run)
	}
}

type acceptanceLink struct {
	Policy   string     `json:"policy"`
	Language string     `json:"language"`
	Code     nativeCode `json:"code,omitempty"`
	Index    string     `json:"index,omitempty"`
	Negative string     `json:"negative,omitempty"`
	Positive string     `json:"positive,omitempty"`
	State    string     `json:"state"`
	Problem  string     `json:"problem,omitempty"`
}

func auditAcceptance(out io.Writer, root string, catalog truss.PolicyCatalog, language string, asJSON bool) error {
	links := []acceptanceLink{}
	var problems []error
	for _, id := range slices.Sorted(maps.Keys(catalog.Rules)) {
		rule := catalog.Rules[id]
		for _, lang := range catalog.Languages {
			if language != "" && lang != language {
				continue
			}
			link := acceptanceLink{Policy: id, Language: lang, State: "missing"}
			if !rule.Applies(lang) {
				link.State = "n/a"
			}
			if binding, ok := rule.Implementations[lang]; ok {
				link.Code, link.Index = nativeCode(binding.Code), acceptanceIndexRel(lang)
				link.State = "linked"
				negative, positive, err := checkAcceptance(root, lang, nativeCode(binding.Code))
				if !rule.Applies(lang) || !strings.HasPrefix(binding.Code, lang+".") || strings.TrimSpace(binding.Scope) == "" {
					err = errors.Join(err, errors.New("invalid binding scope, language or applicability"))
				}
				link.Negative, link.Positive = negative, positive
				if err != nil {
					link.State, link.Problem = "broken", err.Error()
					problems = append(problems, fmt.Errorf("%s/%s: %w", id, lang, err))
				}
			}
			links = append(links, link)
		}
	}
	if asJSON {
		encoder := json.NewEncoder(out)
		encoder.SetIndent("", "  ")
		if err := encoder.Encode(struct {
			Schema string           `json:"schema"`
			Links  []acceptanceLink `json:"links"`
		}{"overtruss/acceptance-audit/v1", links}); err != nil {
			return err
		}
	} else {
		w := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
		fmt.Fprintln(w, "Shared control\tLanguage\tAcceptance\tNative code / problem")
		for _, link := range links {
			fmt.Fprintf(w, "%s\t%s\t%s\t%s %s\n", link.Policy, link.Language, link.State, link.Code, link.Problem)
		}
		if err := w.Flush(); err != nil {
			return err
		}
	}
	return errors.Join(problems...)
}

func testAcceptance(out, stderr io.Writer, root string, catalog truss.PolicyCatalog, language, policy string, run commandRunner) error {
	if policy != "" {
		if _, ok := catalog.Rules[policy]; !ok {
			return fmt.Errorf("unknown shared control %q", policy)
		}
	}
	var codes []nativeCode
	for _, id := range slices.Sorted(maps.Keys(catalog.Rules)) {
		if policy != "" && id != policy {
			continue
		}
		for _, lang := range slices.Sorted(maps.Keys(catalog.Rules[id].Implementations)) {
			if language == "" || lang == language {
				binding := catalog.Rules[id].Implementations[lang]
				if _, _, err := checkAcceptance(root, lang, nativeCode(binding.Code)); err != nil {
					return fmt.Errorf("%s/%s: %w", id, lang, err)
				}
				codes = append(codes, nativeCode(binding.Code))
			}
		}
	}
	if len(codes) == 0 {
		return errors.New("no native bindings selected; use just capabilities --missing")
	}
	var failures []error
	for _, code := range codes {
		fmt.Fprintf(out, "Acceptance: %s\n", code)
		if err := run(root, out, stderr, []string{"regression", string(code)}); err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", code, err))
		}
	}
	return errors.Join(failures...)
}
