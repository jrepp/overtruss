package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/jrepp/overtruss/internal/apicontract"
	"github.com/jrepp/overtruss/internal/engine"
)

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
