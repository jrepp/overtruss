package engine

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/jrepp/overtruss/internal/limits"
)

const (
	blockCode             = "go.t.case-001"
	ratchetCode           = "go.t.case-002"
	observeCode           = "go.t.case-003"
	reviewCode            = "go.t.case-004"
	unfrozenLintCode      = "go.a.case-001"
	boundedScanCode       = "go.a.case-002"
	blockingLintCode      = "go.a.case-003"
	reviewSweepCode       = "go.a.case-004"
	cleanObserveCode      = "go.a.case-005"
	coverageCode          = "go.cov.case-001"
	unknownCode           = "go.ghost.case-001"
	alphaLinter           = "alpha"
	unavailableReason     = "not available"
	missingOutcomeDetail  = "no outcome"
	unknownLegacyID       = "TR-GHOST"
	coveragePackage       = "example.test/pkg"
	fixtureDigest         = "abc123"
	hubPackage            = "internal/hubservice"
	conflictingOutcome    = "both excluded and reported"
	securityLinter        = "sec"
	importLinter          = "guard"
	baselinePackage       = "internal/a"
	reviewLabel           = "review"
	secondBaselinePackage = "internal/b"
)

func sampleRegistry() *Registry {
	return &Registry{
		Schema: RegistrySchema,
		Trusses: []Truss{
			{ID: blockCode, Family: "t", Title: "t1", Rule: "r1", Mode: ModeBlock,
				Points: []Point{PointCI}, Control: Control{Tool: ToolGolangciLint, Linters: []string{alphaLinter}},
				WaiverRole: "maintainer"},
			{ID: ratchetCode, Family: "t", Title: "t2", Rule: "r2", Mode: ModeRatchet,
				Points: []Point{PointCI, PointEditor}, Control: Control{Tool: ToolScan, Check: "TestT2"},
				Baseline: "baselines/t2.txt", PromoteWhen: "debt zero"},
			{ID: observeCode, Family: "t", Title: "t3", Rule: "r3", Mode: ModeObserve,
				Points: []Point{PointCI}, Control: Control{Tool: ToolGolangciLint, Linters: []string{"beta"}},
				PromoteWhen: "wired"},
			{ID: reviewCode, Family: "t", Title: "t4", Rule: "r4", Mode: ModeReview,
				Points: []Point{PointReview}, Control: Control{Tool: ToolReviewGate, Check: reviewLabel}},
		},
	}
}

func TestRegistryValidateAcceptsWellFormed(t *testing.T) {
	reg := sampleRegistry()
	require.Empty(t, reg.Validate())
}

func TestRegistryAcceptsOnlyThresholdsOwnedByTheCheck(t *testing.T) {
	reg := sampleRegistry()
	check := &reg.Trusses[1]
	check.Control.Check = "package-files"
	check.Control.Limits = limits.Config{
		PackageFiles: 18,
		Paths:        []limits.PathConfig{{Path: "internal/", PathConfigValues: limits.PathConfigValues{PackageFiles: 25}}},
	}
	require.Empty(t, reg.Validate())

	check.Control.Limits.FileLines = 1200
	errs := reg.Validate()
	require.NotEmpty(t, errs)
	require.Contains(t, errors.Join(errs...).Error(), `does not support limit "file_lines"`)
}

func TestRegistryValidateRejections(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*Registry)
		want   string
	}{
		{"schema", func(r *Registry) { r.Schema = "nope" }, `schema "nope"`},
		{"duplicate id", func(r *Registry) { r.Trusses[1].ID = blockCode }, "duplicate id"},
		{"bad id", func(r *Registry) { r.Trusses[0].ID = "TR-t-1" }, "id must match"},
		{"missing language", func(r *Registry) { r.Trusses[0].ID = "TR-T-001" }, "id must match"},
		{"mismatched family", func(r *Registry) { r.Trusses[0].ID = "go.x.case-001" }, "differs from registry family"},
		{"bad family", func(r *Registry) { r.Trusses[0].Family = "T" }, "not a lowercase name"},
		{"bad mode", func(r *Registry) { r.Trusses[0].Mode = "strict" }, "unknown mode"},
		{"no points", func(r *Registry) { r.Trusses[0].Points = nil }, "at least one point"},
		{"dup point", func(r *Registry) { r.Trusses[0].Points = []Point{PointCI, PointCI} }, "duplicate point"},
		{"unknown point", func(r *Registry) { r.Trusses[0].Points = []Point{"ide"} }, "unknown point"},
		{"unknown tool", func(r *Registry) { r.Trusses[0].Control = Control{Tool: "grep"} }, "unknown control tool"},
		{"block no waiver", func(r *Registry) { r.Trusses[0].WaiverRole = "" }, "requires waiver_role"},
		{"block no linter", func(r *Registry) { r.Trusses[0].Control.Linters = nil }, "at least one linter"},
		{"bad claim", func(r *Registry) { r.Trusses[0].Control.Linters = []string{"alpha:"} }, "is not \"linter\""},
		{"ratchet no check", func(r *Registry) { r.Trusses[1].Control.Check = "" }, "needs a check"},
		{"planned not observe", func(r *Registry) { r.Trusses[0].Planned = "later" }, "only an observe truss"},
		{"block on review tool", func(r *Registry) { r.Trusses[0].Control = Control{Tool: ToolReviewGate} }, "block mode cannot use"},
		{"include on a lint control", func(r *Registry) { r.Trusses[0].Control.Include = []string{"cmd/"} }, "only a scan control takes include paths"},
		{"typed control without a check", func(r *Registry) { r.Trusses[1].Control = Control{Tool: ToolGoAnalysis} }, "needs a check"},
		{"ratchet on review tool", func(r *Registry) { r.Trusses[1].Control = Control{Tool: ToolReviewGate} }, "tool that counts findings"},
		{"linters on ratchet tool", func(r *Registry) { r.Trusses[1].Control.Linters = []string{alphaLinter} }, "must not claim linters"},
		{"ratchet no baseline", func(r *Registry) { r.Trusses[1].Baseline = "" }, "requires baseline"},
		{"observe no promote", func(r *Registry) { r.Trusses[2].PromoteWhen = "" }, "requires promote_when"},
		{"review wrong tool", func(r *Registry) { r.Trusses[3].Control = Control{Tool: ToolScan, Check: "T"} }, "review-gate tool"},
		{"unknown evidence kind", func(r *Registry) { r.Trusses[3].EvidenceKind = "screenshot" }, "unknown evidence kind"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			reg := sampleRegistry()
			tc.mutate(reg)
			errs := reg.Validate()
			require.NotEmpty(t, errs)
			require.Contains(t, errs[0].Error(), tc.want)
		})
	}
}

func TestLoadRegistryYAML(t *testing.T) {
	doc := `
schema: truss-registry/v1
trusses:
  - code: go.y.case-001
    family: y
    title: yaml truss
    rule: loads from yaml
    mode: block
    points: [ci, pre-commit]
    control:
      tool: golangci-lint
      linters: [alpha]
    waiver_role: maintainer
`
	path := t.TempDir() + "/registry.yml"
	require.NoError(t, writeFile(path, doc))
	reg, err := LoadRegistry(path)
	require.NoError(t, err)
	require.Len(t, reg.Trusses, 1)
	require.Equal(t, ModeBlock, reg.Trusses[0].Mode)
	require.Equal(t, []Point{PointCI, PointPreCommit}, reg.Trusses[0].Points)
	require.Equal(t, EvidenceTrussResult, reg.Trusses[0].KindOrDefault())
	require.Len(t, reg.Digest, 64, "sha256 of the file read")
}

func TestLoadRegistryYAMLPathThresholds(t *testing.T) {
	doc := `schema: truss-registry/v1
trusses:
  - code: go.architecture.file-size
    family: architecture
    title: bounded files
    rule: files stay within their configured line limit
    mode: block
    points: [ci]
    control:
      tool: go-analysis
      check: large-file
      limits:
        file_lines: 1000
        paths:
          - path: internal/generated/
            file_lines: 2000
    waiver_role: review
`
	reg, err := ParseRegistry([]byte(doc))
	require.NoError(t, err)
	require.Equal(t, 1000, reg.Trusses[0].Control.Limits.FileLines)
	require.Equal(t, []limits.PathConfig{{Path: "internal/generated/", PathConfigValues: limits.PathConfigValues{FileLines: 2000}}}, reg.Trusses[0].Control.Limits.Paths)
}

func TestLoadRegistryRejectsUnknownFields(t *testing.T) {
	doc := `
schema: truss-registry/v1
trusses:
  - code: go.y.case-001
    family: y
    title: t
    rule: r
    mode: block
    points: [ci]
    control: {tool: golangci-lint, linters: [alpha]}
    waiver_role: maintainer
    enforecement: typo-field
`
	path := t.TempDir() + "/registry.yml"
	require.NoError(t, writeFile(path, doc))
	_, err := LoadRegistry(path)
	require.Error(t, err)
	require.Contains(t, err.Error(), "enforecement")
}

func passAll(_ context.Context, spec WorkerSpec, _ Scope) ([]TrussOutcome, error) {
	out := make([]TrussOutcome, 0, len(spec.Trusses))
	for _, id := range spec.Trusses {
		out = append(out, TrussOutcome{TrussCode: id, Status: StatusPass})
	}
	return out, nil
}

func ciRun() RunSpec {
	return RunSpec{Point: PointCI, Kind: KindEnforce, Scope: Scope{Files: []string{"a.go"}},
		Producer: Producer{Tool: "test"}, HeadCommit: "abc", Started: time.Now(), Limit: 4}
}

func outcomesByID(res *Result) map[Code]TrussOutcome {
	byID := map[Code]TrussOutcome{}
	for _, o := range res.Outcomes {
		byID[o.TrussCode] = o
	}
	return byID
}

// TestBuildCheckPlan covers the review worker, mechanical audit scope, and points with no live controls.
func TestBuildCheckPlan(t *testing.T) {
	reg := sampleRegistry()
	specs, err := BuildCheckPlan(reg, PointCI, KindEnforce)
	require.NoError(t, err)
	require.Len(t, specs, 2, "golangci (T-1) + ratchet (T-2); observe T-3 and review T-4 excluded")
	require.Equal(t, WorkerGolangci, specs[0].Kind)
	require.Equal(t, []Code{blockCode}, specs[0].Trusses)
	require.Equal(t, WorkerScan, specs[1].Kind)
	require.Equal(t, []Code{ratchetCode}, specs[1].Trusses)

	specs, err = BuildCheckPlan(reg, PointReview, KindEnforce)
	require.NoError(t, err)
	require.Equal(t, []WorkerSpec{{Kind: WorkerReview, Run: KindEnforce, Trusses: []Code{reviewCode}}}, specs)

	specs, err = BuildCheckPlan(reg, PointNightly, KindAudit)
	require.NoError(t, err)
	require.Equal(t, []Code{blockCode, observeCode}, specs[0].Trusses)
	require.Equal(t, []Code{ratchetCode}, specs[1].Trusses)

	reg.Trusses[2].Planned = "control not built"
	specs, err = BuildCheckPlan(reg, PointNightly, KindAudit)
	require.NoError(t, err)
	require.Equal(t, []Code{blockCode}, specs[0].Trusses)

	_, err = BuildCheckPlan(sampleRegistry(), PointNightly, KindEnforce)
	require.ErrorIs(t, err, ErrNothingLive)

	_, err = BuildCheckPlan(&Registry{Schema: "bad"}, PointCI, KindEnforce)
	require.Error(t, err)
}

// An audit that leaves every truss out is an empty inventory, not a failure:
// a root with no Go module excludes its Go trusses and still reports what
// does not apply, with the reasons.
func TestBuildCheckPlanAuditMayEmptyOut(t *testing.T) {
	reg := sampleRegistry()
	reg.Digest = "d1"
	excluded := []Exclusion{
		{TrussCode: blockCode, Reason: "not applicable here"},
		{TrussCode: ratchetCode, Reason: "not applicable here"},
		{TrussCode: observeCode, Reason: "not applicable here"},
	}
	specs, err := BuildCheckPlan(reg, PointNightly, KindAudit, excluded...)
	require.NoError(t, err)
	require.Empty(t, specs)

	byID := map[Code]string{}
	for _, e := range excluded {
		byID[e.TrussCode] = e.Reason
	}
	res, err := RunChecks(t.Context(), reg, RunSpec{Point: PointNightly, Kind: KindAudit, Limit: 1, Exclude: byID}, passAll)
	require.NoError(t, err)
	require.Empty(t, res.Outcomes)
	require.Len(t, res.Excluded, 3)
}

func TestRunChecksForkJoin(t *testing.T) {
	reg := sampleRegistry()
	reg.Digest = "d1"
	res, err := RunChecks(context.Background(), reg, ciRun(), passAll)
	require.NoError(t, err)
	require.Equal(t, ResultSchema, res.Schema)
	require.Equal(t, "d1", res.RegistryDigest)
	require.Equal(t, "abc", res.HeadCommit)
	require.Len(t, res.Outcomes, 2)
	require.Equal(t, Code(blockCode), res.Outcomes[0].TrussCode, "sorted")
	require.Equal(t, Code(ratchetCode), res.Outcomes[1].TrussCode)
	require.Len(t, res.Metrics.Workers, 2)
	require.Equal(t, 1, res.Metrics.Files)
}

func TestRunChecksMeasuresRunAndWorkersWithOneClock(t *testing.T) {
	start := time.Unix(100, 0)
	current := start
	run := RunSpec{Point: PointCI, Kind: KindEnforce, Limit: 1, Now: func() time.Time {
		reading := current
		current = current.Add(time.Millisecond)
		return reading
	}}
	res, err := RunChecks(t.Context(), sampleRegistry(), run, passAll)
	require.NoError(t, err)
	require.True(t, start.Equal(res.Metrics.StartedAt))
	require.Len(t, res.Metrics.Workers, 2)
	require.EqualValues(t, 5, res.Metrics.TotalMS)
	for _, worker := range res.Metrics.Workers {
		require.EqualValues(t, 1, worker.MS)
	}
}

func TestRunChecksNothingLiveIsAnError(t *testing.T) {
	run := ciRun()
	run.Point = PointNightly
	res, err := RunChecks(context.Background(), sampleRegistry(), run, passAll)
	require.Nil(t, res)
	require.ErrorIs(t, err, ErrNothingLive)
}

func TestRunChecksMetricsCountFindings(t *testing.T) {
	runner := func(_ context.Context, spec WorkerSpec, _ Scope) ([]TrussOutcome, error) {
		if spec.Kind == WorkerGolangci {
			return []TrussOutcome{{TrussCode: blockCode, Status: StatusViolation, NewCount: 3}}, nil
		}
		return []TrussOutcome{{TrussCode: ratchetCode, Status: StatusPass}}, nil
	}
	res, err := RunChecks(context.Background(), sampleRegistry(), ciRun(), runner)
	require.NoError(t, err)
	byKind := map[WorkerKind]WorkerTiming{}
	for _, w := range res.Metrics.Workers {
		byKind[w.Kind] = w
	}
	require.Equal(t, 3, byKind[WorkerGolangci].Findings)
	require.Equal(t, 0, byKind[WorkerScan].Findings)
}

// The join trusts no worker: every way a worker can fail to account for an
// assigned truss leaves that truss not_run, and the gate holds.
func TestRunChecksJoinFailsClosed(t *testing.T) {
	cases := []struct {
		name   string
		lint   func() ([]TrussOutcome, error)
		detail string
	}{
		{"worker error", func() ([]TrussOutcome, error) { return nil, errors.New("tool exploded") }, "tool exploded"},
		{"omitted truss", func() ([]TrussOutcome, error) { return nil, nil }, missingOutcomeDetail},
		{"reported twice", func() ([]TrussOutcome, error) {
			return []TrussOutcome{{TrussCode: blockCode, Status: StatusPass}, {TrussCode: blockCode, Status: StatusPass}}, nil
		}, "more than once"},
		{"unknown status", func() ([]TrussOutcome, error) {
			return []TrussOutcome{{TrussCode: blockCode, Status: "fine"}}, nil
		}, missingOutcomeDetail},
		{"unassigned truss only", func() ([]TrussOutcome, error) {
			return []TrussOutcome{{TrussCode: ratchetCode, Status: StatusPass}}, nil
		}, missingOutcomeDetail},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			reg := sampleRegistry()
			runner := func(ctx context.Context, spec WorkerSpec, s Scope) ([]TrussOutcome, error) {
				if spec.Kind == WorkerGolangci {
					return tc.lint()
				}
				return passAll(ctx, spec, s)
			}
			res, err := RunChecks(context.Background(), reg, ciRun(), runner)
			require.Error(t, err)
			require.NotNil(t, res)
			byID := outcomesByID(res)
			require.Len(t, res.Outcomes, 2)
			require.Equal(t, StatusNotRun, byID[blockCode].Status)
			require.Contains(t, byID[blockCode].Detail, tc.detail)
			require.Equal(t, StatusPass, byID[ratchetCode].Status, "the healthy worker is unaffected")
			require.Equal(t, DecisionHold, Evaluate(reg, res).Decision)
		})
	}
}

func TestEnforcementRejectsUnknownRunMetadata(t *testing.T) {
	reg := sampleRegistry()
	for _, tc := range []struct {
		name  string
		point Point
		kind  RunKind
		want  string
	}{
		{"missing point", "", KindEnforce, "enforcement point"},
		{"mistyped point", "c1", KindEnforce, "enforcement point"},
		{"mistyped kind", PointCI, "enforced", "run kind"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := Evaluate(reg, &Result{Schema: ResultSchema, Point: tc.point, Kind: tc.kind,
				Outcomes: []TrussOutcome{{TrussCode: blockCode, Status: StatusPass}, {TrussCode: ratchetCode, Status: StatusPass}}})
			require.Equal(t, DecisionHold, v.Decision)
			require.Contains(t, v.Reason, tc.want)
			_, err := BuildCheckPlan(reg, tc.point, tc.kind)
			require.ErrorContains(t, err, tc.want)
		})
	}
}

func TestEvaluateVerdicts(t *testing.T) {
	reg := sampleRegistry()
	t.Run("schema mismatch holds", func(t *testing.T) {
		v := Evaluate(reg, &Result{Schema: "truss-result/v0"})
		require.Equal(t, DecisionHold, v.Decision)
	})
	t.Run("block pass", func(t *testing.T) {
		v := Evaluate(reg, &Result{Schema: ResultSchema, Point: PointCI,
			Outcomes: []TrussOutcome{{TrussCode: blockCode, Status: StatusPass}}})
		require.Equal(t, DecisionHold, v.Decision, "T-2 (ratchet, enforced at ci) missing → hold")
	})
	t.Run("ratchet new violation holds", func(t *testing.T) {
		v := Evaluate(reg, &Result{Schema: ResultSchema, Point: PointCI, Outcomes: []TrussOutcome{
			{TrussCode: blockCode, Status: StatusPass},
			{TrussCode: ratchetCode, Status: StatusViolation, NewCount: 2, ExistingCount: 5},
		}})
		require.Equal(t, DecisionHold, v.Decision)
		for _, pd := range v.Trusses {
			if pd.TrussCode == ratchetCode {
				require.Contains(t, pd.Detail, "2 new violations")
			}
		}
	})
	t.Run("paying down a ratchet passes without rewriting its baseline", func(t *testing.T) {
		v := Evaluate(reg, &Result{Schema: ResultSchema, Point: PointCI, Outcomes: []TrussOutcome{
			{TrussCode: blockCode, Status: StatusPass},
			{TrussCode: ratchetCode, Status: StatusPass, StaleCount: 1},
		}})
		require.Equal(t, DecisionPass, v.Decision)
	})
	t.Run("ratchet debt only passes", func(t *testing.T) {
		v := Evaluate(reg, &Result{Schema: ResultSchema, Point: PointCI, Outcomes: []TrussOutcome{
			{TrussCode: blockCode, Status: StatusPass},
			{TrussCode: ratchetCode, Status: StatusViolation, NewCount: 0, ExistingCount: 5},
		}})
		require.Equal(t, DecisionPass, v.Decision)
		require.NotEmpty(t, v.Requirements)
	})
	t.Run("observe never blocks", func(t *testing.T) {
		v := Evaluate(reg, &Result{Schema: ResultSchema, Point: PointCI, Outcomes: []TrussOutcome{
			{TrussCode: blockCode, Status: StatusPass},
			{TrussCode: ratchetCode, Status: StatusPass},
			{TrussCode: observeCode, Status: StatusViolation, NewCount: 9, ExistingCount: 9},
		}})
		require.Equal(t, DecisionPass, v.Decision)
	})
	t.Run("registry digest mismatch holds", func(t *testing.T) {
		pinned := sampleRegistry()
		pinned.Digest = "new"
		v := Evaluate(pinned, &Result{Schema: ResultSchema, Point: PointCI, RegistryDigest: "old", Outcomes: []TrussOutcome{
			{TrussCode: blockCode, Status: StatusPass}, {TrussCode: ratchetCode, Status: StatusPass},
		}})
		require.Equal(t, DecisionHold, v.Decision)
		require.Contains(t, v.Reason, "different registry")
	})
	t.Run("review decided by verdict outcome", func(t *testing.T) {
		for status, want := range map[OutcomeStatus]Decision{
			StatusPass: DecisionPass, StatusViolation: DecisionHold, StatusNotRun: DecisionNeedsReview,
		} {
			v := Evaluate(reg, &Result{Schema: ResultSchema, Point: PointReview, Outcomes: []TrussOutcome{
				{TrussCode: reviewCode, Status: status},
			}})
			require.Equal(t, want, v.Decision, "status %s", status)
			require.Equal(t, []Requirement{{RequirementID: reviewCode, Kind: "review-verdict"}}, v.Requirements)
		}
	})
	t.Run("review without an outcome needs review", func(t *testing.T) {
		v := Evaluate(reg, &Result{Schema: ResultSchema, Point: PointReview})
		require.Equal(t, DecisionNeedsReview, v.Decision)
	})
	t.Run("audit judges every truss and holds on an unrun observe check", func(t *testing.T) {
		v := Evaluate(reg, &Result{Schema: ResultSchema, Point: PointNightly, Kind: KindAudit, Outcomes: []TrussOutcome{
			{TrussCode: blockCode, Status: StatusPass},
			{TrussCode: ratchetCode, Status: StatusViolation, ExistingCount: 5},
			{TrussCode: observeCode, Status: StatusViolation, ExistingCount: 9},
		}})
		require.Equal(t, DecisionPass, v.Decision)
		v = Evaluate(reg, &Result{Schema: ResultSchema, Point: PointNightly, Kind: KindAudit, Outcomes: []TrussOutcome{
			{TrussCode: observeCode, Status: StatusNotRun, Detail: "trussreach: loader unavailable"},
		}})
		require.Equal(t, DecisionHold, v.Decision)
		require.Contains(t, v.Trusses[0].Detail, "observe check did not run; the inventory is incomplete: trussreach: loader unavailable")
	})
	t.Run("not_run blocking outcome preserves loader detail", func(t *testing.T) {
		v := Evaluate(reg, &Result{Schema: ResultSchema, Point: PointCI, Outcomes: []TrussOutcome{
			{TrussCode: blockCode, Status: StatusNotRun, Detail: "trussreach: net/url: new(*u) requires go1.26 or later"},
			{TrussCode: ratchetCode, Status: StatusPass},
		}})
		require.Equal(t, DecisionHold, v.Decision)
		require.Contains(t, v.Trusses[0].Detail, "check did not run; enforced points fail closed: trussreach: net/url: new(*u) requires go1.26 or later")
	})
	t.Run("unregistered outcome holds", func(t *testing.T) {
		v := Evaluate(reg, &Result{Schema: ResultSchema, Point: PointCI, Outcomes: []TrussOutcome{
			{TrussCode: blockCode, Status: StatusPass},
			{TrussCode: ratchetCode, Status: StatusPass},
			{TrussCode: unknownLegacyID, Status: StatusViolation},
		}})
		require.Equal(t, DecisionHold, v.Decision)
	})
	t.Run("non-enforced point not evaluated", func(t *testing.T) {
		v := Evaluate(reg, &Result{Schema: ResultSchema, Point: PointEditor, Outcomes: []TrussOutcome{
			{TrussCode: ratchetCode, Status: StatusPass},
		}})
		require.Equal(t, DecisionPass, v.Decision, "T-1 (ci only) not enforced here")
		for _, pd := range v.Trusses {
			if pd.TrussCode == blockCode {
				require.Equal(t, DecisionNotEvaluated, pd.Decision)
			}
		}
	})
}

func TestEvaluateBlockingRejectsContradictoryCounts(t *testing.T) {
	for _, tc := range []struct {
		name               string
		mode               Mode
		status             OutcomeStatus
		newCount, existing int
		want               Decision
	}{
		{"block pass with findings", ModeBlock, StatusPass, 1, 0, DecisionHold},
		{"block pass with standing debt", ModeBlock, StatusPass, 0, 1, DecisionHold},
		{"ratchet pass with growth", ModeRatchet, StatusPass, 1, 2, DecisionHold},
		{"ratchet pass with allowed debt", ModeRatchet, StatusPass, 0, 2, DecisionPass},
		{"negative growth", ModeRatchet, StatusViolation, -1, 2, DecisionHold},
		{"negative debt", ModeRatchet, StatusPass, 0, -1, DecisionHold},
		{"ratchet violation without evidence", ModeRatchet, StatusViolation, 0, 0, DecisionHold},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, detail := evaluateBlocking(&Truss{Mode: tc.mode}, TrussOutcome{Status: tc.status, NewCount: tc.newCount, ExistingCount: tc.existing})
			require.Equal(t, tc.want, got)
			require.NotEmpty(t, detail)
		})
	}
}

func TestEvaluateCoverageEnforcementRequiresCompleteEvidence(t *testing.T) {
	coverageTruss := func(mode Mode) *Registry {
		return &Registry{Schema: RegistrySchema, Trusses: []Truss{{
			ID: coverageCode, Family: "cov", Title: "coverage", Rule: "whole module coverage",
			Mode: mode, Points: []Point{PointCI}, Control: Control{Tool: ToolCoverage, Target: 70},
			Baseline: "baselines/coverage.txt", WaiverRole: "maintainer",
		}}}
	}
	selected := &CoverageScope{Packages: []string{coveragePackage}, Targets: []string{"./pkg"}, Complete: true}
	complete := &CoverageScope{Packages: []string{coveragePackage}, Complete: true}
	incomplete := &CoverageScope{Packages: []string{coveragePackage}, Missing: []string{"example.test/other"}}
	cases := []struct {
		name       string
		mode       Mode
		outcome    TrussOutcome
		kind       RunKind
		scoped     bool
		want       Decision
		wantDetail string
	}{
		{name: "scoped check of measured package", scoped: true, mode: ModeBlock, outcome: TrussOutcome{TrussCode: coverageCode, Status: StatusPass, CoverageScope: selected}, want: DecisionPass},
		{name: "different selection holds", scoped: true, mode: ModeBlock, outcome: TrussOutcome{TrussCode: coverageCode, Status: StatusPass, CoverageScope: &CoverageScope{Complete: true, Targets: []string{"./other"}}}, want: DecisionHold},
		{name: "selected inventory cannot pass whole check", mode: ModeBlock, outcome: TrussOutcome{TrussCode: coverageCode, Status: StatusPass, CoverageScope: selected}, want: DecisionHold},
		{name: "legacy module inventory lacks selection", scoped: true, mode: ModeBlock, outcome: TrussOutcome{TrussCode: coverageCode, Status: StatusPass, CoverageScope: complete}, want: DecisionHold},
		{name: "legacy partial inventory lacks selection", scoped: true, mode: ModeBlock, outcome: TrussOutcome{TrussCode: coverageCode, Status: StatusPass, CoverageScope: incomplete}, want: DecisionHold},
		{name: "block incomplete holds", mode: ModeBlock, outcome: TrussOutcome{TrussCode: coverageCode, Status: StatusPass, CoverageScope: incomplete}, want: DecisionHold, wantDetail: "profile scope"},
		{name: "block legacy evidence holds", mode: ModeBlock, outcome: TrussOutcome{TrussCode: coverageCode, Status: StatusPass}, want: DecisionHold, wantDetail: "unverified"},
		{name: "block contradictory complete holds", mode: ModeBlock, outcome: TrussOutcome{TrussCode: coverageCode, Status: StatusPass, CoverageScope: &CoverageScope{Complete: true, Detail: "inventory failed"}}, want: DecisionHold},
		{name: "clean block with complete profile passes", mode: ModeBlock, outcome: TrussOutcome{TrussCode: coverageCode, Status: StatusPass, CoverageScope: complete}, want: DecisionPass},
		{name: "new block violation keeps violation reason", mode: ModeBlock, outcome: TrussOutcome{TrussCode: coverageCode, Status: StatusViolation, CoverageScope: incomplete}, want: DecisionHold, wantDetail: "violations at a block-mode point"},
		{name: "new ratchet violation keeps violation reason", mode: ModeRatchet, outcome: TrussOutcome{TrussCode: coverageCode, Status: StatusViolation, NewCount: 2, CoverageScope: incomplete}, want: DecisionHold, wantDetail: "2 new violations"},
		{name: "ratchet debt requires complete profile", mode: ModeRatchet, outcome: TrussOutcome{TrussCode: coverageCode, Status: StatusViolation, ExistingCount: 4, CoverageScope: incomplete}, want: DecisionHold, wantDetail: "profile scope"},
		{name: "complete ratchet debt passes", mode: ModeRatchet, outcome: TrussOutcome{TrussCode: coverageCode, Status: StatusViolation, ExistingCount: 4, CoverageScope: complete}, want: DecisionPass},
		{name: "audit retains advisory behavior", mode: ModeBlock, outcome: TrussOutcome{TrussCode: coverageCode, Status: StatusPass, CoverageScope: incomplete}, kind: KindAudit, want: DecisionPass},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := &Result{Schema: ResultSchema, Point: PointCI, Kind: tc.kind, Scope: Scope{Whole: !tc.scoped}, Outcomes: []TrussOutcome{tc.outcome}}
			if tc.scoped {
				res.Scope.Packages = []string{"./pkg"}
			}
			v := Evaluate(coverageTruss(tc.mode), res)
			require.Equal(t, tc.want, v.Decision)
			require.Len(t, v.Trusses, 1)
			if tc.wantDetail != "" {
				require.Contains(t, v.Trusses[0].Detail, tc.wantDetail)
			}
		})
	}
}

func auditRegistry() *Registry {
	lint := func(l string) Control { return Control{Tool: ToolGolangciLint, Linters: []string{l}} }
	return &Registry{
		Schema: RegistrySchema,
		Trusses: []Truss{
			{ID: unfrozenLintCode, Family: "a", Title: "lint debt, unfrozen", Rule: "r", Mode: ModeObserve,
				Points: []Point{PointCI}, Control: lint(alphaLinter), PromoteWhen: "frozen"},
			{ID: boundedScanCode, Family: "a", Title: "already ratcheted", Rule: "r", Mode: ModeRatchet,
				Points: []Point{PointCI}, Control: Control{Tool: ToolScan, Check: "TestA2"},
				Baseline: "baselines/a2.txt", PromoteWhen: "debt zero"},
			{ID: blockingLintCode, Family: "a", Title: "block debt", Rule: "r", Mode: ModeBlock,
				Points: []Point{PointCI}, Control: lint("beta"), WaiverRole: "ops"},
			{ID: reviewSweepCode, Family: "a", Title: "review sweep", Rule: "r", Mode: ModeReview,
				Points: []Point{PointReview}, Control: Control{Tool: ToolReviewGate, Check: reviewLabel}},
			{ID: cleanObserveCode, Family: "a", Title: "clean observe", Rule: "r", Mode: ModeObserve,
				Points: []Point{PointCI}, Control: lint("gamma"), PromoteWhen: "clean"},
		},
	}
}

// Promotion precedes freezing and paying down debt.
func TestPlanRemediation(t *testing.T) {
	reg := auditRegistry()
	reg.Digest = fixtureDigest
	res := &Result{Schema: ResultSchema, Point: PointNightly, Kind: KindAudit, RegistryDigest: fixtureDigest, Scope: Scope{Whole: true},
		Outcomes: []TrussOutcome{
			{TrussCode: unfrozenLintCode, Status: StatusViolation, ExistingCount: 116,
				Sites: []Site{{Label: hubPackage, Count: 12}}},
			{TrussCode: boundedScanCode, Status: StatusViolation, ExistingCount: 17},
			{TrussCode: blockingLintCode, Status: StatusViolation, ExistingCount: 345},
			{TrussCode: reviewSweepCode, Status: StatusViolation, ExistingCount: 4},
			{TrussCode: cleanObserveCode, Status: StatusPass},
			{TrussCode: unknownLegacyID, Status: StatusViolation, ExistingCount: 1},
		}}
	plan, errs := PlanRemediation(reg, res)
	require.NotEmpty(t, errs, "ghost truss reported")
	require.Contains(t, errs[0].Error(), unknownLegacyID)
	require.NotNil(t, plan)
	require.Equal(t, fixtureDigest, plan.RegistryDigest)
	require.True(t, plan.RegistryBound)
	require.True(t, plan.SourceScope.Whole)

	var keys []string
	byKey := map[string]RemediationGroup{}
	for _, g := range plan.Groups {
		keys = append(keys, g.Key)
		byKey[g.Key] = g
	}
	require.Equal(t, []string{
		"promote-go.a.case-005", "freeze-go.a.case-001", "burn-go.a.case-001", "burn-go.a.case-002", "mechanical-go.a.case-003", "review-go.a.case-004",
	}, keys)
	require.Equal(t, []string{"freeze-go.a.case-001"}, byKey["burn-go.a.case-001"].After)
	require.Equal(t, 116, byKey["freeze-go.a.case-001"].DebtCount)
	require.Equal(t, hubPackage, byKey["burn-go.a.case-001"].Slices[0].Label)
	for _, g := range plan.Groups {
		require.Equal(t, g.TrussCode, g.Evidence[0].RequirementID)
		wantKind := EvidenceTrussResult
		if strings.HasPrefix(g.Key, "review-") {
			wantKind = EvidenceReviewResult
		}
		require.Equal(t, wantKind, g.Evidence[0].Kind)
	}
}

// Existing ratchet debt is already bounded by the checked-in baseline, so a
// scoped audit can still produce a useful package-level burn slice.
func TestPlanRemediationDoesNotMakeRepositoryWideAdviceFromScopedAudit(t *testing.T) {
	reg := auditRegistry()
	scoped := Scope{Packages: []string{"./internal/hubservice"}}
	clean := []TrussOutcome{
		{TrussCode: unfrozenLintCode, Status: StatusPass},
		{TrussCode: boundedScanCode, Status: StatusPass},
		{TrussCode: blockingLintCode, Status: StatusPass},
		{TrussCode: cleanObserveCode, Status: StatusPass},
	}

	plan, errs := PlanRemediation(reg, &Result{Schema: ResultSchema, Kind: KindAudit, Scope: scoped,
		Outcomes: clean})
	require.Empty(t, plan.Groups, "a package-local clean result cannot promote a repository-wide truss")
	require.Contains(t, errors.Join(errs...).Error(), "scoped audit cannot establish")
	require.Equal(t, scoped, plan.SourceScope)

	withObserveDebt := append([]TrussOutcome(nil), clean...)
	withObserveDebt[0] = TrussOutcome{TrussCode: unfrozenLintCode, Status: StatusViolation, ExistingCount: 3,
		Sites: []Site{{Label: hubPackage, Count: 3}}}
	plan, errs = PlanRemediation(reg, &Result{Schema: ResultSchema, Kind: KindAudit, Scope: scoped, Outcomes: withObserveDebt})
	require.Empty(t, plan.Groups, "partial observe debt cannot freeze the whole-repository baseline")
	require.Contains(t, errors.Join(errs...).Error(), "baseline and burn were not planned")

	withRatchetDebt := append([]TrussOutcome(nil), clean...)
	withRatchetDebt[1] = TrussOutcome{TrussCode: boundedScanCode, Status: StatusViolation, ExistingCount: 2,
		Sites: []Site{{Label: hubPackage, Count: 2}}}
	plan, errs = PlanRemediation(reg, &Result{Schema: ResultSchema, Kind: KindAudit, Scope: scoped, Outcomes: withRatchetDebt})
	require.Contains(t, errors.Join(errs...).Error(), "scoped audit cannot establish")
	require.Len(t, plan.Groups, 1)
	require.Equal(t, PhaseBurn, plan.Groups[0].Phase)
	require.Equal(t, hubPackage, plan.Groups[0].Slices[0].Label)
}

func TestPlanRemediationRejectsMismatchedRegistryDigestAndIncompleteAudit(t *testing.T) {
	reg := auditRegistry()
	reg.Digest = "current"
	plan, errs := PlanRemediation(reg, &Result{Schema: ResultSchema, Kind: KindAudit, RegistryDigest: "old", Scope: Scope{Whole: true}})
	require.Nil(t, plan)
	require.Contains(t, errors.Join(errs...).Error(), "different registry")

	reg.Digest = ""
	plan, errs = PlanRemediation(reg, &Result{Schema: ResultSchema, Kind: KindAudit, Scope: Scope{Whole: true},
		Outcomes: []TrussOutcome{{TrussCode: cleanObserveCode, Status: StatusPass}},
		Excluded: []Exclusion{{TrussCode: unfrozenLintCode, Reason: unavailableReason}}})
	require.NotNil(t, plan)
	require.Equal(t, []Exclusion{{TrussCode: unfrozenLintCode, Reason: unavailableReason}}, plan.Excluded)
	require.Contains(t, errors.Join(errs...).Error(), "did not report go.a.case-002")
	require.Contains(t, errors.Join(errs...).Error(), "did not report go.a.case-003")
	require.False(t, plan.RegistryBound)
}

func TestPlanRemediationRejectsMalformedAuditOutcomes(t *testing.T) {
	reg := auditRegistry()
	for name, outcomes := range map[string][]TrussOutcome{
		"unknown status": {{TrussCode: cleanObserveCode, Status: OutcomeStatus("unknown")}},
		"pass with debt": {{TrussCode: cleanObserveCode, Status: StatusPass, ExistingCount: 1}},
		"duplicate truss": {
			{TrussCode: cleanObserveCode, Status: StatusPass},
			{TrussCode: cleanObserveCode, Status: StatusViolation, ExistingCount: 1},
		},
		conflictingOutcome: {{TrussCode: cleanObserveCode, Status: StatusPass}},
	} {
		t.Run(name, func(t *testing.T) {
			result := &Result{Schema: ResultSchema, Kind: KindAudit, Scope: Scope{Whole: true}, Outcomes: outcomes}
			if name == conflictingOutcome {
				result.Excluded = []Exclusion{{TrussCode: cleanObserveCode, Reason: "unavailable"}}
			}
			plan, errs := PlanRemediation(reg, result)
			require.Empty(t, plan.Groups, "malformed evidence must not produce repository-wide promotion")
			require.NotEmpty(t, errs)
			if name == conflictingOutcome {
				require.Contains(t, errors.Join(errs...).Error(), conflictingOutcome)
			}
		})
	}
}

func TestPlanRemediationRequiresCoverageScopeEvidence(t *testing.T) {
	reg := auditRegistry()
	reg.Trusses = append(reg.Trusses, Truss{ID: "go.a.case-006", Family: "a", Title: "Coverage target", Rule: "coverage",
		Mode: ModeObserve, Points: []Point{PointCI}, Control: Control{Tool: ToolCoverage, Target: 70}, PromoteWhen: "whole module is covered"})
	baseOutcomes := []TrussOutcome{
		{TrussCode: unfrozenLintCode, Status: StatusPass},
		{TrussCode: boundedScanCode, Status: StatusPass},
		{TrussCode: blockingLintCode, Status: StatusPass},
		{TrussCode: cleanObserveCode, Status: StatusPass},
	}
	coverage := TrussOutcome{TrussCode: "go.a.case-006", Status: StatusPass}
	baseOutcomes = append(baseOutcomes, coverage)
	res := &Result{Schema: ResultSchema, Kind: KindAudit, Scope: Scope{Whole: true}, Outcomes: baseOutcomes}
	plan, errs := PlanRemediation(reg, res)
	require.Contains(t, errors.Join(errs...).Error(), "no profile-scope evidence")
	for _, group := range plan.Groups {
		require.NotEqual(t, "promote-go.a.case-006", group.Key)
	}

	res.Outcomes[len(res.Outcomes)-1].CoverageScope = &CoverageScope{Packages: []string{coveragePackage}, Complete: true}
	plan, errs = PlanRemediation(reg, res)
	require.Empty(t, errs)
	keys := make([]string, 0, len(plan.Groups))
	for _, group := range plan.Groups {
		keys = append(keys, group.Key)
	}
	require.Contains(t, keys, "promote-go.a.case-006")

	res.Outcomes[len(res.Outcomes)-1].CoverageScope = &CoverageScope{Complete: true, Missing: []string{"example.test/missing"}}
	plan, errs = PlanRemediation(reg, res)
	require.Contains(t, errors.Join(errs...).Error(), "marked complete but contains missing-package evidence")
	for _, group := range plan.Groups {
		require.NotEqual(t, "promote-go.a.case-006", group.Key)
	}
}

// Only an audit plans: an enforce result counts a change's new violations,
// and an audit that did not run a truss does not know its debt.
func TestPlanRemediationRefusesWhatItCannotPlan(t *testing.T) {
	reg := auditRegistry()
	plan, errs := PlanRemediation(reg, &Result{Schema: ResultSchema, Point: PointCI, Kind: KindEnforce})
	require.Nil(t, plan)
	require.Contains(t, errors.Join(errs...).Error(), "needs an audit result")

	plan, errs = PlanRemediation(reg, &Result{Schema: ResultSchema, Kind: KindAudit,
		Outcomes: []TrussOutcome{{TrussCode: unfrozenLintCode, Status: StatusNotRun, Detail: "profile contains no package data"}}})
	require.Empty(t, plan.Groups)
	require.ErrorContains(t, errors.Join(errs...), "debt is unknown: profile contains no package data")
	require.Contains(t, strings.Join(plan.Problems, "\n"), "profile contains no package data")
}

// TestVerifyLintersRules checks exclusive claim ownership and agreement with the enabled linters.
func TestVerifyLintersRules(t *testing.T) {
	joined := func(errs []error) string { return errors.Join(errs...).Error() }
	reg := sampleRegistry()
	require.Empty(t, VerifyLinters(reg, []string{alphaLinter}), "alpha claimed by block go.t.case-001; beta runs from the gate only")

	errs := VerifyLinters(reg, []string{alphaLinter, "beta"})
	require.Contains(t, joined(errs), "observe mode claims enabled linter beta")
	require.Contains(t, joined(errs), "claimed by no block truss: [beta]")

	require.Contains(t, joined(VerifyLinters(reg, []string{alphaLinter, "gamma"})), "gamma")

	require.Contains(t, joined(VerifyLinters(reg, nil)), "linter alpha is not enabled")

	dup := sampleRegistry()
	dup.Trusses[2].Control.Linters = []string{alphaLinter}
	require.Contains(t, joined(VerifyLinters(dup, []string{alphaLinter})), "claim alpha made by go.t.case-001 and go.t.case-003")

	split := sampleRegistry()
	split.Trusses[0].Control.Linters = []string{"alpha:R1"}
	split.Trusses[2].Mode, split.Trusses[2].WaiverRole = ModeBlock, "ops"
	split.Trusses[2].Control.Linters = []string{"alpha:R2"}
	require.Empty(t, VerifyLinters(split, []string{alphaLinter}))
}

func TestVerifyRatchets(t *testing.T) {
	reg := sampleRegistry()
	errs := VerifyRatchets(reg, func(path string) bool { return path == "baselines/t2.txt" })
	require.Empty(t, errs)
	errs = VerifyRatchets(reg, func(string) bool { return false })
	require.Len(t, errs, 1)
	require.Contains(t, errs[0].Error(), "baselines/t2.txt is missing")
}

// Rule claims own only the named rule.
func TestClaimsAttribute(t *testing.T) {
	reg := sampleRegistry()
	reg.Trusses[0].Control.Linters = []string{securityLinter, "sec:G104", "guard:go.t.case-001"}
	reg.Trusses[2].Control.Linters = []string{"sec:G1040", "guard:go.t.case-010"}
	claims := NewClaims(reg)
	cases := []struct {
		linter, text string
		want         Code
	}{
		{securityLinter, "G104: Errors unhandled", blockCode},
		{securityLinter, "G1040: longer rule id is a different rule", observeCode},
		{securityLinter, "G999: falls to the whole-linter claim", blockCode},
		{importLinter, "import 'x' is not allowed from list 'go.t.case-001'", blockCode},
		{importLinter, "import 'x' is not allowed from list 'go.t.case-010'", observeCode},
	}
	for _, tc := range cases {
		got, ok := claims.Attribute(tc.linter, tc.text)
		require.True(t, ok, tc.text)
		require.Equal(t, tc.want, got, tc.text)
	}
	_, ok := claims.Attribute(importLinter, "import 'x' is not allowed from list 'other'")
	require.False(t, ok)
	_, ok = claims.Attribute("typecheck", "undefined: x")
	require.False(t, ok)
	require.Equal(t, []string{importLinter, securityLinter}, LintersFor(reg, []Code{blockCode}))
}

// TestBaselineRoundTripAndSplit compares scoped growth with whole-module stale rows.
func TestBaselineRoundTripAndSplit(t *testing.T) {
	base, err := ParseBaseline(strings.NewReader("# header\n\n3 internal/a\n1 internal/b\n"))
	require.NoError(t, err)
	require.Equal(t, Baseline{baselinePackage: 3, secondBaselinePackage: 1}, base)
	require.Equal(t, 4, base.Total())
	require.Equal(t, "# h\n3 internal/a\n1 internal/b\n", FormatBaseline("h", base))
	require.Equal(t, base, BaselineOf(map[string]int{baselinePackage: 3, secondBaselinePackage: 1, "gone": 0}))
	_, err = ParseBaseline(strings.NewReader("zero internal/a\n"))
	require.Error(t, err)

	grown, existing := base.Split(map[string]int{baselinePackage: 3})
	require.Equal(t, []int{0, 3}, []int{grown, existing})
	counts := map[string]int{baselinePackage: 5, "internal/new": 2}
	grown, existing = base.Split(counts)
	require.Equal(t, []int{4, 3}, []int{grown, existing})
	require.Equal(t, []string{"internal/a: 5, allowed 3", "internal/new: 2, allowed 0"}, base.Grown(counts))
	grown, existing = base.Split(map[string]int{baselinePackage: 1})
	require.Equal(t, []int{0, 1}, []int{grown, existing})
	require.Equal(t, []string{"internal/a: now 1, baseline says 3", "internal/b: now 0, baseline says 1"},
		base.Stale(map[string]int{baselinePackage: 1}))
	require.Empty(t, base.Stale(map[string]int{baselinePackage: 3, secondBaselinePackage: 1, "internal/new": 9}))
}

// A fingerprint survives the edits that do not change a finding: the line
// it sits on, and the numbers its message quotes.
func TestFingerprintIgnoresLinesAndNumbers(t *testing.T) {
	const path, linter, message = "a/x.go", "goconst", "string `sample` has 8 occurrences, make it a constant"
	key := Fingerprint(path, linter, message)
	require.Equal(t, "a/x.go: goconst: string `sample` has # occurrences, make it a constant", key)
	for _, tc := range []struct {
		name, file, rule, message string
		same                      bool
	}{
		{"changed count", path, linter, "string `sample` has 12  occurrences, make it a constant", true},
		{"changed file", "a/y.go", linter, message, false},
		{"changed linter", path, "revive", message, false},
		{"changed literal", path, linter, "string `other` has 8 occurrences, make it a constant", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.same, key == Fingerprint(tc.file, tc.rule, tc.message))
		})
	}
}

func writeFile(path, content string) error {
	return os.WriteFile(path, []byte(strings.TrimSpace(content)+"\n"), 0o644)
}

func TestOnlyAnAuditMayExcludeTrusses(t *testing.T) {
	reg := &Registry{Schema: RegistrySchema, Trusses: []Truss{
		{ID: unfrozenLintCode, Family: "a", Title: "a", Rule: "r", Mode: ModeBlock, Points: []Point{PointCI}, WaiverRole: reviewLabel,
			Control: Control{Tool: ToolGolangciLint, Linters: []string{"errcheck"}}},
		{ID: boundedScanCode, Family: "a", Title: "b", Rule: "r", Mode: ModeBlock, Points: []Point{PointCI}, WaiverRole: reviewLabel,
			Control: Control{Tool: ToolGolangciLint, Linters: []string{"depguard:go.a.case-002"}}},
	}}
	if why := reg.Trusses[0].RepositoryBound(); why != "" {
		t.Errorf("a whole-linter claim travels, got %q", why)
	}
	if why := reg.Trusses[1].RepositoryBound(); why == "" {
		t.Error("a rule claim needs the rule configured; it should be repository-bound")
	}
	runner := func(_ context.Context, spec WorkerSpec, _ Scope) ([]TrussOutcome, error) {
		out := make([]TrussOutcome, 0, len(spec.Trusses))
		for _, id := range spec.Trusses {
			out = append(out, TrussOutcome{TrussCode: id, Status: StatusPass})
		}
		return out, nil
	}
	exclude := map[Code]string{boundedScanCode: "not here"}
	if _, err := RunChecks(context.Background(), reg, RunSpec{Point: PointCI, Kind: KindEnforce, Exclude: exclude}, runner); err == nil {
		t.Fatal("an enforce run accepted an exclusion")
	}
	res, err := RunChecks(context.Background(), reg, RunSpec{Point: PointNightly, Kind: KindAudit, Exclude: exclude}, runner)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Outcomes) != 1 || res.Outcomes[0].TrussCode != unfrozenLintCode {
		t.Fatalf("outcomes = %+v", res.Outcomes)
	}
	if len(res.Excluded) != 1 || res.Excluded[0] != (Exclusion{TrussCode: boundedScanCode, Reason: "not here"}) {
		t.Fatalf("excluded = %+v", res.Excluded)
	}
}

func TestPlanReportsEmptyRatchetsFromRecordedEvidence(t *testing.T) {
	reg := auditRegistry()
	truss := reg.Trusses[1]
	reg.Trusses = []Truss{truss}
	reg.Digest = "registry"
	for _, tc := range []struct {
		name                                          string
		base                                          *RatchetBaseline
		scoped, unbound, debt, wantEmpty, wantProblem bool
	}{
		{name: "recorded zero", base: &RatchetBaseline{Entries: new(0)}, wantEmpty: true},
		{name: "older audit"},
		{name: "nonempty allowance", base: &RatchetBaseline{Entries: new(2)}},
		{name: "live debt", base: &RatchetBaseline{Entries: new(0)}, debt: true},
		{name: "scoped", base: &RatchetBaseline{Entries: new(0)}, scoped: true},
		{name: "unbound registry", base: &RatchetBaseline{Entries: new(0)}, unbound: true},
		{name: "unreadable with measured debt", base: &RatchetBaseline{Error: "missing file"}, debt: true, wantProblem: true},
		{name: "missing count", base: &RatchetBaseline{}, wantProblem: true},
		{name: "invalid count", base: &RatchetBaseline{Entries: new(-1)}, wantProblem: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := TrussOutcome{TrussCode: truss.ID, Status: StatusPass, RatchetBaseline: tc.base}
			if tc.debt {
				out.Status = StatusViolation
				out.ExistingCount = 2
			}
			res := &Result{Schema: ResultSchema, Kind: KindAudit, RegistryDigest: reg.Digest, HeadCommit: fixtureDigest, TreeDirty: true, Scope: Scope{Whole: !tc.scoped}, Outcomes: []TrussOutcome{out}}
			if tc.unbound {
				res.RegistryDigest = ""
			}
			plan, errs := PlanRemediation(reg, res)
			require.Equal(t, tc.wantProblem, len(errs) > 0)
			require.Equal(t, !tc.wantProblem, plan.Complete)
			require.Equal(t, res.HeadCommit, plan.SourceCommit)
			require.True(t, plan.SourceTreeDirty)
			if tc.wantEmpty {
				require.Equal(t, []EmptyRatchet{{TrussCode: truss.ID, PromoteWhen: truss.PromoteWhen}}, plan.EmptyRatchets)
			} else {
				require.Empty(t, plan.EmptyRatchets)
			}
			if tc.debt {
				require.Len(t, plan.Groups, 1)
				require.Equal(t, PhaseBurn, plan.Groups[0].Phase)
			} else {
				require.Empty(t, plan.Groups)
			}
		})
	}
}

func TestPlanValidatesExclusionsWithoutDroppingUnrelatedGroups(t *testing.T) {
	reg := auditRegistry()
	reg.Trusses = reg.Trusses[:2]
	valid := Exclusion{TrussCode: unfrozenLintCode, Reason: "control unavailable"}
	for _, tc := range []struct {
		name        string
		exclusions  []Exclusion
		wantProblem string
	}{
		{name: "explained exclusion", exclusions: []Exclusion{valid}},
		{name: "unexplained", exclusions: []Exclusion{{TrussCode: valid.TrussCode, Reason: " \t"}}, wantProblem: string(valid.TrussCode)},
		{name: "unknown truss", exclusions: []Exclusion{valid, {TrussCode: unknownLegacyID, Reason: "unavailable"}}, wantProblem: unknownLegacyID},
		{name: "multiple reasons for one truss", exclusions: []Exclusion{valid, {TrussCode: valid.TrussCode, Reason: "another reason"}}, wantProblem: "more than once"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := &Result{Schema: ResultSchema, Kind: KindAudit, Scope: Scope{Whole: true}, Excluded: tc.exclusions,
				Outcomes: []TrussOutcome{{TrussCode: boundedScanCode, Status: StatusViolation, ExistingCount: 3}}}
			plan, errs := PlanRemediation(reg, res)
			if tc.wantProblem == "" {
				require.Empty(t, errs)
				require.True(t, plan.Complete)
			} else {
				require.ErrorContains(t, errors.Join(errs...), tc.wantProblem)
				require.False(t, plan.Complete)
				require.Contains(t, strings.Join(plan.Problems, "\n"), tc.wantProblem)
			}
			require.Len(t, plan.Groups, 1)
			require.Equal(t, "burn-go.a.case-002", plan.Groups[0].Key)
		})
	}
}

func TestCommandControlValidationAndReportParsing(t *testing.T) {
	validYAML := `schema: truss-registry/v1
trusses:
  - code: go.architecture.import-impact
    family: architecture
    title: Bounded package fan-in
    rule: Core package has bounded transitive importers.
    fix: Split shared dependencies.
    mode: block
    points: [ci]
    waiver_role: review
    control:
      tool: command
      command: [python3, scripts/check.py, shared, --max-dependents, "2", --findings]
      input: go-import-graph/v1
      timeout_seconds: 15
`
	reg, err := ParseRegistry([]byte(validYAML))
	require.NoError(t, err)
	require.Equal(t, "it runs a repository-owned command", reg.Trusses[0].RepositoryBound())
	specs, err := BuildCheckPlan(reg, PointCI, KindEnforce)
	require.NoError(t, err)
	require.Len(t, specs, 1)
	require.Equal(t, WorkerCommand, specs[0].Kind)

	for _, bad := range []string{
		`schema: truss-registry/v1
trusses:
  - code: go.architecture.import-impact
    family: architecture
    title: t
    rule: r
    mode: observe
    points: [ci]
    control: {tool: command}`,
		`schema: truss-registry/v1
trusses:
  - code: go.architecture.import-impact
    family: architecture
    title: t
    rule: r
    mode: observe
    points: [ci]
    control: {tool: command, command: [echo], input: unknown-v1}`,
		`schema: truss-registry/v1
trusses:
  - code: go.architecture.import-impact
    family: architecture
    title: t
    rule: r
    mode: observe
    points: [ci]
    control: {tool: scan, check: panics, command: [echo]}`,
	} {
		_, err := ParseRegistry([]byte(bad))
		require.Error(t, err)
	}

	findings, err := ParseCommandReport([]byte(`{"schema":"overtruss/findings/v1","findings":[{"key":"shared","file":"shared/s.go","line":3,"weight":2,"message":"too many dependents"}]}`))
	require.NoError(t, err)
	require.Len(t, findings, 1)
	require.Equal(t, 2, findings[0].Weight)

	_, err = ParseCommandReport([]byte(`{"schema":"wrong/v1","findings":[]}`))
	require.Error(t, err)
	_, err = ParseCommandReport([]byte(`not json`))
	require.Error(t, err)
}
