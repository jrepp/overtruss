package truss

import (
	_ "embed"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

//go:embed shared-policies.yml
var sharedPolicies string

// SharedPolicies returns the versioned policy catalog as shipped, in YAML.
func SharedPolicies() string { return sharedPolicies }

// PolicyCatalog describes shared claims and their native implementations.
type PolicyCatalog struct {
	Schema    string                `json:"schema" yaml:"schema"`
	Languages []string              `json:"languages" yaml:"languages"`
	Rules     map[string]SharedRule `json:"rules" yaml:"rules"`
}

// SharedRule defines a claim independently of the worker that measures it.
type SharedRule struct {
	Usage           string                    `json:"usage" yaml:"usage"`
	AppliesTo       []string                  `json:"applies_to,omitempty" yaml:"applies_to,omitempty"`
	Config          map[string]IntegerOption  `json:"config" yaml:"config"`
	Implementations map[string]Implementation `json:"implementations" yaml:"implementations"`
	Performance     *Workload                 `json:"performance,omitempty" yaml:"performance,omitempty"`
}

// Applies reports whether a language is in scope for this shared claim.
func (rule SharedRule) Applies(language string) bool {
	return rule.AppliesTo == nil || slices.Contains(rule.AppliesTo, language)
}

// IntegerOption gives the portable range and default of a shared setting.
type IntegerOption struct {
	Type    string `json:"type" yaml:"type"`
	Minimum int    `json:"minimum" yaml:"minimum"`
	Maximum int    `json:"maximum" yaml:"maximum"`
	Default int    `json:"default" yaml:"default"`
}

// Implementation binds a claim to the code in the native acceptance index.
type Implementation struct {
	Code  string `json:"code" yaml:"code"`
	Scope string `json:"scope" yaml:"scope"`
}

// Workload sets the end-to-end budget for one conformance fixture.
type Workload struct {
	Workload   string `json:"workload" yaml:"workload"`
	Files      int    `json:"files" yaml:"files"`
	MaxSeconds int    `json:"max_seconds" yaml:"max_seconds"`
}

// ReadPolicyCatalog returns an independent copy of the embedded definitions.
func ReadPolicyCatalog() (PolicyCatalog, error) {
	var catalog PolicyCatalog
	decoder := yaml.NewDecoder(strings.NewReader(sharedPolicies))
	decoder.KnownFields(true)
	err := decoder.Decode(&catalog)
	return catalog, err
}
