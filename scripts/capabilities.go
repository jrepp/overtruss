//go:build ignore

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

func main() {
	if err := capabilitiesCmd(os.Stdout, os.Stderr, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
}

func capabilitiesCmd(stdout, stderr io.Writer, args []string) error {
	fs := flag.NewFlagSet("capabilities", flag.ContinueOnError)
	fs.SetOutput(stderr)
	asYAML := fs.Bool("yaml", false, "print the shipped YAML catalog")
	asJSON := fs.Bool("json", false, "print JSON")
	missing := fs.Bool("missing", false, "list applicable shared checks without a native binding")
	language := fs.String("language", "", "limit the missing-check report to one language")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 || (*asYAML && (*missing || *asJSON)) || (*language != "" && !*missing) {
		return fmt.Errorf("usage: just capabilities [--json | --yaml] | --missing [--language NAME] [--json]")
	}
	if *asYAML {
		_, err := io.WriteString(stdout, truss.SharedPolicies())
		return err
	}
	catalog, err := truss.ReadPolicyCatalog()
	if err != nil {
		return err
	}
	if *missing {
		if *language != "" && !slices.Contains(catalog.Languages, *language) {
			return fmt.Errorf("unknown language %q (available: %s)", *language, strings.Join(catalog.Languages, ", "))
		}
		return writeMissingChecks(stdout, catalog, *language, *asJSON)
	}
	if *asJSON {
		encoder := json.NewEncoder(stdout)
		encoder.SetIndent("", "  ")
		return encoder.Encode(catalog)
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
		return err
	}
	return w.Flush()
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
