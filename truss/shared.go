package truss

import (
	_ "embed"
	"encoding/json"
)

//go:embed shared-policies.json
var sharedPolicies string

// SharedPolicies returns the versioned policy catalog as shipped.
func SharedPolicies() string { return sharedPolicies }

// PolicyCatalog describes shared claims and their native implementations.
type PolicyCatalog struct {
	Schema    string                `json:"schema"`
	Languages []string              `json:"languages"`
	Rules     map[string]SharedRule `json:"rules"`
}

// SharedRule defines a claim independently of the worker that measures it.
type SharedRule struct {
	Usage           string                    `json:"usage"`
	Config          map[string]IntegerOption  `json:"config"`
	Implementations map[string]Implementation `json:"implementations"`
	Performance     *Workload                 `json:"performance,omitempty"`
}

// IntegerOption gives the portable range and default of a shared setting.
type IntegerOption struct {
	Type    string `json:"type"`
	Minimum int    `json:"minimum"`
	Maximum int    `json:"maximum"`
	Default int    `json:"default"`
}

// Implementation binds a claim to the code in the native acceptance index.
type Implementation struct {
	Code  string `json:"code"`
	Scope string `json:"scope"`
}

// Workload sets the end-to-end budget for one conformance fixture.
type Workload struct {
	Workload   string `json:"workload"`
	Files      int    `json:"files"`
	MaxSeconds int    `json:"max_seconds"`
}

// ReadPolicyCatalog returns an independent copy of the embedded definitions.
func ReadPolicyCatalog() (PolicyCatalog, error) {
	var catalog PolicyCatalog
	err := json.Unmarshal([]byte(sharedPolicies), &catalog)
	return catalog, err
}
