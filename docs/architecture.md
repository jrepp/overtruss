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

`truss/architecture.yml` uses the `overtruss/architecture-target/v1` schema.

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

- `layers` is ordered from outer to inner. Every package names its layer.
- `packages` places each package directory in a layer and optionally names its
  owner.
- `edges` is the allowed dependency surface. An edge present in the current
  graph but absent here is a candidate for removal; an edge declared here but
  absent from the code is a candidate to introduce.

The Go types live in `go/arch`. `arch.Parse` reads a target and rejects an
unexpected schema or a missing module path, and `(*Target).Encode` writes the
canonical form. Soundness checks such as cycles and layer order are a later
step.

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
