package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/jrepp/overtruss/truss"
)

func capabilitiesCmd(stdout, stderr io.Writer, args []string) int {
	fs := flag.NewFlagSet("capabilities", flag.ContinueOnError)
	fs.SetOutput(stderr)
	asYAML := fs.Bool("yaml", false, "print the shipped YAML catalog")
	asJSON := fs.Bool("json", false, "print JSON")
	missing := fs.Bool("missing", false, "list applicable shared checks without a native binding")
	language := fs.String("language", "", "limit the missing-check report to one language")
	if err := fs.Parse(args); err != nil {
		return exitCommandError
	}
	if fs.NArg() != 0 || (*asYAML && (*missing || *asJSON)) || (*language != "" && !*missing) {
		say(stderr, "usage: overtruss capabilities [--json | --yaml] | --missing [--language NAME] [--json]\n")
		return exitCommandError
	}
	if *asYAML {
		if err := writeOutput(stdout, []byte(truss.SharedPolicies())); err != nil {
			return outputFailure(stderr, "capabilities", err)
		}
		return 0
	}
	catalog, err := truss.ReadPolicyCatalog()
	if err != nil {
		return outputFailure(stderr, "capabilities", err)
	}
	if *missing {
		if *language != "" && !slices.Contains(catalog.Languages, *language) {
			say(stderr, "unknown language %q; choose from %s\n", *language, strings.Join(catalog.Languages, ", "))
			return exitCommandError
		}
		if err := writeMissingChecks(stdout, catalog, *language, *asJSON); err != nil {
			return outputFailure(stderr, "capabilities", err)
		}
		return 0
	}
	if *asJSON {
		encoder := json.NewEncoder(stdout)
		encoder.SetIndent("", "  ")
		if err := encoder.Encode(catalog); err != nil {
			return outputFailure(stderr, "capabilities", err)
		}
		return 0
	}
	var matrix strings.Builder
	matrix.WriteString("Shared policy\t" + strings.Join(catalog.Languages, "\t") + "\tWorkload budget\n")
	for _, id := range slices.Sorted(maps.Keys(catalog.Rules)) {
		rule := catalog.Rules[id]
		row := []string{id}
		for _, lang := range catalog.Languages {
			cell := "—"
			if !rule.Applies(lang) {
				cell = "n/a"
			} else if _, ok := rule.Implementations[lang]; ok {
				cell = "yes"
			}
			row = append(row, cell)
		}
		budget := "—"
		if w := rule.Performance; w != nil {
			budget = fmt.Sprintf("%d files / %ds", w.Files, w.MaxSeconds)
		}
		matrix.WriteString(strings.Join(append(row, budget), "\t") + "\n")
	}
	w := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
	if _, err := io.WriteString(w, matrix.String()); err != nil {
		return outputFailure(stderr, "capabilities", err)
	}
	if err := w.Flush(); err != nil {
		return outputFailure(stderr, "capabilities", err)
	}
	return 0
}

func writeMissingChecks(w io.Writer, catalog truss.PolicyCatalog, language string, asJSON bool) error {
	languages := catalog.Languages
	if language != "" {
		languages = []string{language}
	}
	ids := slices.Sorted(maps.Keys(catalog.Rules))
	missing := make(map[string][]string, len(languages))
	for _, lang := range languages {
		missing[lang] = []string{}
		for _, id := range ids {
			rule := catalog.Rules[id]
			if _, bound := rule.Implementations[lang]; rule.Applies(lang) && !bound {
				missing[lang] = append(missing[lang], id)
			}
		}
	}
	if asJSON {
		out := struct {
			Schema  string              `json:"schema"`
			Missing map[string][]string `json:"missing"`
		}{"overtruss/missing-checks/v1", missing}
		encoder := json.NewEncoder(w)
		encoder.SetIndent("", "  ")
		return encoder.Encode(out)
	}
	var report strings.Builder
	for _, lang := range languages {
		fmt.Fprintf(&report, "%s (%d missing)\n", lang, len(missing[lang]))
		for _, id := range missing[lang] {
			fmt.Fprintf(&report, "  %s\n", id)
		}
	}
	_, err := io.WriteString(w, report.String())
	return err
}

func bootstrapCmd(stdout, stderr io.Writer, args []string) int {
	if len(args) != 0 {
		say(stderr, "usage: overtruss llms\n")
		return exitCommandError
	}
	if err := writeOutput(stdout, []byte(truss.Bootstrap())); err != nil {
		return outputFailure(stderr, "llms", err)
	}
	return 0
}

// manualCmd writes the truss manual carried by the binary.
func manualCmd(stdout, stderr io.Writer, args []string) int {
	fs := flag.NewFlagSet("manual", flag.ContinueOnError)
	out := fs.String("out", "", "write the page here (default: stdout)")
	if err := fs.Parse(args); err != nil {
		return exitCommandError
	}
	if fs.NArg() != 0 {
		return fail(fmt.Errorf("unexpected arguments: %s", strings.Join(fs.Args(), " ")))
	}
	if *out == "" {
		if err := writeOutput(stdout, truss.Manual()); err != nil {
			return outputFailure(stderr, "manual", err)
		}
		return 0
	}
	if err := os.WriteFile(*out, truss.Manual(), privateFileMode); err != nil {
		return fail(fmt.Errorf("write the manual: %w", err))
	}
	fmt.Printf("overtruss: manual written to %s\n", *out)
	return 0
}
