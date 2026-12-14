package apicontract

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

const (
	// RuleFrontDoorOnly enforces that raw transport calls occur only inside
	// declared front-door modules or scopes.
	RuleFrontDoorOnly = "contract.api.front-door-only"
	// RuleRouteParity enforces that observed consumer calls match a declared
	// service operation.
	RuleRouteParity = "contract.api.route-parity"
	// RuleAllowedCallers enforces that operations matching an access rule are
	// only called from permitted caller areas.
	RuleAllowedCallers = "contract.api.allowed-callers"
	// RuleInteractionScope enforces that files in a declared code scope only
	// interact with API services and surfaces granted in interactions.
	RuleInteractionScope = "contract.api.interaction-scope"
	// RuleShadowRoutes reports provider-implemented routes that are absent from
	// the service's declared contract specifications.
	RuleShadowRoutes = "contract.api.shadow-routes"
)

// ScopeID names a reusable portion or layer of the codebase in a policy.
type ScopeID string

// SurfaceID names a slice of a service's operations (such as public or debug).
type SurfaceID string

// Policy is the repository boundary policy file (truss/contracts.yml).
type Policy struct {
	Schema       string                        `yaml:"schema"`
	Scopes       map[ScopeID]CodeScope         `yaml:"scopes,omitempty"`
	Services     map[ServiceID]ServicePolicy   `yaml:"services"`
	Interactions map[ScopeID]InteractionPolicy `yaml:"interactions,omitempty"`
}

// CodeScope maps a named layer or area of the codebase to file globs.
type CodeScope struct {
	Paths   []string `yaml:"paths"`
	Exclude []string `yaml:"exclude,omitempty"`
}

// InteractionPolicy declares which API contracts and surfaces a code scope may
// work with. An empty MayCall list explicitly forbids API contract calls.
type InteractionPolicy struct {
	MayCall []ContractGrant `yaml:"may_call"`
}

// ContractGrant permits a code scope to call a service, optionally narrowed to
// named surfaces of that service. An empty Surfaces list allows any operation
// on Service.
type ContractGrant struct {
	Service  ServiceID   `yaml:"service"`
	Surfaces []SurfaceID `yaml:"surfaces,omitempty"`
}

// ServicePolicy declares specs, named operation surfaces, front-door bounds,
// and caller-area access rules for one service.
type ServicePolicy struct {
	Specs       []SpecRef                    `yaml:"specs"`
	Surfaces    map[SurfaceID]OperationMatch `yaml:"surfaces,omitempty"`
	FrontDoor   FrontDoorPolicy              `yaml:"front_door"`
	AccessRules []AccessRule                 `yaml:"access_rules"`
}

// SpecRef points to one OpenAPI, Swagger, or Smithy AST file.
type SpecRef struct {
	Format SpecFormat `yaml:"format"`
	Path   string     `yaml:"path"`
}

// FrontDoorPolicy restricts which consumer files or code scopes may invoke
// direct transport primitives or reach a service directly.
type FrontDoorPolicy struct {
	AllowedPaths        []string  `yaml:"allowed_paths,omitempty"`
	AllowedScopes       []ScopeID `yaml:"allowed_scopes,omitempty"`
	SanctionedTransport []string  `yaml:"sanctioned_transports,omitempty"`
}

// AccessRule restricts calls to matching operations to specific caller paths
// or named code scopes.
type AccessRule struct {
	Match        OperationMatch `yaml:"match"`
	AllowCallers []string       `yaml:"allow_callers,omitempty"`
	AllowScopes  []ScopeID      `yaml:"allow_scopes,omitempty"`
}

// OperationMatch selects operations by path prefix, HTTP method, tags, or
// explicit operation IDs.
type OperationMatch struct {
	PathPrefix string        `yaml:"path_prefix,omitempty"`
	Method     string        `yaml:"method,omitempty"`
	Tags       []string      `yaml:"tags,omitempty"`
	Operations []OperationID `yaml:"operations,omitempty"`
}

// Finding is one contract policy violation at a consumer or provider site.
type Finding struct {
	Rule    string    `json:"rule"`
	Service ServiceID `json:"service,omitempty"`
	File    string    `json:"file"`
	Line    int       `json:"line"`
	Message string    `json:"message"`
}

// Evaluation holds the loaded services and findings from checking observations
// against a Policy.
type Evaluation struct {
	Services []Service `json:"services"`
	Findings []Finding `json:"findings"`
}

// ParsePolicyFile reads and validates a truss/contracts.yml policy file.
func ParsePolicyFile(policyPath string) (Policy, error) {
	data, err := os.ReadFile(policyPath)
	if err != nil {
		return Policy{}, fmt.Errorf("apicontract: read policy %s: %w", policyPath, err)
	}
	return ParsePolicy(data)
}

// ParsePolicy decodes and validates YAML policy bytes.
func ParsePolicy(data []byte) (Policy, error) {
	var p Policy
	if err := yaml.Unmarshal(data, &p); err != nil {
		return Policy{}, fmt.Errorf("apicontract: parse policy: %w", err)
	}
	if err := ValidatePolicy(p); err != nil {
		return Policy{}, err
	}
	return p, nil
}

// ValidatePolicy verifies that a policy's schema, scopes, services, surfaces,
// and interaction references are internally sound.
func ValidatePolicy(p Policy) error {
	if p.Schema != PolicySchema {
		return fmt.Errorf("apicontract: unsupported policy schema %q (expected %q)", p.Schema, PolicySchema)
	}
	if len(p.Services) == 0 {
		return fmt.Errorf("apicontract: policy declares no services")
	}
	for scopeID, scope := range p.Scopes {
		if len(scope.Paths) == 0 {
			return fmt.Errorf("apicontract: scope %q declares no paths", scopeID)
		}
	}
	for svcID, sp := range p.Services {
		for _, sc := range sp.FrontDoor.AllowedScopes {
			if _, ok := p.Scopes[sc]; !ok {
				return fmt.Errorf("apicontract: service %q front_door references unknown scope %q", svcID, sc)
			}
		}
		for _, rule := range sp.AccessRules {
			for _, sc := range rule.AllowScopes {
				if _, ok := p.Scopes[sc]; !ok {
					return fmt.Errorf("apicontract: service %q access_rules references unknown scope %q", svcID, sc)
				}
			}
		}
	}
	for scopeID, inter := range p.Interactions {
		if _, ok := p.Scopes[scopeID]; !ok {
			return fmt.Errorf("apicontract: interactions references unknown scope %q", scopeID)
		}
		for _, grant := range inter.MayCall {
			sp, ok := p.Services[grant.Service]
			if !ok {
				return fmt.Errorf("apicontract: interactions for scope %q references unknown service %q", scopeID, grant.Service)
			}
			for _, surf := range grant.Surfaces {
				if _, ok := sp.Surfaces[surf]; !ok {
					return fmt.Errorf("apicontract: interactions for scope %q references unknown surface %q on service %q", scopeID, surf, grant.Service)
				}
			}
		}
	}
	return nil
}

// Evaluate loads the specs referenced by policy relative to root and checks
// consumer observations and optional source-extracted provider services against
// front-door, route-parity, interaction-scope, caller-area, and shadow-route
// rules.
func Evaluate(root string, policy Policy, observations []Observation, providers []Service) (Evaluation, error) {
	if err := ValidatePolicy(policy); err != nil {
		return Evaluation{}, err
	}
	serviceIDs, loaded, services, err := loadPolicyServices(root, policy)
	if err != nil {
		return Evaluation{}, err
	}

	var findings []Finding
	for _, obs := range observations {
		targetID := resolveTargetService(obs.Service, serviceIDs)
		if targetID == "" {
			continue
		}
		findings = append(findings, evaluateObservation(policy, targetID, loaded[targetID], obs)...)
	}
	for _, prov := range providers {
		targetID := resolveTargetService(prov.ID, serviceIDs)
		if targetID == "" {
			continue
		}
		declared := loaded[targetID]
		if len(declared.Operations) == 0 {
			continue
		}
		findings = append(findings, evaluateShadowRoutes(targetID, declared.Operations, prov)...)
	}

	sort.SliceStable(findings, func(i, j int) bool {
		a, b := findings[i], findings[j]
		if a.Rule != b.Rule {
			return a.Rule < b.Rule
		}
		if a.File != b.File {
			return a.File < b.File
		}
		return a.Line < b.Line
	})
	return Evaluation{Services: services, Findings: findings}, nil
}

func evaluateShadowRoutes(serviceID ServiceID, declared []Operation, prov Service) []Finding {
	var findings []Finding
	for _, op := range prov.Operations {
		if _, found := matchOperation(declared, op.Method, op.Path); found {
			continue
		}
		file, line := parseOperationLocation(string(op.ID), prov.Source.Path)
		findings = append(findings, Finding{
			Rule:    RuleShadowRoutes,
			Service: serviceID,
			File:    file,
			Line:    line,
			Message: fmt.Sprintf("provider route %s %s is not declared in service %q contract", strings.ToUpper(op.Method), op.Path, serviceID),
		})
	}
	return findings
}

func parseOperationLocation(opID, fallbackPath string) (string, int) {
	if idx := strings.LastIndex(opID, ":"); idx > 0 {
		var line int
		if _, err := fmt.Sscanf(opID[idx+1:], "%d", &line); err == nil && line > 0 {
			return opID[:idx], line
		}
	}
	return fallbackPath, 1
}

func loadPolicyServices(root string, policy Policy) ([]ServiceID, map[ServiceID]Service, []Service, error) {
	serviceIDs := make([]ServiceID, 0, len(policy.Services))
	for id := range policy.Services {
		serviceIDs = append(serviceIDs, id)
	}
	sort.Slice(serviceIDs, func(i, j int) bool { return serviceIDs[i] < serviceIDs[j] })

	loaded := make(map[ServiceID]Service, len(serviceIDs))
	services := make([]Service, 0, len(serviceIDs))
	for _, id := range serviceIDs {
		sp := policy.Services[id]
		merged := Service{ID: id}
		for _, ref := range sp.Specs {
			specPath := ref.Path
			if !filepath.IsAbs(specPath) && root != "" {
				specPath = filepath.Join(root, specPath)
			}
			svc, err := LoadSpecFile(specPath, ref.Format, id)
			if err != nil {
				return nil, nil, nil, err
			}
			if merged.Source.Path == "" {
				merged.Source = svc.Source
				merged.Title = svc.Title
				merged.Version = svc.Version
			}
			merged.Operations = append(merged.Operations, svc.Operations...)
		}
		sortOperations(merged.Operations)
		loaded[id] = merged
		services = append(services, merged)
	}
	return serviceIDs, loaded, services, nil
}

func evaluateObservation(policy Policy, targetID ServiceID, svc Service, obs Observation) []Finding {
	sp := policy.Services[targetID]
	file := filepath.ToSlash(obs.File)
	matchedOp, found := matchOperation(svc.Operations, obs.Method, obs.Path)
	var findings []Finding

	if hasFrontDoorConstraint(sp.FrontDoor) && !callerMatchesPathsOrScopes(file, sp.FrontDoor.AllowedPaths, sp.FrontDoor.AllowedScopes, policy.Scopes) {
		findings = append(findings, Finding{
			Rule:    RuleFrontDoorOnly,
			Service: targetID,
			File:    file,
			Line:    obs.Line,
			Message: fmt.Sprintf("direct %s call to %s %s outside allowed front-door boundary", obs.Transport, obs.Method, obs.Path),
		})
	}

	if len(svc.Operations) > 0 && !obs.Dynamic && obs.Path != "" && !found {
		findings = append(findings, Finding{
			Rule:    RuleRouteParity,
			Service: targetID,
			File:    file,
			Line:    obs.Line,
			Message: fmt.Sprintf("undeclared route %s %s is not in service %q contract", strings.ToUpper(obs.Method), obs.Path, targetID),
		})
	}

	for _, rule := range sp.AccessRules {
		if ruleMatchesCall(rule.Match, obs, matchedOp, found) &&
			!callerMatchesPathsOrScopes(file, rule.AllowCallers, rule.AllowScopes, policy.Scopes) {
			findings = append(findings, Finding{
				Rule:    RuleAllowedCallers,
				Service: targetID,
				File:    file,
				Line:    obs.Line,
				Message: fmt.Sprintf("caller %s is not allowed to invoke %s %s", file, strings.ToUpper(obs.Method), obs.Path),
			})
		}
	}

	findings = append(findings, evaluateInteractionScopes(policy, targetID, sp, file, obs, matchedOp, found)...)
	return findings
}

func evaluateInteractionScopes(policy Policy, targetID ServiceID, sp ServicePolicy, file string, obs Observation, matchedOp Operation, found bool) []Finding {
	if len(policy.Interactions) == 0 {
		return nil
	}
	fileScopes := matchingScopes(file, policy.Scopes)
	var findings []Finding
	for _, scopeID := range fileScopes {
		inter, governed := policy.Interactions[scopeID]
		if !governed {
			continue
		}
		if interactionPermits(inter, targetID, sp, obs, matchedOp, found) {
			continue
		}
		findings = append(findings, Finding{
			Rule:    RuleInteractionScope,
			Service: targetID,
			File:    file,
			Line:    obs.Line,
			Message: fmt.Sprintf("scope %q is not allowed to interact with %s %s on service %q", scopeID, strings.ToUpper(obs.Method), obs.Path, targetID),
		})
	}
	return findings
}

func interactionPermits(inter InteractionPolicy, targetID ServiceID, sp ServicePolicy, obs Observation, matchedOp Operation, found bool) bool {
	for _, grant := range inter.MayCall {
		if grant.Service != targetID {
			continue
		}
		if len(grant.Surfaces) == 0 {
			return true
		}
		for _, surfID := range grant.Surfaces {
			matcher, ok := sp.Surfaces[surfID]
			if ok && ruleMatchesCall(matcher, obs, matchedOp, found) {
				return true
			}
		}
	}
	return false
}

func hasFrontDoorConstraint(fd FrontDoorPolicy) bool {
	return len(fd.AllowedPaths) > 0 || len(fd.AllowedScopes) > 0
}

func callerMatchesPathsOrScopes(file string, paths []string, scopeIDs []ScopeID, scopes map[ScopeID]CodeScope) bool {
	if matchesAnyGlob(file, paths) {
		return true
	}
	for _, id := range scopeIDs {
		if sc, ok := scopes[id]; ok && matchesScope(file, sc) {
			return true
		}
	}
	return false
}

func matchingScopes(file string, scopes map[ScopeID]CodeScope) []ScopeID {
	var matched []ScopeID
	for id, sc := range scopes {
		if matchesScope(file, sc) {
			matched = append(matched, id)
		}
	}
	sort.Slice(matched, func(i, j int) bool { return matched[i] < matched[j] })
	return matched
}

func matchesScope(file string, sc CodeScope) bool {
	if !matchesAnyGlob(file, sc.Paths) {
		return false
	}
	return !matchesAnyGlob(file, sc.Exclude)
}

func resolveTargetService(obsSvc ServiceID, declared []ServiceID) ServiceID {
	if obsSvc != "" {
		for _, id := range declared {
			if id == obsSvc {
				return id
			}
		}
		return ""
	}
	if len(declared) == 1 {
		return declared[0]
	}
	return ""
}

func matchOperation(ops []Operation, method, rawPath string) (Operation, bool) {
	verb := strings.ToUpper(strings.TrimSpace(method))
	canon := CanonicalPath(rawPath)
	for _, op := range ops {
		if CanonicalPath(op.Path) != canon {
			continue
		}
		if verb == "" || verb == "UNKNOWN" || verb == "ANY" || strings.EqualFold(op.Method, verb) {
			return op, true
		}
	}
	return Operation{}, false
}

func ruleMatchesCall(m OperationMatch, obs Observation, op Operation, found bool) bool {
	if m.Method != "" && !strings.EqualFold(m.Method, obs.Method) {
		return false
	}
	if m.PathPrefix != "" {
		normPath := CanonicalPath(obs.Path)
		if !strings.HasPrefix(normPath, m.PathPrefix) && !strings.HasPrefix(obs.Path, m.PathPrefix) {
			return false
		}
	}
	if len(m.Tags) > 0 {
		if !found || !hasAnyTag(op.Tags, m.Tags) {
			return false
		}
	}
	if len(m.Operations) > 0 {
		if !found || !hasOperationID(op.ID, m.Operations) {
			return false
		}
	}
	return m.Method != "" || m.PathPrefix != "" || len(m.Tags) > 0 || len(m.Operations) > 0
}

func hasOperationID(id OperationID, want []OperationID) bool {
	for _, w := range want {
		if id == w {
			return true
		}
	}
	return false
}

func hasAnyTag(opTags, want []string) bool {
	for _, w := range want {
		for _, t := range opTags {
			if strings.EqualFold(t, w) {
				return true
			}
		}
	}
	return false
}

func matchesAnyGlob(file string, patterns []string) bool {
	clean := path.Clean(strings.TrimPrefix(file, "./"))
	for _, pat := range patterns {
		if matchGlob(path.Clean(strings.TrimPrefix(pat, "./")), clean) {
			return true
		}
	}
	return false
}

func matchGlob(pattern, value string) bool {
	patSegs := strings.Split(pattern, "/")
	valSegs := strings.Split(value, "/")
	return matchSegments(patSegs, valSegs)
}

func matchSegments(pat, val []string) bool {
	for len(pat) > 0 {
		if pat[0] == "**" {
			if len(pat) == 1 {
				return true
			}
			for i := 0; i <= len(val); i++ {
				if matchSegments(pat[1:], val[i:]) {
					return true
				}
			}
			return false
		}
		if len(val) == 0 {
			return false
		}
		ok, err := path.Match(pat[0], val[0])
		if err != nil || !ok {
			return false
		}
		pat = pat[1:]
		val = val[1:]
	}
	return len(val) == 0
}
