# Review: gomove move-tool against the plan contract

Scope: branch `spec/move-tool` (commits `09a2376`, `b2f77cf`, `ec8027f`,
`8f8d18c`, `311609d`) — `internal/move` and `internal/testworkspace` — against
the `overtruss/architecture-plan/v1` move kinds and the RFC-002 move-tool
contract.

## Verdict

The move engine's foundations are strong: an afero filesystem seam with a
compile-verified test harness, idempotent directory relocation and same-name
flattening with subpackage-aware import rewriting, and a real type-aware
crossing analysis. But the plan contract and the engine do not yet connect: the
plan cannot express destinations for merge/rename/split, and the engine is
missing the rewrite half (MoveFamily) and any import add/remove capability.
Three gaps block wiring the CLI.

## Move-kind coverage

| Plan move kind | gomove capability | Status |
|---|---|---|
| `create-package` | mkdir only | trivial, no engine |
| `move-package` | `MovePackage` | engine ready; **plan never emits it** |
| `merge-package` | `MergePackage` (same-name) | engine ready; **plan emits `Into` empty** |
| `split-package` | `MoveFamily` (rewrite) | **not implemented** |
| `add-edge` | import insertion | **not implemented** (intent only) |
| `remove-edge` | import removal | **not implemented** (intent only) |

## Findings

### G1 — Plan and engine disagree on destinations (blocking)

`go/arch.PlanGraph` emits `merge-package` with only `From` set (`Into` is empty)
and never emits `move-package` or `split-package`. `MergePackage` requires an
`intoDir`, and `MovePackage` requires a `toDir`. So no plan move can be mapped
to the engine with a destination today. This is the concrete form of pipeline
finding H2: the target schema has no field that declares "package X becomes Y"
or "X merges into Y".

Recommendation: extend `truss/architecture.yml` with an explicit
`rename`/`merge`/`split` declaration, then make `PlanGraph` emit
`move-package`/`merge-package` with real destinations and `split-package`.

### G2 — MoveFamily (the rewrite half) is missing (blocking)

`Analyze` produces the read-only crossing report (family-declared names used
outside, and outside-declared names the family uses), which is the hard part.
But there is no rewrite step: export unexported names a stayer uses, qualify
out-crossings, rewrite references, and refuse an import cycle the move would
introduce. Cross-name `MergePackage` and all of `split-package` depend on it.

Recommendation: land `MoveFamily` (port of gomove's `move.go`/`rewrite.go`,
policy stripped) before wiring the CLI, since `split-package` is the move kind
the feature exists to drive.

### G3 — `add-edge`/`remove-edge` have no engine (blocking)

The RFC says these "record intent; the tool rewrites imports only for moves
that relocate code". But the plan's `remove-edge` is the primary clean-findings
driver: the plan lists edges to delete, and nothing can delete the import
statement that still references the other package. `MovePackage`/`MergePackage`
only rewrite imports as a side effect of relocation.

Recommendation: decide whether remove-edge stays an intent marker (agent edits
by hand) or gets an import-removal step; document it, because the "prove the
loop" task depends on the answer.

### G4 — `MovePackage` does not rewrite the package clause (medium)

`MovePackage` relocates files and rewrites import paths but leaves `package x`
unchanged. A directory rename that also changes the package name (the common
case when the directory and package name must stay in sync) produces a
compiling but misnamed package. `MergePackage` does check package-name equality
and refuses a mismatch; `MovePackage` does not.

Recommendation: after a move, verify the package clause against the destination
(and rewrite it when the target declares a new name), or refuse the move.

### G5 — The plan cannot express file-family granularity (medium)

`MovePackage`/`MergePackage` operate at directory granularity, matching the
plan's directory-based moves. But `MoveFamily` operates on a subset of files
within a package, and nothing in the target schema or plan can declare a
file-family split. Even after MoveFamily lands, the plan cannot drive it.

Recommendation: extend the target (or plan) with file-level move declarations,
or constrain `split-package` to whole-directory splits for the first integration.

### G6 — Two-phase disk orchestration is the CLI's burden (medium)

`Analyze` runs `go/packages` and needs a real module on disk; `MovePackage`/
`MergePackage` edit an afero in-memory filesystem. `internal/testworkspace`
already materializes to disk for compilation. The CLI must own this loop:
materialize → analyze → apply to afero → re-materialize → `go build`/`vet`
→ `overtruss graph` + `check`. It is not yet built.

### G7 — Plan-level idempotency is unbuilt (medium)

`MovePackage`/`MergePackage` are individually idempotent, but there is no
plan-level replay: after a partial run, the CLI must skip moves already
satisfied rather than erroring on "source no longer exists".

### G8 — `review` flags are not honored (medium)

`add-edge` (and future surface-changing moves) carry `review: true`. The RFC
requires the tool to stop or flag these. No CLI exists to honor it yet.

## Confirmed strengths

- `internal/testworkspace` is the right acceptance shape: in-memory fixture →
  apply → materialize → `go build`/`vet`/`test`, so moves are proven to compile.
- `MovePackage`/`MergePackage` are idempotent and rewrite imports for
  subpackages via prefix matching.
- `MergePackage` refuses unsafe operations: cross-name, subdirectory, and name
  collisions.
- `Analyze` correctly classifies package-level names and methods, exported vs
  unexported, with per-file use counts — the foundation MoveFamily needs.

## Build order to close the gaps

1. Rebase `spec/move-tool` onto the current `spec/architecture-target` so the
   `go/arch` `Plan`/`Move` types exist for the CLI.
2. Extend the target schema with rename/merge/split destinations and teach
   `PlanGraph` to emit them (closes G1, G5, and pipeline H2).
3. Land `MoveFamily` (rewrite) for cross-name merge and split (closes G2).
4. Decide and implement `add-edge`/`remove-edge` (closes G3).
5. Build the CLI: parse plan → dispatch → materialize/analyze/apply → verify →
   honor `review` and plan idempotency (closes G6–G8).
