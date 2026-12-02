package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/jrepp/overtruss/go/arch"
	"github.com/jrepp/overtruss/go/scan"
)

// architectureCmd dispatches the architecture subcommands.
func architectureCmd(stdout, stderr io.Writer, args []string) int {
	if len(args) == 0 {
		say(stderr, "usage: overtruss architecture init|validate [--root DIR]\n")
		return exitCommandError
	}
	switch args[0] {
	case "init":
		return architectureInit(stdout, stderr, args[1:])
	case "validate":
		return architectureValidate(stdout, stderr, args[1:])
	default:
		say(stderr, "overtruss architecture: unknown subcommand %q\n", args[0])
		say(stderr, "usage: overtruss architecture init|validate [--root DIR]\n")
		return exitCommandError
	}
}

// architectureInit writes the current graph snapshot and seeds a target that
// matches it, so a module adopts the architecture pipeline with zero drift.
func architectureInit(stdout, stderr io.Writer, args []string) int {
	flags := flag.NewFlagSet("architecture init", flag.ContinueOnError)
	flags.SetOutput(stderr)
	root := flags.String("root", ".", "Go module root")
	if err := flags.Parse(args); err != nil {
		return exitCommandError
	}
	if flags.NArg() != 0 {
		say(stderr, "usage: overtruss architecture init [--root DIR]\n")
		return exitCommandError
	}
	tree, err := scan.Scan(*root, scanCachePath(*root))
	if err != nil {
		return fail(fmt.Errorf("architecture init: %w", err))
	}
	if tree.Module == "" {
		return fail(errors.New("architecture init needs a Go module root with a readable module declaration"))
	}
	graph := tree.DependencyGraph()
	dir := filepath.Join(*root, filepath.FromSlash(architectureDir))
	if err := os.MkdirAll(dir, privateDirMode); err != nil {
		return fail(fmt.Errorf("create architecture directory: %w", err))
	}
	graphPath := filepath.Join(*root, filepath.FromSlash(architectureGraph))
	if err := writeGraphSnapshot(graphPath, graph); err != nil {
		return fail(err)
	}
	targetPath := filepath.Join(*root, filepath.FromSlash(architectureTarget))
	seeded, err := writeTargetSeed(targetPath, graph)
	if err != nil {
		return fail(err)
	}
	if seeded {
		say(stdout, "overtruss: wrote truss/graph.json and seeded truss/architecture.yml\n")
	} else {
		say(stdout, "overtruss: wrote truss/graph.json; truss/architecture.yml already exists and was left unchanged\n")
	}
	return 0
}

// architectureValidate reads the target and reports every soundness violation,
// exiting 0 when it is sound, 1 when it is not, and 2 on an error.
func architectureValidate(stdout, stderr io.Writer, args []string) int {
	flags := flag.NewFlagSet("architecture validate", flag.ContinueOnError)
	flags.SetOutput(stderr)
	root := flags.String("root", ".", "Go module root")
	if err := flags.Parse(args); err != nil {
		return exitCommandError
	}
	if flags.NArg() != 0 {
		say(stderr, "usage: overtruss architecture validate [--root DIR]\n")
		return exitCommandError
	}
	data, err := os.ReadFile(filepath.Join(*root, filepath.FromSlash(architectureTarget)))
	if err != nil {
		return fail(fmt.Errorf("architecture validate: %w", err))
	}
	target, err := arch.Parse(data)
	if err != nil {
		return fail(err)
	}
	violations := target.Validate()
	if len(violations) == 0 {
		say(stdout, "overtruss: architecture target is sound\n")
		return 0
	}
	for _, violation := range violations {
		say(stdout, "%s\n", violation)
	}
	return 1
}

// writeGraphSnapshot writes the current graph over any existing snapshot: it is
// derived data, so the newest scan wins.
func writeGraphSnapshot(file string, graph scan.DependencyGraph) error {
	var buf bytes.Buffer
	if err := arch.WriteGraph(&buf, graph); err != nil {
		return err
	}
	return os.WriteFile(file, buf.Bytes(), privateFileMode)
}

// writeTargetSeed writes a target that matches the graph when none exists yet
// and leaves an existing target untouched, because it is edited by hand.
func writeTargetSeed(file string, graph scan.DependencyGraph) (bool, error) {
	var buf bytes.Buffer
	if err := arch.FromGraph(graph).Encode(&buf); err != nil {
		return false, err
	}
	f, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_EXCL, privateFileMode)
	if errors.Is(err, os.ErrExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if _, err := f.Write(buf.Bytes()); err != nil {
		_ = f.Close()
		_ = os.Remove(file)
		return false, err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(file)
		return false, err
	}
	return true, nil
}
