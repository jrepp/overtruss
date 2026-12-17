package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/jrepp/overtruss/internal/apicontract"
	"github.com/jrepp/overtruss/internal/engine"
)

const defaultCommandTimeoutSeconds = 60

const contractPolicyDefault = "truss/contracts.yml"

// contractCmd dispatches the `overtruss contract` subcommands (inspect, extract, validate, check).
func contractCmd(out, errOut io.Writer, args []string) int {
	if len(args) == 0 {
		say(errOut, "overtruss contract: expected subcommand (inspect, extract, validate, or check)\n")
		return exitCommandError
	}
	switch args[0] {
	case "inspect":
		return contractInspectCmd(out, errOut, args[1:])
	case "extract":
		return contractExtractCmd(out, errOut, args[1:])
	case "validate":
		return contractValidateCmd(out, errOut, args[1:])
	case "check":
		return contractCheckCmd(out, errOut, args[1:])
	default:
		say(errOut, "overtruss contract: unknown subcommand %q (expected inspect, extract, validate, or check)\n", args[0])
		return exitCommandError
	}
}

func contractExtractCmd(out, errOut io.Writer, args []string) int {
	fs := flag.NewFlagSet("contract extract", flag.ContinueOnError)
	fs.SetOutput(errOut)
	goDir := fs.String("go", "", "directory containing Go HTTP service sources")
	serviceID := fs.String("service", "", "service ID for extracted operations")
	if err := fs.Parse(args); err != nil {
		return exitCommandError
	}
	if *goDir == "" {
		say(errOut, "overtruss contract extract: --go DIR is required\n")
		return exitCommandError
	}
	svc, err := apicontract.ExtractGoRoutes(*goDir, apicontract.ServiceID(*serviceID))
	if err != nil {
		say(errOut, "overtruss contract extract: %v\n", err)
		return exitCommandError
	}
	bundle := apicontract.Bundle{
		Schema:   apicontract.ContractSchema,
		Services: []apicontract.Service{svc},
	}
	enc := json.NewEncoder(out)
	enc.SetIndent("", "  ")
	if err := enc.Encode(bundle); err != nil {
		say(errOut, "overtruss contract extract: encode output: %v\n", err)
		return exitCommandError
	}
	return 0
}

func contractValidateCmd(out, errOut io.Writer, args []string) int {
	fs := flag.NewFlagSet("contract validate", flag.ContinueOnError)
	fs.SetOutput(errOut)
	root := fs.String("root", ".", "repository root for resolving policy path")
	policyPath := fs.String("policy", contractPolicyDefault, "path to contracts policy YAML")
	if err := fs.Parse(args); err != nil {
		return exitCommandError
	}
	resolvedPolicy := *policyPath
	if !filepath.IsAbs(resolvedPolicy) && *root != "" && *root != "." {
		resolvedPolicy = filepath.Join(*root, resolvedPolicy)
	}
	policy, err := apicontract.ParsePolicyFile(resolvedPolicy)
	if err != nil {
		say(errOut, "overtruss contract validate: %v\n", err)
		return 1
	}
	say(out, "overtruss contract: policy is sound (%d scopes, %d services, %d interaction rules)\n",
		len(policy.Scopes), len(policy.Services), len(policy.Interactions))
	return 0
}

func contractInspectCmd(out, errOut io.Writer, args []string) int {
	fs := flag.NewFlagSet("contract inspect", flag.ContinueOnError)
	fs.SetOutput(errOut)
	specPath := fs.String("spec", "", "path to OpenAPI 3, Swagger 2, or Smithy 2 JSON AST spec")
	format := fs.String("format", "", "optional spec format override (openapi-3, swagger-2, smithy-ast-2)")
	serviceID := fs.String("service", "", "optional service ID override")
	if err := fs.Parse(args); err != nil {
		return exitCommandError
	}
	if *specPath == "" {
		say(errOut, "overtruss contract inspect: --spec is required\n")
		return exitCommandError
	}
	svc, err := apicontract.LoadSpecFile(*specPath, apicontract.SpecFormat(*format), apicontract.ServiceID(*serviceID))
	if err != nil {
		say(errOut, "overtruss contract inspect: %v\n", err)
		return exitCommandError
	}
	bundle := apicontract.Bundle{
		Schema:   apicontract.ContractSchema,
		Services: []apicontract.Service{svc},
	}
	enc := json.NewEncoder(out)
	enc.SetIndent("", "  ")
	if err := enc.Encode(bundle); err != nil {
		say(errOut, "overtruss contract inspect: encode output: %v\n", err)
		return exitCommandError
	}
	return 0
}

type stringListFlag []string

func (s *stringListFlag) String() string { return strings.Join(*s, ",") }

func (s *stringListFlag) Set(v string) error {
	*s = append(*s, v)
	return nil
}

func contractCheckCmd(out, errOut io.Writer, args []string) int {
	fs := flag.NewFlagSet("contract check", flag.ContinueOnError)
	fs.SetOutput(errOut)
	root := fs.String("root", ".", "repository root for resolving spec paths")
	policyPath := fs.String("policy", contractPolicyDefault, "path to contracts policy YAML")
	jsonOut := fs.Bool("json", false, "emit truss-result/v1 JSON artifact")
	var obsFiles stringListFlag
	var provFiles stringListFlag
	fs.Var(&obsFiles, "observations", "path to an overtruss/api-contract/v1 observations JSON file (repeatable)")
	fs.Var(&provFiles, "providers", "path to an overtruss/api-contract/v1 extracted provider routes JSON file (repeatable)")
	if err := fs.Parse(args); err != nil {
		return exitCommandError
	}

	resolvedPolicy := *policyPath
	if !filepath.IsAbs(resolvedPolicy) && *root != "" && *root != "." {
		resolvedPolicy = filepath.Join(*root, resolvedPolicy)
	}
	policy, err := apicontract.ParsePolicyFile(resolvedPolicy)
	if err != nil {
		say(errOut, "overtruss contract check: %v\n", err)
		return exitCommandError
	}
	observations, err := loadContractObservations(obsFiles)
	if err != nil {
		say(errOut, "overtruss contract check: %v\n", err)
		return exitCommandError
	}
	providers, err := loadContractProviders(provFiles)
	if err != nil {
		say(errOut, "overtruss contract check: %v\n", err)
		return exitCommandError
	}
	eval, err := apicontract.Evaluate(*root, policy, observations, providers)
	if err != nil {
		say(errOut, "overtruss contract check: %v\n", err)
		return exitCommandError
	}

	if *jsonOut {
		res := contractResultArtifact(eval)
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		if err := enc.Encode(res); err != nil {
			say(errOut, "overtruss contract check: encode result: %v\n", err)
			return exitCommandError
		}
	} else {
		for _, f := range eval.Findings {
			say(out, "%s:%d %s %s\n", f.File, f.Line, f.Rule, f.Message)
		}
		say(out, "overtruss contract: %d services, %d observations, %d findings\n",
			len(eval.Services), len(observations), len(eval.Findings))
	}
	if len(eval.Findings) > 0 {
		return 1
	}
	return 0
}

func loadContractObservations(paths []string) ([]apicontract.Observation, error) {
	var all []apicontract.Observation
	for _, p := range paths {
		data, err := os.ReadFile(p)
		if err != nil {
			return nil, fmt.Errorf("read observations %s: %w", p, err)
		}
		bundle, err := apicontract.ParseBundle(data)
		if err != nil {
			return nil, fmt.Errorf("parse observations %s: %w", p, err)
		}
		all = append(all, bundle.Observations...)
	}
	return all, nil
}

func loadContractProviders(paths []string) ([]apicontract.Service, error) {
	var all []apicontract.Service
	for _, p := range paths {
		data, err := os.ReadFile(p)
		if err != nil {
			return nil, fmt.Errorf("read providers %s: %w", p, err)
		}
		bundle, err := apicontract.ParseBundle(data)
		if err != nil {
			return nil, fmt.Errorf("parse providers %s: %w", p, err)
		}
		all = append(all, bundle.Services...)
	}
	return all, nil
}

func contractResultArtifact(eval apicontract.Evaluation) engine.Result {
	rules := []string{
		apicontract.RuleAllowedCallers,
		apicontract.RuleFrontDoorOnly,
		apicontract.RuleInteractionScope,
		apicontract.RuleRouteParity,
		apicontract.RuleShadowRoutes,
	}
	byRule := map[string][]apicontract.Finding{}
	for _, f := range eval.Findings {
		byRule[f.Rule] = append(byRule[f.Rule], f)
	}
	outcomes := make([]engine.TrussOutcome, 0, len(rules))
	for _, rule := range rules {
		list := byRule[rule]
		status := engine.StatusPass
		if len(list) > 0 {
			status = engine.StatusViolation
		}
		sites := make([]engine.Site, 0, len(list))
		details := make([]string, 0, len(list))
		for _, f := range list {
			label := fmt.Sprintf("%s:%d", f.File, f.Line)
			sites = append(sites, engine.Site{Label: label, Count: 1, Files: []string{f.File}})
			details = append(details, fmt.Sprintf("%s %s", label, f.Message))
		}
		sort.SliceStable(sites, func(i, j int) bool { return sites[i].Label < sites[j].Label })
		outcomes = append(outcomes, engine.TrussOutcome{
			TrussCode: engine.Code(rule),
			Status:    status,
			NewCount:  len(list),
			Sites:     sites,
			Detail:    strings.Join(details, "\n"),
		})
	}
	return engine.Result{
		Schema:   engine.ResultSchema,
		Point:    engine.PointCI,
		Kind:     engine.KindAudit,
		Scope:    engine.Scope{Whole: true},
		Producer: engine.Producer{Tool: "overtruss", Version: producerVersion()},
		Outcomes: outcomes,
	}
}

func (b bindings) commandTallies(ctx context.Context, trusses []engine.Code) map[engine.Code]tally {
	tallies := make(map[engine.Code]tally, len(trusses))
	var graphBytes []byte
	loadGraph := func() ([]byte, error) {
		if graphBytes != nil {
			return graphBytes, nil
		}
		tree, err := b.tree()
		if err != nil {
			return nil, err
		}
		if tree.Module == "" {
			return nil, errors.New("go-import-graph/v1 requires a Go module root")
		}
		data, err := json.Marshal(tree.DependencyGraph())
		if err != nil {
			return nil, fmt.Errorf("encode go-import-graph/v1: %w", err)
		}
		graphBytes = data
		return graphBytes, nil
	}
	for _, id := range trusses {
		p := trussByID(b.reg, id)
		tallies[id] = b.runSingleCommand(ctx, p.Control, loadGraph)
	}
	return tallies
}

func (b bindings) runSingleCommand(ctx context.Context, ctrl engine.Control, loadGraph func() ([]byte, error)) tally {
	argv := ctrl.Command
	if len(argv) == 0 || strings.TrimSpace(argv[0]) == "" {
		return tally{unavailable: errors.New("command control has an empty command")}
	}
	exe, err := b.resolveCommandExecutable(argv[0])
	if err != nil {
		return tally{unavailable: err}
	}
	var stdin []byte
	if ctrl.Input == engine.CommandInputGoGraph {
		stdin, err = loadGraph()
		if err != nil {
			return tally{unavailable: err}
		}
	}
	timeoutSeconds := ctrl.TimeoutSeconds
	if timeoutSeconds <= 0 {
		timeoutSeconds = defaultCommandTimeoutSeconds
	}
	runCtx, cancel := context.WithTimeout(ctx, time.Duration(timeoutSeconds)*time.Second)
	defer cancel()

	cmd := exec.CommandContext(runCtx, "overtruss-command")
	cmd.Path = exe
	cmd.Args = slices.Clone(argv)
	cmd.Err = nil
	cmd.Dir = b.root
	cmd.Env = b.environ
	if len(stdin) > 0 {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if runErr := cmd.Run(); runErr != nil {
		if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
			return tally{unavailable: fmt.Errorf("command %s timed out after %ds", argv[0], timeoutSeconds)}
		}
		var exitErr *exec.ExitError
		if !errors.As(runErr, &exitErr) || exitErr.ExitCode() != 1 {
			return tally{unavailable: fmt.Errorf("command %s: %w: %s", argv[0], runErr, toolFailure(stderr.String()))}
		}
	}
	reported, err := engine.ParseCommandReport(stdout.Bytes())
	if err != nil {
		return tally{unavailable: fmt.Errorf("command %s output: %w", argv[0], err)}
	}
	var out tally
	for _, f := range reported {
		file := filepath.ToSlash(f.File)
		key := f.Key
		if key == "" {
			key = file
		}
		lineText := fmt.Sprintf("%s %s", file, f.Message)
		if f.Line > 0 {
			lineText = fmt.Sprintf("%s:%d %s", file, f.Line, f.Message)
		}
		out.addN(key, file, lineText, max(1, f.Weight))
	}
	return out
}

func (b bindings) resolveCommandExecutable(name string) (string, error) {
	if filepath.IsLocal(name) && strings.ContainsAny(name, `/\`) {
		candidate := filepath.Join(b.root, filepath.FromSlash(name))
		if isExecutableFile(candidate) {
			return commandExecutablePath(candidate)
		}
	}
	if resolved, ok := lookPathInEnv(name, b.environ); ok {
		return commandExecutablePath(resolved)
	}
	return "", fmt.Errorf("executable %q not found in repository or on PATH", name)
}

// commandExecutablePath pins a resolved executable to an absolute path. Every
// caller runs it with the working directory set to the scanned root, which
// would otherwise resolve a relative --root, control path, or PATH entry
// against that root instead of against where it was found.
func commandExecutablePath(resolved string) (string, error) {
	abs, err := filepath.Abs(resolved)
	if err != nil {
		return "", fmt.Errorf("resolve executable %q: %w", resolved, err)
	}
	return abs, nil
}

func producerAuditArgs(producer, root string) []string {
	if producer == "overtruss-rust" {
		return []string{producer, "audit", "--json", "--manifest-path", filepath.Join(root, cargoManifestFile)}
	}
	return []string{producer, "audit", "--json", root}
}

func producerCheckArgs(producer string, id engine.Code, root string) []string {
	if producer == "overtruss-rust" {
		return []string{producer, "check", string(id), "--manifest-path", filepath.Join(root, cargoManifestFile)}
	}
	return []string{producer, "check", string(id), root}
}

func (b bindings) execProducerAudit(ctx context.Context, producer string) (engine.Result, []byte, error) {
	exe, err := b.resolveCommandExecutable(producer)
	if err != nil {
		return engine.Result{}, nil, err
	}
	argv := producerAuditArgs(producer, b.root)
	cmd := exec.CommandContext(ctx, "overtruss-producer")
	cmd.Path = exe
	cmd.Args = argv
	cmd.Err = nil
	cmd.Dir = b.root
	cmd.Env = b.environ
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if runErr := cmd.Run(); runErr != nil {
		var exitErr *exec.ExitError
		if !errors.As(runErr, &exitErr) || exitErr.ExitCode() != 1 || stdout.Len() == 0 {
			return engine.Result{}, nil, fmt.Errorf("%s: %w: %s", producer, runErr, toolFailure(stderr.String()))
		}
	}
	var res engine.Result
	if err := json.Unmarshal(stdout.Bytes(), &res); err != nil {
		return engine.Result{}, nil, fmt.Errorf("%s audit output: %w", producer, err)
	}
	if res.Schema != engine.ResultSchema {
		return engine.Result{}, nil, fmt.Errorf("%s audit schema %q, want %q", producer, res.Schema, engine.ResultSchema)
	}
	return res, stdout.Bytes(), nil
}

func (b bindings) runProducerWorker(ctx context.Context, spec engine.WorkerSpec) ([]engine.TrussOutcome, error) {
	audits := map[string]engine.Result{}
	auditErrs := map[string]error{}
	getAudit := func(producer string) (engine.Result, error) {
		if err, seen := auditErrs[producer]; seen {
			return engine.Result{}, err
		}
		if res, ok := audits[producer]; ok {
			return res, nil
		}
		res, _, err := b.execProducerAudit(ctx, producer)
		if err != nil {
			auditErrs[producer] = err
			return engine.Result{}, err
		}
		audits[producer] = res
		return res, nil
	}

	outcomes := make([]engine.TrussOutcome, 0, len(spec.Trusses))
	for _, id := range spec.Trusses {
		p := trussByID(b.reg, id)
		producer := p.Control.Check
		if spec.Run == engine.KindEnforce && (p.Mode == engine.ModeBlock || p.Mode == engine.ModeRatchet) {
			outcomes = append(outcomes, b.runProducerEnforceCheck(ctx, producer, id))
			continue
		}
		res, err := getAudit(producer)
		if err != nil {
			outcomes = append(outcomes, engine.TrussOutcome{TrussCode: id, Status: engine.StatusNotRun, Detail: err.Error()})
			continue
		}
		outcomes = append(outcomes, mapProducerAuditOutcome(res, id))
	}
	return outcomes, nil
}

func mapProducerAuditOutcome(res engine.Result, id engine.Code) engine.TrussOutcome {
	for _, o := range res.Outcomes {
		if o.TrussCode == id {
			return o
		}
	}
	for _, ex := range res.Excluded {
		if ex.TrussCode == id {
			return engine.TrussOutcome{TrussCode: id, Status: engine.StatusNotRun, Detail: ex.Reason}
		}
	}
	return engine.TrussOutcome{TrussCode: id, Status: engine.StatusNotRun, Detail: fmt.Sprintf("producer %s reported no outcome for %s", res.Producer.Tool, id)}
}

func (b bindings) runProducerEnforceCheck(ctx context.Context, producer string, id engine.Code) engine.TrussOutcome {
	exe, err := b.resolveCommandExecutable(producer)
	if err != nil {
		return engine.TrussOutcome{TrussCode: id, Status: engine.StatusNotRun, Detail: err.Error()}
	}
	cmd := exec.CommandContext(ctx, "overtruss-producer")
	cmd.Path = exe
	cmd.Args = producerCheckArgs(producer, id, b.root)
	cmd.Err = nil
	cmd.Dir = b.root
	cmd.Env = b.environ
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if runErr := cmd.Run(); runErr != nil {
		var exitErr *exec.ExitError
		if !errors.As(runErr, &exitErr) || exitErr.ExitCode() != 1 {
			return engine.TrussOutcome{TrussCode: id, Status: engine.StatusNotRun, Detail: fmt.Sprintf("%s: %v: %s", producer, runErr, toolFailure(stderr.String()))}
		}
		lines := parseProducerFindingLines(stdout.String(), id)
		n := max(1, len(lines))
		sample := ""
		if len(lines) > 0 {
			sample = strings.Join(lines[:min(baselineExampleLimit, len(lines))], "; ")
		}
		return engine.TrussOutcome{TrussCode: id, Status: engine.StatusViolation, NewCount: n, Detail: sample}
	}
	return engine.TrussOutcome{TrussCode: id, Status: engine.StatusPass}
}

func parseProducerFindingLines(raw string, id engine.Code) []string {
	prefix := string(id) + " "
	var out []string
	for line := range strings.SplitSeq(strings.TrimSpace(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		out = append(out, strings.TrimPrefix(line, prefix))
	}
	return out
}

func (b bindings) producerTallies(ctx context.Context, trusses []engine.Code) map[engine.Code]tally {
	tallies := make(map[engine.Code]tally, len(trusses))
	for _, id := range trusses {
		p := trussByID(b.reg, id)
		out := b.runProducerEnforceCheck(ctx, p.Control.Check, id)
		if out.Status == engine.StatusNotRun {
			tallies[id] = tally{unavailable: errors.New(out.Detail)}
			continue
		}
		var t tally
		if out.Status == engine.StatusViolation {
			for line := range strings.SplitSeq(out.Detail, "; ") {
				if line != "" {
					t.add(line, ".", line)
				}
			}
		}
		tallies[id] = t
	}
	return tallies
}
