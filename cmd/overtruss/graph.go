package main

import (
	"encoding/json"
	"flag"
	"io"

	"github.com/jrepp/overtruss/go/scan"
)

func graphCmd(stdout, stderr io.Writer, args []string) int {
	flags := flag.NewFlagSet("graph", flag.ContinueOnError)
	flags.SetOutput(stderr)
	root := flags.String("root", ".", "Go module root")
	if err := flags.Parse(args); err != nil {
		return exitCommandError
	}
	if flags.NArg() != 0 {
		say(stderr, "usage: overtruss graph [--root DIR]\n")
		return exitCommandError
	}
	tree, err := scan.Scan(*root, scanCachePath(*root))
	if err != nil {
		say(stderr, "overtruss graph: %v\n", err)
		return exitCommandError
	}
	if tree.Module == "" {
		say(stderr, "overtruss graph needs a Go module root with a readable module declaration\n")
		return exitCommandError
	}
	if err := json.NewEncoder(stdout).Encode(tree.DependencyGraph()); err != nil {
		return outputFailure(stderr, "graph", err)
	}
	return 0
}
