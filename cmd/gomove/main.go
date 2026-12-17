// Command gomove applies supported package moves from an OverTruss architecture plan.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"

	"github.com/spf13/afero"

	"github.com/jrepp/overtruss/go/arch"
	"github.com/jrepp/overtruss/internal/moveanalysis"
)

// version is set at build time via -ldflags "-X main.version=vX.Y.Z".
var version string

func gomoveVersion() string {
	if version != "" {
		return version
	}
	if info, ok := debug.ReadBuildInfo(); ok {
		mod := &info.Main
		if mod.Replace != nil {
			mod = mod.Replace
		}
		if mod.Version != "" {
			return mod.Version
		}
	}
	return "(devel)"
}

// exitError is the CLI status for a usage, input, or execution error.
const exitError = 2

func main() {
	if len(os.Args) == 2 && (os.Args[1] == "version" || os.Args[1] == "--version") {
		fmt.Printf("gomove %s\n", gomoveVersion())
		return
	}
	flags := flag.NewFlagSet("gomove", flag.ContinueOnError)
	root := flags.String("root", ".", "Go module root")
	force := flags.Bool("force", false, "apply moves flagged review:true")
	analyze := flags.Bool("analyze", false, "report boundary crossings for comma-separated module-relative files")
	if err := flags.Parse(os.Args[1:]); err != nil {
		os.Exit(exitError)
	}
	if flags.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "usage: gomove [--root DIR] [--force] PLAN.json | gomove [--root DIR] --analyze FILE[,FILE...]")
		os.Exit(exitError)
	}
	absRoot, err := filepath.Abs(*root)
	if err != nil {
		fmt.Fprintln(os.Stderr, "gomove:", err)
		os.Exit(exitError)
	}
	if *analyze {
		report, err := moveanalysis.Analyze(absRoot, strings.Split(flags.Arg(0), ","))
		if err != nil {
			fmt.Fprintln(os.Stderr, "gomove:", err)
			os.Exit(exitError)
		}
		report.WriteReport(os.Stdout)
		return
	}
	plan, err := readPlan(flags.Arg(0))
	if err != nil {
		fmt.Fprintln(os.Stderr, "gomove:", err)
		os.Exit(exitError)
	}
	notes, err := applyPlan(afero.NewOsFs(), absRoot, plan, *force)
	for _, note := range notes {
		fmt.Println(note)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "gomove:", err)
		os.Exit(exitError)
	}
	fmt.Println("next: overtruss graph && overtruss check")
}

// readPlan reads and validates a plan artifact.
func readPlan(path string) (*arch.Plan, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read plan: %w", err)
	}
	var plan arch.Plan
	if err := json.Unmarshal(data, &plan); err != nil {
		return nil, fmt.Errorf("parse plan: %w", err)
	}
	if plan.Schema != arch.SchemaPlan {
		return nil, fmt.Errorf("plan schema %q, want %q", plan.Schema, arch.SchemaPlan)
	}
	return &plan, nil
}
