package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/jrepp/overtruss/truss"
)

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
