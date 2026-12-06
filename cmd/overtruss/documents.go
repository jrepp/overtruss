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
	if slices.Equal(args, []string{"--yaml"}) {
		if err := writeOutput(stdout, []byte(truss.SharedPolicies())); err != nil {
			return outputFailure(stderr, "capabilities", err)
		}
		return 0
	}
	asJSON := slices.Equal(args, []string{"--json"})
	if len(args) != 0 && !asJSON {
		say(stderr, "usage: overtruss capabilities [--json | --yaml]\n")
		return exitCommandError
	}
	catalog, err := truss.ReadPolicyCatalog()
	if err != nil {
		return outputFailure(stderr, "capabilities", err)
	}
	if asJSON {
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
			if _, ok := rule.Implementations[lang]; ok {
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
