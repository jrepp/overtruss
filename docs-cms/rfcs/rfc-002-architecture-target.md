---
id: rfc-002
project_id: overtruss
doc_uuid: 707d111d-caf7-4a45-b398-740c6e6cd345
title: Declare a target architecture that drives refactoring and clean findings
status: Draft
author: OverTruss contributors
created: 2026-12-02T18:49:04Z
tags: [architecture, cli, extensions, refactoring]
---

# Summary

OverTruss gains a versioned, reviewable target-architecture file that declares the packages, layers, and dependency surface a Go module should have. The CLI snapshots the current graph, validates the target, and derives an ordered move plan. A separate move tool consumes that plan to perform automated refactoring, and `overtruss check` converges findings toward the declared target.

# Motivation

An agent that restructures code needs more than raw edges. It needs to see where the structure is tangled, plan moves against a declared intent, and apply those moves automatically. Today `overtruss graph` exports the current package graph as versioned JSON, and the `go.architecture.declared-import-edges` check holds a shrink-only allowlist of the current edge surface. But nothing captures the structure the module should become, and nothing turns that intent into an executable refactor plan.

This RFC makes restructuring a two-phase loop. A planning agent writes the target file. A later agent, possibly in a different session, reads the target and the current graph, gets an ordered plan, and applies it with a move tool. The same target then drives clean findings, so the allowlist no longer has to be maintained by hand.

# Detailed Design

## Artifacts

Three versioned artifacts make up the pipeline.

1. `truss/graph.json` — a snapshot of the current dependency graph. It reuses the existing `overtruss/go-import-graph/v1` schema and is committed so structural drift is visible in diffs.
2. `truss/architecture.yml` — the target. Its schema is `overtruss/architecture-target/v1`.
3. The plan artifact — a machine-readable move list. Its schema is `overtruss/architecture-plan/v1` and it is the contract the move tool consumes.

## Target schema

```yaml
schema: overtruss/architecture-target/v1
module: github.com/jrepp/overtruss
layers: [cmd, internal, go]
packages:
  cmd/overtruss: { layer: cmd, owner: cli }
  internal/engine: { layer: internal, owner: core }
edges:
  - { from: cmd/overtruss, to: internal/engine }
```

`layers` is ordered from outer to inner. Every package names its layer and an optional owner.

### Layer matrix

A line cannot express two sibling layers. For example, a client and a server must not import each other, and a tooling layer may import both. A v2 target can therefore replace `layers` with a `may_import` matrix:

```yaml
may_import:
  support: [support]
  contract: [support, contract]
  client: [support, contract, client]
  server: [support, contract, server]
  tooling: [support, contract, client, server, tooling]
```

Each key declares a layer, and its list is every layer it may import, its own included. A target sets `layers` or `may_import`, never both. The line stays the default and keeps its meaning. A package without a layer is exempt in both forms. The field is optional. A v2 reader that predates it rejects the file, so an older tool fails instead of skipping the rule.

`go/arch` owns the field. `(*Target).LayerOf`, `LayerAllows` and `LayerProblems` apply either form. `go/scan` measures through its own `LayerPolicy` interface, so the import bounds do not change. The `go.architecture.layer-edges` truss holds the code to the rule. It reports each import between placed packages that the rule refuses, keyed `FROM -> TO`. It spans nested modules under the root module path and excludes tests. An audit leaves it out when no layer rule is declared; an enforced gate then fails closed, and an unsound rule always reports not-run. The full contract is in [docs/architecture.md](../../docs/architecture.md#layer-rule-a-line-or-a-matrix). `edges` is the target dependency surface: every `from` to `to` edge the module should have. Anything else in the current graph is a candidate for removal.

## Commands

- `overtruss architecture init` writes `truss/graph.json` and seeds `truss/architecture.yml` so the target matches the current graph, with layers left empty. An existing module adopts the pipeline with zero declared drift.
- `overtruss architecture validate` checks the target is sound: the edge graph is acyclic, every edge respects the declared layer order, and every package and edge reference resolves. It exits non-zero and names each violation.
- `overtruss architecture plan` diffs the current graph against the target and emits the plan artifact plus a human report. Moves are ordered and risk-labeled.
- `overtruss check` later reads the target so `go.architecture.declared-import-edges` converges toward the declared surface instead of a hand-edited allowlist.

## Plan schema

```json
{
  "schema": "overtruss/architecture-plan/v1",
  "module": "github.com/jrepp/overtruss",
  "moves": [
    { "kind": "create-package", "dir": "internal/engine/core", "layer": "internal" },
    { "kind": "move-package", "from": "internal/engine", "to": "internal/engine/core" },
    { "kind": "merge-package", "from": "internal/legacy", "into": "internal/engine" },
    { "kind": "remove-edge", "from": "cmd/overtruss", "to": "internal/legacy", "review": false },
    { "kind": "add-edge", "from": "internal/engine", "to": "internal/reviewverdict", "review": true }
  ]
}
```

Move kinds are `create-package`, `move-package`, `merge-package`, `split-package`, `add-edge`, and `remove-edge`. `review: true` marks a move that changes the declared surface and therefore needs review before it becomes permanent.

## Move tool contract

The move tool is a downstream consumer of the plan artifact, not part of the CLI. It reads a plan plus a module root and applies the moves in order.

- `move-package` relocates a directory and rewrites Go import paths from `module/from` to `module/to`.
- `merge-package` moves files from `from` into `into` and updates import paths and package clauses.
- `split-package` is expressed as one or more `move-package` moves plus new package declarations.
- `add-edge` and `remove-edge` record intent; the tool rewrites imports only for moves that relocate code.
- Every move is idempotent: it skips work that is already satisfied, so a plan can be replayed after a partial run.
- After applying moves, the tool runs `overtruss graph` and `overtruss check` and reports remaining drift.
- A `review: true` move must not be applied silently. The tool either applies it and flags it for review, or stops and asks.

## Requirements Coverage

| Source requirement | Acceptance criterion | Disposition | Design section | Verification |
|--------------------|----------------------|-------------|----------------|--------------|
| FR-1 reviewable target | A versioned file declares packages, layers, and edges | Covered | Target schema | Unit parse test |
| FR-2 graph snapshot | `init` writes a graph that matches `overtruss graph` | Covered | Artifacts | CLI test |
| FR-3 sound target | `validate` exits non-zero with named violations | Covered | Commands | Fixture tests |
| FR-4 derived plan | `plan` emits ordered, risk-labeled moves | Covered | Plan schema | Fixture test |
| FR-5 automated moves | A move tool consumes the plan and is idempotent | Covered | Move tool contract | Move-tool test |
| FR-6 clean findings | `check` converges toward the target | Covered | Commands | `declared-import-edges` reads the target's edges |
| FR-7 layer matrix | A target can declare sibling layers and an everything-importing layer, and `check` reports code that crosses them | Covered | Layer matrix | `go.architecture.layer-edges` acceptance case and `go/arch` unit tests |

FR-6 landed after the artifacts and plan: `check` holds `go.architecture.declared-import-edges` to the target's declared edges when a target exists.

## Data Model Changes

Add a `go/arch` package that owns the target, plan, and move types plus their YAML and JSON codecs. The graph snapshot stays in `go/scan`, which already produces `DependencyGraph`. All three schemas are versioned strings so consumers can reject unknown shapes.

## Migration Strategy

`overtruss architecture init` seeds a target that equals the current graph, so adopting the pipeline changes no findings. Teams then edit the target to declare their intent. The hand-edited `go.architecture.declared-import-edges` allowlist is later generated from the target edges in FR-6.

## Technical Acceptance Criteria

### Technical contract for FR-1

- Source: agreed target file design.
- Given a valid `truss/architecture.yml`, when parsed, then the typed target has module, ordered layers, packages, and edges.
- On failure: the error names the file, line, and field.
- Verification: unit test for round-trip encode and decode.

### Technical contract for FR-3

- Given a target with a cycle, a layer violation, or a dangling reference, when `validate` runs, then it exits non-zero and prints each violation once.
- On failure: no partial output; the exit code distinguishes invalid input from internal error.
- Verification: fixture pairs for each violation class.

### Technical contract for FR-5

- Given a plan artifact and a module root, when the move tool runs twice, then the second run makes no changes.
- On failure: a move that cannot be applied stops the run and names the blocking move.
- Verification: a small module fixture whose moves are asserted before and after.

## Verification Plan

Unit tests cover target and plan round-trips. CLI tests cover `init`, `validate`, and `plan` on a fixture module. The move tool ships with its own test that applies a plan to a fixture module and checks the graph converges. The shared acceptance criteria of lint and peer review apply separately.

## Evidence and Review

`overtruss graph` and the `go/scan` dependency graph are verified today; this RFC builds on them. The target, plan, and move-tool schemas are planned and not yet built. If the move tool proves unable to rewrite imports reliably for a module with `replace` directives, the plan schema will need a `replace` note on affected moves.

# Drawbacks

A target file is a second source of truth next to the code. If it drifts from reality, findings mislead. `init` and `validate` bound that risk, but teams must keep the target in review.

# Alternatives

Keep the allowlist only and skip the target. That supports decoupling but cannot express "create this package" or "introduce this edge", so it cannot drive forward restructuring. The target generalizes the allowlist at low cost.

# Adoption Strategy

`overtruss architecture init` is opt-in and seeds a no-op target, so adoption is safe. Documentation in `docs/extensions.md` and the agent bootstrap describes the plan, target, execute, and check loop.

# Unresolved Questions

| Question | Owner | Blocking impact | Resolution or next step |
|----------|-------|-----------------|-------------------------|
| Should `split-package` be a first-class move or sugar over move-package? | OverTruss contributors | FR-5 | Decide during move-tool work |
| Does the move tool need to honor `replace` directives? | OverTruss contributors | FR-5 | Verify on a fixture module with replaces |

# Future Possibilities

The plan artifact can later drive a change-locality or impact report per move. The target file can also express ownership so dependabot-style tools route changes to the right owner.
