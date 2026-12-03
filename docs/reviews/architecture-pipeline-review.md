# Review: architecture analysis pipeline

Scope: `truss/architecture.yml` (schema v1), `truss/graph.json`, `go/arch`
(target, seed, snapshot, validate, plan), `cmd/overtruss/architecture.go`
(init/validate/plan), and the check→target wiring in
`cmd/overtruss/outcome.go`, against RFC-002
(`docs-cms/rfcs/rfc-002-architecture-target.md`).

Reviewed commits (branch `spec/architecture-target`): `03c84c4`, `07ad612`,
`30495db`, `c784a74`, `cabae67`.

## Verdict

The pipeline is sound in its core loop — the schema is versioned, the codec
round-trips, `validate` detects cycles/unknown layers/outward edges correctly,
`plan` diffs deterministically, and `check` converges toward the target. Three
high-severity issues must be resolved before the gomove tooling can be wired:
the import-edge allowlist still has a split source of truth, the target schema
cannot express rename/split/merge-destination moves, and module identity is not
checked.

## Findings

### H1 — Import-edge allowlist has a split source of truth (high)

`judge` (`cmd/overtruss/outcome.go`) resolves the `import-edges` allowlist from
the target via `bindings.allowlistBaseline`. But three other paths still read or
write the hand-edited baseline file:

- `cmd/overtruss/map.go` `collectRules` reads `readBaseline(root, p.Baseline)`
  to compute the map's `Allowed`/`Growth`/`Stale` display.
- `overtruss baseline go.architecture.declared-import-edges`
  (`cmd/overtruss/freeze.go` `writeBaseline`, `freeze_growth.go`) writes the
  file.
- `overtruss allowances` (`cmd/overtruss/allowances.go`) reads the file.

Consequence: `overtruss baseline` edits a file that `check` ignores (it reads
the target), and the Truss Map's baseline column shows the file, not the target.
A user who records a new edge with `baseline` believes the gate now allows it,
but `check` still flags it.

Recommendation: make the target the single source. Either route `baseline` for
this truss to edit `truss/architecture.yml` edges, or regenerate the baseline
file from the target after every target edit, and fix `map.go` to read the
target. Decide one, then apply it everywhere.

### H2 — Target schema cannot express rename/split/merge-destination (high)

`go/arch/plan.go` emits only `create-package`, `merge-package` (with `Into`
empty), `add-edge`, and `remove-edge`. RFC-002 and `docs/architecture.md` also
list `move-package` and `split-package`, but `go/arch/target.go` (a `packages`
map + an `edges` list) has no field that declares "package X becomes Y", "X
splits into Y and Z", or "X merges into Y". The diff therefore cannot derive a
destination, which is exactly what gomove's `MovePackage` and `MoveFamily`
(split) need.

Recommendation: before wiring gomove, extend the target with an explicit
section (for example `moves:` or `rename:`/`merge:`/`split:`) so a destination
is always declared. Without it, task "Wire the gomove CLI" stalls on
`merge-package`/`split-package`.

### H3 — Module identity is never checked (high)

Neither `go/arch.PlanGraph` nor `architecture validate` compares `target.Module`
to `graph.Module`. A target for module A applied to module B produces a plan
whose `Module` field is B but whose edges and packages are A's. The plan command
re-scans live, so the failure is silent.

Recommendation: `architecture plan` (and `validate` when given a graph) should
refuse on a module mismatch.

### M1 — `plan` does not validate the target first (medium)

`architecture plan` diffs against whatever `truss/architecture.yml` contains,
even when it has cycles or dangling references. `Validate` exists and is cheap.

Recommendation: run `Validate` before `PlanGraph` and refuse (or at minimum
warn) on violations.

### M2 — Graph snapshot can drift silently (medium)

`truss/graph.json` is committed so drift is visible in diffs, but nothing
asserts it matches the live graph. `plan` re-scans live (correct), so the
snapshot can fall out of date without anyone noticing.

Recommendation: add a `graph --check`-style verification (compare the committed
snapshot to a fresh scan) so staleness is a gate, not a surprise.

### M3 — Layer direction needs reconciliation (medium)

`validate` treats `layers` as outer→inner and flags `i > j` (inner→outer) as
"depends outward". The `go.architecture.layered-imports` rule is phrased "Inner
packages depend inward". Confirm these are the same direction and state the
canonical rule in one place (it currently lives in a `validate.go` comment and
the docs, phrased differently).

### M4 — Misleading error when the target is unreadable (medium)

In `judge`, a missing or corrupt target falls into the baseline-file error
wording: "no readable baseline at truss/baselines/...txt; record one with
`overtruss baseline`". The reader is pointed at the wrong artifact.

Recommendation: distinguish a target read/parse failure from a baseline failure
in the outcome detail.

### M5 — `Package.Owner` is parsed but unused (medium)

`go/arch/target.go` parses `owner`, but nothing consumes it. Either wire it
(move-plan routing, or map/check display) or drop it until there is a consumer.

## Low

- **L1 — duplicate edges.** `validate` does not flag a duplicate `edges` entry;
  the allowlist map silently collapses it. Name duplicates so the file stays
  clean.
- **L2 — stale docs.** `docs/architecture.md` still says the seed/validate/plan
  commands "are follow-on work", though they are implemented, and lists
  `move-package`/`split-package` move kinds that `plan` does not emit.
- **L3 — repeated target read.** `targetEdgeAllowlist` re-reads and re-parses
  the target on each judgment. Fine today; wrap in a once-value if more checks
  start reading it.

## Confirmed strengths

- `validate` cycle detection (Tarjan SCC plus self-loops) is correct and does
  not double-report a self-loop.
- The layer-order skip for unlayered packages, and layer checks skipped when no
  layers are declared, keep `init`'s seeded target valid (zero drift).
- `plan` ordering is deterministic and risk-labeled (remove-edge before
  add-edge, `review` only on edges).
- `check` falls back to the baseline file when no target exists, so existing
  repositories without a target keep working.
