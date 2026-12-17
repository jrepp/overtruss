package engine

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// FindingsSchema is the stdout JSON schema emitted by a ToolCommand control.
const FindingsSchema = "overtruss/findings/v1"

// ResultSchema is the schema identifier of the evidence handoff artifact.
const ResultSchema = "truss-result/v1"

// Result is the truss-result/v1 artifact: the standard evidence handoff
// between any truss check run and any consumer — the gate, a task system, a
// planner. It is the same artifact in both journeys: an enforcement run
// (Kind "enforce", scoped to a change) and an audit run (Kind "audit", a
// full inventory of existing debt) differ only in scope and intent, not in
// shape.
type Result struct {
	Schema string `json:"schema"`
	// RegistryDigest is the SHA-256 of the registry the run used; the gate
	// refuses to judge a result against a different registry.
	RegistryDigest string `json:"registry_digest,omitempty"`
	// HeadCommit and TreeDirty bind the result to a code state. A result
	// from a dirty tree describes uncommitted work: supporting evidence
	// only, never proof about HeadCommit.
	HeadCommit string         `json:"head_commit,omitempty"`
	TreeDirty  bool           `json:"tree_dirty,omitempty"`
	Point      Point          `json:"point"`
	Kind       RunKind        `json:"kind,omitempty"`
	Scope      Scope          `json:"scope"`
	Producer   Producer       `json:"producer"`
	Outcomes   []TrussOutcome `json:"outcomes"`
	// Excluded lists the mechanical trusses an audit did not cover, with
	// the reason. An excluded truss has no outcome: nothing is known.
	Excluded []Exclusion `json:"excluded,omitempty"`
	Metrics  *RunMetrics `json:"metrics,omitempty"`
}

// Exclusion is one truss an audit left out, and why.
type Exclusion struct {
	TrussCode Code   `json:"truss_code"`
	Reason    string `json:"reason"`
}

// RunMetrics records what a gate run cost, so enforcement performance is a
// measured quantity to optimize against, not a vibe. Every run carries one;
// budgets are stated per point in docs/dev/trusses.md.
type RunMetrics struct {
	StartedAt time.Time      `json:"started_at"`
	TotalMS   int64          `json:"total_ms"`
	Files     int            `json:"files,omitempty"` // number of explicit or inferred paths in Scope.Files
	Workers   []WorkerTiming `json:"workers"`
}

// WorkerTiming is one worker's share of a run. Duration is the join-relevant
// wall time; findings counts violations the worker reported.
type WorkerTiming struct {
	Kind     WorkerKind `json:"kind"`
	MS       int64      `json:"ms"`
	Trusses  int        `json:"trusses"`
	Findings int        `json:"findings,omitempty"`
}

// Scope states what the run covered.
type Scope struct {
	// Files are the paths the run was asked about: explicit arguments, or
	// the changed files inferred from git.
	Files []string `json:"files,omitempty"`
	// Packages are the package patterns the workers ran over. Empty with
	// Whole set means the whole module.
	Packages []string `json:"packages,omitempty"`
	Whole    bool     `json:"whole,omitempty"`
	// DiffBase is the commit the changed files were inferred against.
	DiffBase string `json:"diff_base,omitempty"`
	// Skipped names changed files the run could not cover, such as files
	// in another Go module. They are reported, never silently dropped.
	Skipped []string `json:"skipped,omitempty"`
	// Dependents are the packages added to Packages because they import a
	// changed package: the code a change can break without touching it.
	Dependents []string `json:"dependents,omitempty"`
}

// Producer states who ran the check. Session binds a local run to the
// identity that produced it; it is attribution, not proof.
type Producer struct {
	Tool    string `json:"tool"`
	Version string `json:"version,omitempty"`
	Session string `json:"session,omitempty"`
	Host    string `json:"host,omitempty"`
}

// OutcomeStatus is what a check concluded for one truss.
type OutcomeStatus string

// The outcome statuses.
const (
	StatusPass      OutcomeStatus = "pass"
	StatusViolation OutcomeStatus = "violation"
	StatusNotRun    OutcomeStatus = "not_run"
)

// Valid reports whether s is one of the defined statuses.
func (s OutcomeStatus) Valid() bool {
	switch s {
	case StatusPass, StatusViolation, StatusNotRun:
		return true
	}
	return false
}

// TrussOutcome is one truss's result inside a run.
type TrussOutcome struct {
	TrussCode     Code          `json:"truss_code"`
	Status        OutcomeStatus `json:"status"`
	NewCount      int           `json:"new_count,omitempty"`
	ExistingCount int           `json:"existing_count,omitempty"`
	// RecordedCount counts occurrences covered by a declaration or waiver allowlist.
	RecordedCount int `json:"recorded_count,omitempty"`
	// StaleCount is the number of baseline rows that record debt the whole
	// module no longer has. Whole-module audits expose them for optional cleanup.
	StaleCount int    `json:"stale_count,omitempty"`
	Sites      []Site `json:"sites,omitempty"`
	Detail     string `json:"detail,omitempty"`
	// CoverageScope describes the profile's package coverage independently of
	// the audit's requested Scope. It is absent on legacy outcomes.
	CoverageScope *CoverageScope `json:"coverage_scope,omitempty"`
	// RatchetBaseline records whether an audit could inspect the configured
	// ratchet baseline. It is evidence only; audit debt comes from the tally.
	RatchetBaseline *RatchetBaseline `json:"ratchet_baseline,omitempty"`
}

// RatchetBaseline describes the configured baseline loaded for an audit.
type RatchetBaseline struct {
	Entries *int   `json:"entries,omitempty"`
	Error   string `json:"error,omitempty"`
}

// CoverageScope records which module packages a coverage profile represents
// and whether every active package with executable statements in the inventory was present.
// An incomplete profile still supplies useful local findings, but cannot
// support a repository-wide promotion or baseline.
type CoverageScope struct {
	// Generated indicates that the map ran go test to produce this profile.
	Generated bool `json:"generated,omitempty"`
	// Targets are the package patterns inventoried by a scoped check. An omitted
	// list identifies a whole-module inventory, including in older artifacts.
	Targets       []string `json:"targets,omitempty"`
	Packages      []string `json:"packages,omitempty"`
	Missing       []string `json:"missing,omitempty"`
	OutsideModule []string `json:"outside_module,omitempty"`
	Complete      bool     `json:"complete"`
	Detail        string   `json:"detail,omitempty"`
}

// Site clusters violations of one truss by location. Enforcement runs may
// omit sites; audit runs carry them so a planner can turn debt into bounded
// work slices.
type Site struct {
	Label string   `json:"label"` // e.g. "internal/hubservice"
	Count int      `json:"count"`
	Files []string `json:"files,omitempty"`
}

// Requirement is the evidence binding a gate verdict or remediation task
// carries. It maps directly onto a task-system evidence requirement; in this
// repository that is TaskEvidenceRequirement (requirement_id, kind).
type Requirement struct {
	RequirementID Code         `json:"requirement_id"`
	Kind          EvidenceKind `json:"kind"`
}

// CommandFinding is one structured violation emitted by a ToolCommand control.
type CommandFinding struct {
	Key     string `json:"key,omitempty"`
	File    string `json:"file"`
	Line    int    `json:"line,omitempty"`
	Weight  int    `json:"weight,omitempty"`
	Message string `json:"message"`
}

// CommandReport is the overtruss/findings/v1 JSON document emitted by a
// ToolCommand control.
type CommandReport struct {
	Schema   string           `json:"schema"`
	Findings []CommandFinding `json:"findings"`
}

// ParseCommandReport decodes and validates an overtruss/findings/v1 payload.
func ParseCommandReport(data []byte) ([]CommandFinding, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var report CommandReport
	if err := dec.Decode(&report); err != nil {
		return nil, fmt.Errorf("decode %s: %w", FindingsSchema, err)
	}
	if report.Schema != FindingsSchema {
		return nil, fmt.Errorf("schema %q, want %q", report.Schema, FindingsSchema)
	}
	if report.Findings == nil {
		return nil, errors.New("findings array is required")
	}
	for i, f := range report.Findings {
		if strings.TrimSpace(f.File) == "" || strings.TrimSpace(f.Message) == "" {
			return nil, fmt.Errorf("finding %d: file and message are required", i)
		}
		if f.Line < 0 {
			return nil, fmt.Errorf("finding %d: line must not be negative", i)
		}
		if f.Weight < 0 {
			return nil, fmt.Errorf("finding %d: weight must not be negative", i)
		}
	}
	return report.Findings, nil
}
