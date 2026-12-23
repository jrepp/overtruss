// Package engine is the pure core of the code-truss enforcement method:
// a truss registry, the truss-result evidence artifact, and the gate
// function that turns check results into decisions.
//
// The package knows nothing about Go tooling, repository layout, or task
// systems. A repository binds the core to its own controls — lint configs,
// ratchet allowlists, review verdicts — through data in the registry and a
// small adapter test. This is the same split as reviewverdict: pure core
// here; storage, transport and local bindings live with the callers. The
// core is portable to any repository adopting the method.
//
// Enforcement modes form a per-truss state machine whose transitions are
// reviewed registry diffs: observe → ratchet → block, with review as the
// fourth mode for trusses that are not mechanically decidable. Every
// enforced run emits a truss-result artifact; the gate consumes results
// against the registry and decides.
package engine

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/jrepp/overtruss/internal/limits"
	"gopkg.in/yaml.v3"
)

// RegistrySchema is the schema identifier a registry file must declare.
const RegistrySchema = "truss-registry/v1"

// Mode is the enforcement state of one truss.
type Mode string

// The four enforcement modes.
const (
	ModeObserve Mode = "observe" // recorded, never blocking; debt tracked
	ModeRatchet Mode = "ratchet" // baseline frozen; new violations fail
	ModeReview  Mode = "review"  // enforced by recorded review verdicts
	ModeBlock   Mode = "block"   // zero tolerance; waiver only
)

// Valid reports whether m is one of the defined modes.
func (m Mode) Valid() bool {
	switch m {
	case ModeObserve, ModeRatchet, ModeReview, ModeBlock:
		return true
	}
	return false
}

// Point is a place truss enforcement runs.
type Point string

// The enforcement points.
const (
	PointEditor    Point = "editor" // in-editor diagnostics
	PointHook      Point = "hook"   // harness post-execution trap
	PointPreCommit Point = "pre-commit"
	PointCI        Point = "ci"      // pull-request gate
	PointNightly   Point = "nightly" // deep audit
	PointReview    Point = "review"  // human or reviewer session
)

// Valid reports whether p is one of the defined points.
func (p Point) Valid() bool {
	switch p {
	case PointEditor, PointHook, PointPreCommit, PointCI, PointNightly, PointReview:
		return true
	}
	return false
}

// Tool is a generic control kind. Repositories bind tools to concrete
// implementations (which lint binary, which ratchet harness, which review
// verdict store) in their own adapter layer.
type Tool string

// The control tools.
const (
	ToolGolangciLint Tool = "golangci-lint" // named linters
	ToolScan         Tool = "scan"          // syntactic counters, one parse per file
	ToolReviewGate   Tool = "review-gate"   // recorded review verdicts
	ToolGoAnalysis   Tool = "go-analysis"   // typed checks over one type-check
	ToolCodeQL       Tool = "codeql"        // query engine (planned)
	ToolCoverage     Tool = "coverage"      // a coverage profile against a target
	ToolCommand      Tool = "command"       // repository-owned command emitting overtruss/findings/v1
	ToolProducer     Tool = "producer"      // sibling language CLI (overtruss-rust, overtruss-web, overtruss-node, overtruss-python, overtruss-jvm)
)

// Valid reports whether t is one of the defined tools.
func (t Tool) Valid() bool {
	switch t {
	case ToolGolangciLint, ToolScan, ToolReviewGate, ToolGoAnalysis, ToolCodeQL, ToolCoverage, ToolCommand, ToolProducer:
		return true
	}
	return false
}

// ValidProducer reports whether name is a supported language producer executable.
func ValidProducer(name string) bool {
	switch name {
	case "overtruss-rust", "overtruss-web", "overtruss-node", "overtruss-python", "overtruss-jvm":
		return true
	}
	return false
}

// CommandInput names the optional artifact passed on stdin to a ToolCommand control.
type CommandInput string

// Supported command stdin inputs.
const (
	CommandInputEmpty   CommandInput = ""
	CommandInputNone    CommandInput = "none"
	CommandInputGoGraph CommandInput = "go-import-graph/v1"
)

// Valid reports whether in is a supported CommandInput.
func (in CommandInput) Valid() bool {
	switch in {
	case CommandInputEmpty, CommandInputNone, CommandInputGoGraph:
		return true
	}
	return false
}

// EvidenceKind names the artifact a truss's enforcement run produces.
type EvidenceKind string

// The evidence kinds.
const (
	EvidenceTrussResult  EvidenceKind = "truss-result"
	EvidenceReviewResult EvidenceKind = "review-verdict"
)

// Valid reports whether k is one of the defined evidence kinds.
func (k EvidenceKind) Valid() bool {
	switch k {
	case EvidenceTrussResult, EvidenceReviewResult:
		return true
	}
	return false
}

// Control names the mechanism that backs one truss.
//
// Linters holds the truss's claims on a lint bundle. A claim is either a
// whole linter ("errcheck") or one rule of a linter ("gosec:G104",
// "depguard:go.architecture.layered-imports"); see Claim. Check names the check a scan or
// go-analysis control runs. Include narrows a scan check to matching
// paths: a pattern ending in "/" is a directory tree, any other a path
// pattern over the whole repository-relative path.
type Control struct {
	Tool    Tool          `yaml:"tool"`
	Linters []string      `yaml:"linters,omitempty"`
	Check   string        `yaml:"check,omitempty"`
	Include []string      `yaml:"include,omitempty"`
	Limits  limits.Config `yaml:"limits,omitempty"`
	// Target is the statement coverage, in percent, a coverage control
	// asks of every package.
	Target int `yaml:"target,omitempty"`
	// Command is the argv executed by a ToolCommand control from the repository root.
	Command []string `yaml:"command,omitempty"`
	// Input names an optional artifact passed on stdin to Command.
	Input CommandInput `yaml:"input,omitempty"`
	// TimeoutSeconds bounds a ToolCommand run (default 60s when zero).
	TimeoutSeconds int `yaml:"timeout_seconds,omitempty"`
}

// Code identifies one language implementation of a structural rule.
type Code string

// Truss is one entry of the registry: what the rule is, how it is enforced,
// where, and backed by which control.
type Truss struct {
	ID      Code     `yaml:"code"`
	Aliases []string `yaml:"aliases,omitempty"`
	Family  string   `yaml:"family"`
	Title   string   `yaml:"title"`
	Rule    string   `yaml:"rule"`
	// Fix says what to change in the code to clear a finding.
	Fix          string       `yaml:"fix"`
	Mode         Mode         `yaml:"mode"`
	Points       []Point      `yaml:"points"`
	Control      Control      `yaml:"control"`
	Baseline     string       `yaml:"baseline,omitempty"`
	PromoteWhen  string       `yaml:"promote_when,omitempty"`
	WaiverRole   string       `yaml:"waiver_role,omitempty"`
	EvidenceKind EvidenceKind `yaml:"evidence_kind,omitempty"`
	// Planned states why an observe truss has no runnable control yet. A
	// planned truss is declared intent: no worker runs it, no audit counts
	// it, and the acceptance matrix records it as unvalidated.
	Planned string `yaml:"planned,omitempty"`
}

// Mechanical reports whether a check worker can decide the truss: it has a
// runnable control and is neither planned nor decided by review verdicts.
func (p Truss) Mechanical() bool {
	if p.Planned != "" || p.Mode == ModeReview {
		return false
	}
	_, ok := workerForTool(p.Control.Tool)
	return ok
}

// RepositoryBound reports why a truss's control cannot run in a repository
// that did not adopt this registry, or "" when it can. A check travels: a
// whole linter runs anywhere with its defaults, and a scan or typed check
// counts in any Go module. What does not travel is configuration the owning
// repository holds: a lint rule configured under the truss's name, or a
// scope that names the owner's paths.
func (p Truss) RepositoryBound() string {
	if !p.Mechanical() {
		return ""
	}
	if p.Control.Tool == ToolCommand {
		return "it runs a repository-owned command"
	}
	if p.Control.Tool == ToolProducer {
		return "it delegates to an external language producer"
	}
	if len(p.Control.Include) > 0 {
		return "its scope names paths of the repository that owns the registry"
	}
	for _, raw := range p.Control.Linters {
		if c, err := ParseClaim(raw); err == nil && c.Rule != "" {
			return fmt.Sprintf("it needs a %s rule named %s in the lint config", c.Linter, c.Rule)
		}
	}
	return ""
}

// EnforcedAt reports whether the truss blocks or produces required evidence
// at point p. Observe and review trusses never hold a non-review point.
func (p Truss) EnforcedAt(point Point) bool {
	switch p.Mode {
	case ModeBlock, ModeRatchet:
		return slices.Contains(p.Points, point)
	case ModeReview:
		return point == PointReview && slices.Contains(p.Points, point)
	case ModeObserve:
		return false
	}
	return false
}

// KindOrDefault returns the truss's evidence kind, defaulting by mode.
func (p Truss) KindOrDefault() EvidenceKind {
	if p.EvidenceKind != "" {
		return p.EvidenceKind
	}
	if p.Mode == ModeReview {
		return EvidenceReviewResult
	}
	return EvidenceTrussResult
}

// Registry is the parsed registry document: the enforcement source of truth.
type Registry struct {
	Schema  string  `yaml:"schema"`
	Trusses []Truss `yaml:"trusses"`
	// Digest is the SHA-256 of the registry file LoadRegistry read. Result
	// artifacts carry it so a verdict is only ever computed against the
	// registry that produced the result.
	Digest string `yaml:"-"`
}

// trussIDPattern constrains truss identifiers to stable, citable tokens.
var trussIDPattern = regexp.MustCompile(`^([a-z][a-z0-9]*)\.([a-z][a-z0-9]*(?:-[a-z0-9]+)*)\.[a-z][a-z0-9]*(?:-[a-z0-9]+)*$`)

// familyPattern constrains family labels to lowercase names. Families
// are an open vocabulary: repositories define their own, the method only
// requires consistency.
var familyPattern = regexp.MustCompile(`^[a-z][a-z0-9]*(?:-[a-z0-9]+)*$`)

// LoadRegistry reads and validates the registry file at path.
func LoadRegistry(path string) (*Registry, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("overtruss: read registry: %w", err)
	}
	return ParseRegistry(data)
}

// ParseRegistry decodes and validates registry bytes, wherever they came
// from: a repository's own file, or the default registry a binary carries.
func ParseRegistry(data []byte) (*Registry, error) {
	dec := yaml.NewDecoder(strings.NewReader(string(data)))
	dec.KnownFields(true)
	var reg Registry
	if err := dec.Decode(&reg); err != nil {
		return nil, fmt.Errorf("overtruss: decode registry: %w", err)
	}
	if err := reg.ValidateErr(); err != nil {
		return nil, err
	}
	sum := sha256.Sum256(data)
	reg.Digest = hex.EncodeToString(sum[:])
	return &reg, nil
}

// Validate reports every structural problem with the registry. An empty
// returned slice means the registry is well-formed; semantic sync with local
// controls is the adapter's job (see VerifyLinters, VerifyRatchets).
func (r *Registry) Validate() []error {
	var errs []error
	if r.Schema != RegistrySchema {
		errs = append(errs, fmt.Errorf("schema %q, want %q", r.Schema, RegistrySchema))
	}
	seen := make(map[string]bool, len(r.Trusses))
	for i := range r.Trusses {
		errs = append(errs, validateTruss(&r.Trusses[i], seen)...)
	}
	return errs
}

// ValidateErr is Validate as a single error, for callers that want one value.
func (r *Registry) ValidateErr() error {
	return errors.Join(r.Validate()...)
}

func validateTruss(p *Truss, seen map[string]bool) []error {
	label := "truss " + orDash(string(p.ID))
	var errs []error
	if parts := trussIDPattern.FindStringSubmatch(string(p.ID)); parts == nil {
		errs = append(errs, fmt.Errorf("%s: id must match %s", label, trussIDPattern))
	} else if familyPattern.MatchString(p.Family) && parts[2] != p.Family {
		errs = append(errs, fmt.Errorf("%s: code family %q differs from registry family %q", label, parts[2], p.Family))
	}
	if seen[string(p.ID)] {
		errs = append(errs, fmt.Errorf("%s: duplicate id", label))
	}
	seen[string(p.ID)] = true
	for _, alias := range p.Aliases {
		if strings.TrimSpace(alias) == "" || seen[alias] {
			errs = append(errs, fmt.Errorf("%s: empty or duplicate alias %q", label, alias))
		}
		seen[alias] = true
	}
	if !familyPattern.MatchString(p.Family) {
		errs = append(errs, fmt.Errorf("%s: family %q is not a lowercase name", label, p.Family))
	}
	if p.Title == "" || p.Rule == "" {
		errs = append(errs, fmt.Errorf("%s: title and rule are required", label))
	}
	if !p.Mode.Valid() {
		errs = append(errs, fmt.Errorf("%s: unknown mode %q", label, p.Mode))
		return errs
	}
	if len(p.Points) == 0 {
		errs = append(errs, fmt.Errorf("%s: at least one point is required", label))
	}
	pointSeen := make(map[Point]bool, len(p.Points))
	for _, point := range p.Points {
		if !point.Valid() {
			errs = append(errs, fmt.Errorf("%s: unknown point %q", label, point))
		}
		if pointSeen[point] {
			errs = append(errs, fmt.Errorf("%s: duplicate point %q", label, point))
		}
		pointSeen[point] = true
	}
	if !p.Control.Tool.Valid() {
		errs = append(errs, fmt.Errorf("%s: unknown control tool %q", label, p.Control.Tool))
	}
	errs = append(errs, validateControl(p, label)...)
	errs = append(errs, validateMode(p, label)...)
	kind := p.EvidenceKind
	if p.EvidenceKind != "" && !kind.Valid() {
		errs = append(errs, fmt.Errorf("%s: unknown evidence kind %q", label, p.EvidenceKind))
	}
	return errs
}

// validateControl checks the control against its tool: claim syntax, and
// that a truss which is not planned names something runnable.
func validateControl(p *Truss, label string) []error {
	var errs []error
	for _, raw := range p.Control.Linters {
		if _, err := ParseClaim(raw); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", label, err))
		}
	}
	if len(p.Control.Linters) > 0 && p.Control.Tool != ToolGolangciLint {
		errs = append(errs, fmt.Errorf("%s: tool %s must not claim linters", label, p.Control.Tool))
	}
	if p.Planned != "" && p.Mode != ModeObserve {
		errs = append(errs, fmt.Errorf("%s: only an observe truss may be planned", label))
	}
	if p.Planned == "" {
		switch {
		case p.Control.Tool == ToolGolangciLint && len(p.Control.Linters) == 0:
			errs = append(errs, fmt.Errorf("%s: golangci-lint control needs at least one linter", label))
		case (p.Control.Tool == ToolScan || p.Control.Tool == ToolGoAnalysis) && p.Control.Check == "":
			errs = append(errs, fmt.Errorf("%s: %s control needs a check; mark the truss planned until one exists", label, p.Control.Tool))
		case p.Control.Tool == ToolCommand && (len(p.Control.Command) == 0 || strings.TrimSpace(p.Control.Command[0]) == ""):
			errs = append(errs, fmt.Errorf("%s: command control needs a non-empty command argv", label))
		case p.Control.Tool == ToolProducer && !ValidProducer(p.Control.Check):
			errs = append(errs, fmt.Errorf("%s: producer control needs check set to overtruss-rust, overtruss-web, overtruss-node, overtruss-python or overtruss-jvm", label))
		}
	}
	errs = append(errs, validateCommandFields(p, label)...)
	switch {
	case p.Control.Tool == ToolCoverage && (p.Control.Target < 1 || p.Control.Target > 100):
		errs = append(errs, fmt.Errorf("%s: coverage control needs a target between 1 and 100 percent", label))
	case p.Control.Tool != ToolCoverage && p.Control.Target != 0:
		errs = append(errs, fmt.Errorf("%s: only a coverage control takes a target", label))
	}
	if len(p.Control.Include) > 0 && p.Control.Tool != ToolScan {
		errs = append(errs, fmt.Errorf("%s: only a scan control takes include paths", label))
	}
	errs = append(errs, validateControlLimits(p, label)...)
	return errs
}

func validateCommandFields(p *Truss, label string) []error {
	if p.Control.Tool != ToolCommand {
		if len(p.Control.Command) > 0 || p.Control.Input != CommandInputEmpty || p.Control.TimeoutSeconds != 0 {
			return []error{fmt.Errorf("%s: only a command control takes command, input or timeout_seconds", label)}
		}
		return nil
	}
	var errs []error
	if p.Control.Check != "" {
		errs = append(errs, fmt.Errorf("%s: command control takes command argv, not check", label))
	}
	if !p.Control.Input.Valid() {
		errs = append(errs, fmt.Errorf("%s: unknown command input %q", label, p.Control.Input))
	}
	if p.Control.TimeoutSeconds < 0 {
		errs = append(errs, fmt.Errorf("%s: timeout_seconds must not be negative", label))
	}
	return errs
}

func validateControlLimits(p *Truss, label string) []error {
	var errs []error
	if err := p.Control.Limits.Validate(); err != nil {
		errs = append(errs, fmt.Errorf("%s: %w", label, err))
	}
	allowed := controlLimits(p.Control.Tool, p.Control.Check)
	errs = append(errs, validateLimitValues(label, p.Control.Tool, allowed, p.Control.Limits.Values(), false)...)
	paths := slices.Clone(p.Control.Limits.Paths)
	sort.Slice(paths, func(i, j int) bool { return paths[i].Path < paths[j].Path })
	for _, override := range paths {
		errs = append(errs, validateLimitValues(label, p.Control.Tool, allowed, override.Values(), true)...)
	}
	return errs
}

func validateLimitValues(label string, tool Tool, allowed []limits.Name, values []limits.Setting, pathScoped bool) []error {
	unsupportedScope, cohesionScope := "limit ", ""
	if pathScoped {
		unsupportedScope, cohesionScope = "path limit ", "path limit "
	}
	var errs []error
	for _, setting := range values {
		name, value := setting.Name, setting.Value
		if name == limits.CohesionParts && value != 0 && value < 2 {
			errs = append(errs, fmt.Errorf("%s: %s%s must be at least 2", label, cohesionScope, name))
		}
		if value != 0 && !slices.Contains(allowed, name) {
			errs = append(errs, fmt.Errorf("%s: %s control does not support %s%q", label, tool, unsupportedScope, name))
		}
	}
	return errs
}

func controlLimits(tool Tool, check string) []limits.Name {
	switch {
	case tool == ToolScan && check == "package-files":
		return []limits.Name{limits.PackageFiles}
	case tool == ToolScan && check == "table-tests":
		return []limits.Name{limits.TableTestCases}
	case tool == ToolGoAnalysis && check == "package-cohesion":
		return []limits.Name{limits.CohesionPartLines, limits.CohesionParts}
	case tool == ToolGoAnalysis && check == "god-type":
		return []limits.Name{limits.TypeMethods, limits.TypeFields, limits.TypeBehaviorMethods}
	case tool == ToolGoAnalysis && check == "large-file":
		return []limits.Name{limits.FileLines}
	default:
		return nil
	}
}

// validateMode checks the fields each enforcement mode requires.
func validateMode(p *Truss, label string) []error {
	var errs []error
	switch p.Mode {
	case ModeBlock:
		if p.WaiverRole == "" {
			errs = append(errs, fmt.Errorf("%s: block mode requires waiver_role", label))
		}
		if p.Control.Tool == ToolReviewGate {
			errs = append(errs, fmt.Errorf("%s: block mode cannot use the %s tool", label, p.Control.Tool))
		}
	case ModeRatchet:
		if p.Baseline == "" {
			errs = append(errs, fmt.Errorf("%s: ratchet mode requires baseline", label))
		}
		if _, counts := workerForTool(p.Control.Tool); !counts || p.Control.Tool == ToolReviewGate {
			errs = append(errs, fmt.Errorf("%s: ratchet mode requires a tool that counts findings", label))
		}
	case ModeObserve:
		if p.PromoteWhen == "" {
			errs = append(errs, fmt.Errorf("%s: observe mode requires promote_when", label))
		}
	case ModeReview:
		if p.Control.Tool != ToolReviewGate {
			errs = append(errs, fmt.Errorf("%s: review mode requires the review-gate tool", label))
		}
	}
	return errs
}

func orDash(s string) string {
	if s == "" {
		return "(unnamed)"
	}
	return s
}
