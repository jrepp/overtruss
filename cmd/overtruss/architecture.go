package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/jrepp/overtruss/go/arch"
	"github.com/jrepp/overtruss/go/scan"
	"github.com/jrepp/overtruss/internal/engine"
	"github.com/pelletier/go-toml/v2"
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

// architectureCmd dispatches the architecture subcommands.
func architectureCmd(stdout, stderr io.Writer, args []string) int {
	if len(args) == 0 {
		say(stderr, "usage: overtruss architecture init|validate|plan [--root DIR]\n")
		return exitCommandError
	}
	switch args[0] {
	case "init":
		return architectureInit(stdout, stderr, args[1:])
	case "validate":
		return architectureValidate(stdout, stderr, args[1:])
	case "plan":
		return architecturePlan(stdout, stderr, args[1:])
	default:
		say(stderr, "overtruss architecture: unknown subcommand %q\n", args[0])
		say(stderr, "usage: overtruss architecture init|validate|plan [--root DIR]\n")
		return exitCommandError
	}
}

// architectureInit writes the current graph snapshot and seeds a target that
// matches it, so a Go module or Cargo workspace adopts the architecture
// pipeline with zero drift.
func architectureInit(stdout, stderr io.Writer, args []string) int {
	flags := flag.NewFlagSet("architecture init", flag.ContinueOnError)
	flags.SetOutput(stderr)
	root := flags.String("root", ".", "Go module or Cargo workspace root")
	if err := flags.Parse(args); err != nil {
		return exitCommandError
	}
	if flags.NArg() != 0 {
		say(stderr, "usage: overtruss architecture init [--root DIR]\n")
		return exitCommandError
	}
	hasGo := fileExists(filepath.Join(*root, moduleManifestFile))
	cargoKind, cargoErr := inspectCargoRoot(*root)
	if cargoErr != nil && !hasGo {
		return fail(fmt.Errorf("architecture init: parse %s at %s: %w", cargoManifestFile, *root, cargoErr))
	}
	hasCargoWorkspace := cargoKind == cargoRootWorkspace
	if !hasGo && !hasCargoWorkspace {
		if cargoKind == cargoRootPackage {
			return fail(fmt.Errorf("architecture init requires a Go module or a Cargo workspace ([workspace] in %s) at %s%s", cargoManifestFile, *root, cargoPackageNotice()))
		}
		return fail(fmt.Errorf("architecture init requires a Go module (%s) or Cargo workspace (%s) at %s", moduleManifestFile, cargoManifestFile, *root))
	}
	if hasGo {
		if code := seedGoModuleArchitecture(stdout, *root); code != 0 {
			return code
		}
	}
	if hasCargoWorkspace {
		seeded, err := seedCargoWorkspaceArchitecture(*root)
		if err != nil {
			return fail(fmt.Errorf("architecture init: %w", err))
		}
		if seeded {
			say(stdout, "overtruss: seeded [[workspace.metadata.overtruss.architecture.layers]] in Cargo.toml\n")
		} else {
			say(stdout, "overtruss: Cargo.toml already declares [workspace.metadata.overtruss.architecture] and was left unchanged\n")
		}
	}
	return 0
}

func seedGoModuleArchitecture(stdout io.Writer, root string) int {
	tree, err := scan.Scan(root, scanCachePath(root))
	if err != nil {
		return fail(fmt.Errorf("architecture init: %w", err))
	}
	if tree.Module == "" {
		return fail(errors.New("architecture init needs a Go module root with a readable module declaration"))
	}
	graph := tree.DependencyGraph()
	dir := filepath.Join(root, filepath.FromSlash(architectureDir))
	if err := os.MkdirAll(dir, privateDirMode); err != nil {
		return fail(fmt.Errorf("create architecture directory: %w", err))
	}
	graphPath := filepath.Join(root, filepath.FromSlash(architectureGraph))
	if err := writeGraphSnapshot(graphPath, graph); err != nil {
		return fail(err)
	}
	targetPath := filepath.Join(root, filepath.FromSlash(architectureTarget))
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

func seedCargoWorkspaceArchitecture(root string) (bool, error) {
	manifestPath := filepath.Join(root, cargoManifestFile)
	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		return false, err
	}
	var doc cargoManifestDoc
	if err := toml.Unmarshal(raw, &doc); err != nil {
		return false, err
	}
	if doc.Workspace == nil {
		return false, fmt.Errorf("%s has no [workspace] table", manifestPath)
	}
	if hasCargoArchitectureMetadata(doc.Workspace.Metadata) {
		return false, nil
	}
	units, err := discoverCargoWorkspaceUnits(root, doc)
	if err != nil {
		return false, err
	}
	quotedUnits := make([]string, len(units))
	for i, unit := range units {
		quotedUnits[i] = fmt.Sprintf("%q", unit)
	}
	var updated strings.Builder
	trimmed := strings.TrimRight(string(raw), "\r\n")
	updated.WriteString(trimmed)
	updated.WriteString("\n\n# Seeded by `overtruss architecture init`; split units from outermost to innermost layers.\n")
	updated.WriteString("[[workspace.metadata.overtruss.architecture.layers]]\n")
	updated.WriteString("name = \"workspace\"\n")
	fmt.Fprintf(&updated, "units = [%s]\n", strings.Join(quotedUnits, ", "))
	encoded := []byte(updated.String())
	var verify map[string]any
	if err := toml.Unmarshal(encoded, &verify); err != nil {
		return false, fmt.Errorf("encode Cargo architecture metadata: %w", err)
	}
	if err := os.WriteFile(manifestPath, encoded, generatedRegistryMode); err != nil {
		return false, err
	}
	return true, nil
}

func hasCargoArchitectureMetadata(metadata map[string]any) bool {
	if metadata == nil {
		return false
	}
	overtrussMeta, ok := metadata["overtruss"].(map[string]any)
	if !ok {
		return false
	}
	_, declared := overtrussMeta["architecture"]
	return declared
}

func discoverCargoWorkspaceUnits(root string, doc cargoManifestDoc) ([]string, error) {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	excluded := map[string]bool{}
	if doc.Workspace != nil {
		for _, ex := range doc.Workspace.Exclude {
			excluded[filepath.Clean(filepath.Join(absRoot, filepath.FromSlash(ex)))] = true
		}
	}
	seen := map[string]bool{}
	addManifestUnits := func(memberDir string, m cargoManifestDoc) {
		for _, u := range cargoManifestUnits(memberDir, m) {
			seen[u] = true
		}
	}
	if doc.Package != nil && doc.Package.Name != "" {
		addManifestUnits(absRoot, doc)
	}
	if doc.Workspace != nil {
		for _, pattern := range doc.Workspace.Members {
			matches, globErr := filepath.Glob(filepath.Join(absRoot, filepath.FromSlash(pattern)))
			if globErr != nil {
				return nil, globErr
			}
			sort.Strings(matches)
			for _, memberDir := range matches {
				cleanDir := filepath.Clean(memberDir)
				if excluded[cleanDir] {
					continue
				}
				memberRaw, readErr := os.ReadFile(filepath.Join(cleanDir, cargoManifestFile))
				if readErr != nil {
					continue
				}
				var memberDoc cargoManifestDoc
				if toml.Unmarshal(memberRaw, &memberDoc) == nil {
					addManifestUnits(cleanDir, memberDoc)
				}
			}
		}
	}
	units := make([]string, 0, len(seen))
	for unit := range seen {
		units = append(units, unit)
	}
	sort.Strings(units)
	return units, nil
}

func cargoManifestUnits(dir string, m cargoManifestDoc) []string {
	var units []string
	normalize := func(name string) string {
		return strings.ReplaceAll(strings.TrimSpace(name), "-", "_")
	}
	hasDefaultLib := fileExists(filepath.Join(dir, "src", "lib.rs")) || fileExists(filepath.Join(dir, "lib.rs"))
	switch {
	case m.Lib != nil && m.Lib.Name != "":
		units = append(units, normalize(m.Lib.Name))
	case m.Package != nil && m.Package.Name != "" && (m.Lib != nil || len(m.Bin) == 0 || hasDefaultLib):
		units = append(units, normalize(m.Package.Name))
	}
	for _, b := range m.Bin {
		name := b.Name
		if name == "" && m.Package != nil {
			name = m.Package.Name
		}
		if name != "" {
			units = append(units, normalize(name))
		}
	}
	return units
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

// architecturePlan diffs the live graph against the target, writes the plan
// artifact, and prints a human report.
func architecturePlan(stdout, stderr io.Writer, args []string) int {
	flags := flag.NewFlagSet("architecture plan", flag.ContinueOnError)
	flags.SetOutput(stderr)
	root := flags.String("root", ".", "Go module root")
	out := flags.String("out", ".overtruss/architecture-plan.json", "write the plan JSON here, relative to the module root")
	if err := flags.Parse(args); err != nil {
		return exitCommandError
	}
	if flags.NArg() != 0 {
		say(stderr, "usage: overtruss architecture plan [--root DIR] [--out FILE]\n")
		return exitCommandError
	}
	tree, err := scan.Scan(*root, scanCachePath(*root))
	if err != nil {
		return fail(fmt.Errorf("architecture plan: %w", err))
	}
	if tree.Module == "" {
		return fail(errors.New("architecture plan needs a Go module root with a readable module declaration"))
	}
	target, err := readTarget(*root)
	if err != nil {
		return fail(err)
	}
	if violations := target.Validate(); len(violations) > 0 {
		for _, violation := range violations {
			say(stderr, "architecture plan: %s\n", violation)
		}
		return exitCommandError
	}
	graph := tree.DependencyGraph()
	if graph.Module != target.Module {
		return fail(fmt.Errorf("architecture plan: target module %q does not match graph module %q", target.Module, graph.Module))
	}
	plan := arch.PlanGraph(graph, target)
	var buf bytes.Buffer
	if err := plan.Write(&buf); err != nil {
		return fail(err)
	}
	path := filepath.Join(*root, filepath.FromSlash(*out))
	if err := os.MkdirAll(filepath.Dir(path), privateDirMode); err != nil {
		return fail(fmt.Errorf("create plan directory: %w", err))
	}
	if err := os.WriteFile(path, buf.Bytes(), privateFileMode); err != nil {
		return fail(fmt.Errorf("write architecture plan: %w", err))
	}
	printArchitecturePlan(stdout, plan)
	return 0
}

// readTarget reads and parses the target from the module root.
func readTarget(root string) (*arch.Target, error) {
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(architectureTarget)))
	if err != nil {
		return nil, fmt.Errorf("read architecture target: %w", err)
	}
	return arch.Parse(data)
}

// printArchitecturePlan writes the human report for a plan.
func printArchitecturePlan(stdout io.Writer, plan *arch.Plan) {
	if len(plan.Moves) == 0 {
		say(stdout, "overtruss: the current graph already matches the target\n")
		return
	}
	say(stdout, "overtruss: %d moves to converge toward truss/architecture.yml\n", len(plan.Moves))
	for _, move := range plan.Moves {
		switch move.Kind {
		case arch.KindRemoveEdge:
			say(stdout, "  remove-edge     %s -> %s (safe decoupling)\n", move.From, move.To)
		case arch.KindAddEdge:
			say(stdout, "  add-edge        %s -> %s (needs review)\n", move.From, move.To)
		case arch.KindCreatePackage:
			if move.Layer != "" {
				say(stdout, "  create-package  %s (layer %s)\n", move.Dir, move.Layer)
			} else {
				say(stdout, "  create-package  %s\n", move.Dir)
			}
		case arch.KindMovePackage:
			say(stdout, "  move-package    %s -> %s\n", move.From, move.To)
		case arch.KindSplitPackage:
			say(stdout, "  split-package   %s\n", move.From)
		case arch.KindMergePackage:
			if move.Into != "" {
				say(stdout, "  merge-package   %s into %s\n", move.From, move.Into)
			} else {
				say(stdout, "  merge-package   %s (destination unassigned)\n", move.From)
			}
		default:
			say(stdout, "  %s\n", move.Kind)
		}
	}
}

// errNoTarget reports that truss/architecture.yml is absent, so a caller can
// fall back to the baseline file.
var errNoTarget = errors.New("no architecture target")

// targetEdgeAllowlist reads the target's declared edges as a baseline
// allowlist, returning errNoTarget when no target file exists.
func targetEdgeAllowlist(root string) (engine.Baseline, error) {
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(architectureTarget)))
	if errors.Is(err, os.ErrNotExist) {
		return nil, errNoTarget
	}
	if err != nil {
		return nil, err
	}
	return parseTargetEdgeAllowlist(data)
}

func parseTargetEdgeAllowlist(data []byte) (engine.Baseline, error) {
	target, err := arch.Parse(data)
	if err != nil {
		return nil, err
	}
	base := engine.Baseline{}
	for _, edge := range target.Edges {
		base[edge.From+" -> "+edge.To] = 1
	}
	return base, nil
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

// errLayerRuleUnavailable marks a layer-edges measurement that cannot run
// because the target or its layer rule is missing or unsound, so the truss
// reports not-run instead of passing.
var errLayerRuleUnavailable = errors.New("layer-edges cannot run")

// errNoLayerRule marks a repository that declares no layer rule at all: no
// target, or a target with neither layers nor may_import. An audit leaves the
// truss out; an enforced point still fails closed.
var errNoLayerRule = errors.New("no layer rule is declared")

// readLayerPolicy reads the target as the layer policy of the layer-edges
// check: it must exist, declare a layer rule, and that rule must be sound.
func readLayerPolicy(root string) (*arch.Target, error) {
	target, err := readTarget(root)
	if errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("%w: %w: %w", errLayerRuleUnavailable, errNoLayerRule, err)
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errLayerRuleUnavailable, err)
	}
	if !target.HasLayerRule() {
		return nil, fmt.Errorf("%w: %w: %s declares neither layers nor may_import", errLayerRuleUnavailable, errNoLayerRule, architectureTarget)
	}
	if problems := target.LayerProblems(); len(problems) > 0 {
		return nil, fmt.Errorf("%w: unsound layer rule in %s: %s", errLayerRuleUnavailable, architectureTarget, strings.Join(problems, "; "))
	}
	return target, nil
}

// measureScan runs one scan control over the tree and returns its counts and
// reader-facing rows. layer-edges is judged against the target under root;
// every other check needs only the tree.
func measureScan(root string, tree *scan.Tree, control engine.Control) (map[string]int, []scan.Finding, error) {
	if control.Check == scan.CheckLayerEdges {
		policy, err := readLayerPolicy(root)
		if err != nil {
			return nil, nil, err
		}
		edges := tree.LayerEdges(policy, control.Include)
		return scan.LayerEdgeCounts(edges), scan.LayerEdgeFindings(edges), nil
	}
	counts, err := tree.CountWithLimits(control.Check, control.Include, control.Limits)
	if err != nil {
		return nil, nil, err
	}
	lines, err := tree.FindingsWithLimits(control.Check, control.Include, control.Limits)
	if err != nil {
		return nil, nil, err
	}
	return counts, lines, nil
}

// withoutLayerRule maps each layer-edges truss to why an audit leaves it out
// when the repository declares no layer rule. There is nothing to measure
// against, so the inventory is not incomplete; an unsound rule is not
// excluded and reports not-run.
func withoutLayerRule(root string, reg *engine.Registry, exclude map[engine.Code]string) map[engine.Code]string {
	for i := range reg.Trusses {
		p := &reg.Trusses[i]
		if p.Control.Tool != engine.ToolScan || p.Control.Check != scan.CheckLayerEdges || p.Planned != "" {
			continue
		}
		if _, err := readLayerPolicy(root); !errors.Is(err, errNoLayerRule) {
			return exclude
		}
		if exclude == nil {
			exclude = map[engine.Code]string{}
		}
		exclude[p.ID] = "it needs a layer rule: declare layers or may_import in " + architectureTarget
	}
	return exclude
}
