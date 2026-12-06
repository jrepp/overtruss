# Declared architecture and refactoring

OverTruss can hold a Go module to a declared architecture: the packages it
should have, the layers they belong to, and the dependency surface between them.
A restructuring agent plans against that declaration instead of re-deriving the
graph, and a move tool applies the resulting plan.

## The loop

1. **Plan.** Read the current graph with `overtruss graph`, then write or edit
   `truss/architecture.yml` to declare the structure the module should have.
2. **Target.** The file names the packages, their layers and owners, and the
   allowed dependency edges.
3. **Execute.** Diff the current graph against the target into an ordered move
   list. A move tool consumes the list, relocates files, rewrites imports, and
   verifies the result.
4. **Check.** `overtruss check` converges findings toward the declared surface,
   so the allowlist does not have to be maintained by hand.

## Architecture target file

In `truss/architecture.yml`, read each package's `imports` list as the local
packages it may import directly. Adding or removing a permission changes one
list item. A YAML comment beside that item can explain the decision.

```yaml
schema: overtruss/architecture-target/v2
module: github.com/jrepp/overtruss
layers: [cmd, internal, go]
packages:
  cmd/overtruss:
    layer: cmd
    owner: cli
    imports:
      - internal/engine
  internal/engine: { layer: internal, owner: core }
```

- `layers` is ordered from outer to inner. A package can import a declared
  dependency in its own layer or a deeper one. Packages without a layer
  still use their explicit import lists.
- `packages` places each package directory in a layer and optionally names its
  owner.
- A package with no `imports` declares zero direct local imports. A package
  with no metadata or imports can be written as `internal/limits: {}`.
- Existing v1 files with a top-level `edges` list still work. New targets use
  v2. Older OverTruss binaries require v1.

The Go types live in `go/arch`. `arch.Parse` reads a target and rejects an
unexpected schema or a missing module path, and `(*Target).Encode` writes the
canonical form. Soundness checks such as cycles and layer order are a later
step.

## Reviewing OverTruss's own boundaries

The repository target assigns the gate, four Go analyzers and their shared
limits to layers. For example, `go/scan` may import `internal/limits` to
read a threshold. Adding `internal/engine` to that same import list would
let the scanner depend on the gate that judges its findings.
`overtruss architecture validate` rejects that change as
`measurement` → `gate`. It also rejects `internal/limits` →
`go/coverage`: reading a threshold should never require running an analyzer.

For a new direct import, review the added line under the importing package
in `truss/architecture.yml`. The self-check CI lane validates the target,
then checks the code against its declared imports. A change to the layer
order changes the rule for every package assigned to those layers.

## Graph snapshot

`truss/graph.json` is a snapshot of the current dependency graph in the
`overtruss/go-import-graph/v1` schema. `arch.WriteGraph` writes it, and
committing it makes structural drift visible in a normal diff.

## Plan and move artifacts

The plan emitted by the diff uses the `overtruss/architecture-plan/v1` schema: an
ordered list of `create-package`, `move-package`, `merge-package`,
`split-package`, `add-edge`, and `remove-edge` moves. A `review` flag marks a
move that changes the declared surface and therefore needs review. A move tool
consumes the plan idempotently and confirms convergence with `overtruss graph`
and `overtruss check`.

The commands that seed, validate, and plan are follow-on work; the file formats
and the `go/arch` codec are the contract they build on.
