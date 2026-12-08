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
   list. `gomove` consumes supported moves, relocates files and rewrites imports.
   Run project tests and rescan the graph to verify the result.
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
canonical form. `overtruss architecture validate` checks soundness: unknown
packages and layers, declared edges that cross the layer rule, and cycles.

## Layer rule: a line or a matrix

A target states its layer rule in one of two forms. Use one form only; a
target that sets both fails validation.

`layers` is a straight line, outer to inner. It is the default, and its
meaning is unchanged: a package may import its own layer or a deeper one.

`may_import` is a matrix. Each key declares a layer, and its list names every
layer that a package of that layer may import, its own layer included. The
matrix can say what a line cannot. Two layers can be siblings that neither
imports. One tooling layer can import every layer while no layer imports it.

```yaml
schema: overtruss/architecture-target/v2
module: example.com/service
may_import:
  support: [support]
  contract: [support, contract]
  client: [support, contract, client]   # client and server are siblings:
  server: [support, contract, server]   # neither lists the other
  tooling: [support, contract, client, server, tooling]
packages:
  client/sdk: {layer: client}
  internal/store: {layer: server}
  internal/testkit: {layer: tooling}
```

A layer that leaves itself out of its own list forbids imports between its
own packages. Every layer named in a list must be a key. A package with no
layer is exempt from the layer rule in both forms.

`may_import` is an optional v2 field. A v2 binary that predates it rejects the
file as an unknown field, so an older tool fails instead of skipping the rule.

### Checking the code against the layer rule

`overtruss architecture validate` judges the declared `imports`. The
`go.architecture.layer-edges` truss judges the code. It reports each import
between two placed packages that the layer rule refuses, whichever form the
target uses. The key is `FROM -> TO`, the same key as
`go.architecture.declared-import-edges`. The finding names both layers. Test
files are left out. The check spans modules nested below the root when their
import paths lie under the root module, so a matrix can separate a nested
client module from the server. If the repository has no target, or a target
without a layer rule, an audit leaves the truss out and names the reason. A
gate that enforces the truss reports it as not run, and an enforced point
fails closed. An unsound layer rule is never left out. It reports not run in
both.

### Owners, interfaces and import bounds

- `go/arch` owns the schema. `Target.MayImport` holds the matrix.
  `(*Target).LayerOf(dir)` returns a package's layer.
  `(*Target).LayerAllows(from, to)` applies whichever form is declared.
  `(*Target).LayerProblems()` lists the soundness faults that would make the
  rule meaningless: both forms set, an undeclared layer on a package, or an
  undeclared layer in a list. `Validate` includes those faults.
- `go/scan` owns the measurement. It defines the consumer interface
  `scan.LayerPolicy` (`LayerOf`, `LayerAllows`) and
  `(*Tree).LayerEdges(policy, include)`, so it never imports `go/arch`.
  `CountWithLimits` and `FindingsWithLimits` reject `layer-edges` because the
  check needs a policy that they do not take.
- `cmd/overtruss` binds the two. It reads `truss/architecture.yml` and checks
  `LayerProblems`. Then it passes the target as the policy to every
  scan-check caller through one dispatch function.
- No import edge is added. `go/arch` imports `go/scan`, and `go/scan` imports
  only `internal/limits`, as before.

The target is Go-specific because its packages are module directories. Cargo
workspaces declare their own ordered layers in the manifest, and the Rust
`rust.architecture.layered-imports` check keeps the line form there. A matrix
for Cargo is not designed yet.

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

The `overtruss/architecture-plan/v1` format represents an ordered move list.
Its defined kinds are `create-package`, `move-package`, `merge-package`,
`split-package`, `add-edge`, and `remove-edge`; the current planner does not
emit package splits. A `review` flag marks a
move that changes the declared surface and therefore needs review. The `gomove` tool applies supported moves idempotently. Confirm convergence separately with `overtruss graph` and `overtruss check`; the schema also names operations that are not yet automated (see below).

## Automated package moves

The seed, validation and planning commands are implemented:

```sh
overtruss architecture init
# Edit truss/architecture.yml to describe the desired structure.
overtruss architecture validate
overtruss architecture plan
# Review .overtruss/architecture-plan.json, then apply supported moves.
go run github.com/jrepp/overtruss/cmd/gomove@latest .overtruss/architecture-plan.json
go test ./...
overtruss graph
overtruss check --strict --point ci .
```

Declare a relocation explicitly; the planner does not guess its destination:

```yaml
moves:
  - from: internal/oldstore
    to: internal/store
```

Update the target's `packages` and `imports` to use the destination as well.
Use `into` instead of `to` for a merge. `gomove` supports package creation,
whole-package relocation and merges of packages with the same Go package name.
Relocations rewrite affected import paths, including subpackages. They preserve
the Go package clause. Merges refuse name collisions and source subdirectories.

The planner validates the target and diffs it against the live graph. It writes
an ordered JSON artifact; review that artifact before applying it. `gomove`
stops at a `review: true` move unless `--force` is supplied, and supports replay
after a partial run. Applying a plan is not a transaction.

Package splitting is not implemented. `add-edge` and `remove-edge` entries
record intent; they do not independently rewrite imports or usages. Those edits
remain a separate refactoring step. `gomove --analyze FILE[,FILE...]` reports
boundary crossings for a file family but does not move that family.

Verification is separate from applying moves: run project tests, rescan the
graph, and run the configured structural checks. The move CLI prints this next
step rather than running it. `cmd/gomove/loop_test.go` exercises plan, move,
rescan and replay; the move-engine acceptance tests compile and test fixtures.
