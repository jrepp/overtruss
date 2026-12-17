---
id: rfc-007
project_id: overtruss
doc_uuid: 70994031-3c55-4152-b5f2-a6c83e30a775
title: Unify language producers, core modularity, and custom check extensions
status: Implemented
author: OverTruss contributors
created: 2026-12-17T17:52:50Z
tags: [architecture, cli, extensibility, multi-language, rfc, rust]
---

# Summary

OverTruss grew from one Go binary into a fleet of native checkers for Go, Rust, Web, Node.js, JVM, and API contracts. Each check speaks a shared JSON schema, yet core crates, CLI entrypoints, and extension hooks drifted apart as new languages landed. This RFC lays out an eight-slice plan to close CI gaps, split the Go CLI package, generalize `overtruss-core`, add external command checks, and orchestrate every installed producer through one gate.

# Motivation

An audit of the OverTruss codebase surfaced concrete structural and extensibility bottlenecks:

1. **`cmd/overtruss` is at its file-count limit.** The package has 20 production `.go` files, hitting the `package_files: 20` block gate in [truss/registry.yml](../../truss/registry.yml). Both [workers.go](../../cmd/overtruss/workers.go) (936 lines) and [main.go](../../cmd/overtruss/main.go) (920 lines) sit just under the 1,000-line file limit.
2. **Duplicate in-process Go type loads.** Within a single run, [go/typed](../../go/typed/load.go) and [go/reach](../../go/reach/reach.go) each invoke `go/packages` separately in the same process.
3. **Rust catalog coupling in `overtruss-core`.** [rust/core/src/catalog.rs](../../rust/core/src/catalog.rs) hardcodes the 16 `rust.*` trusses, and [rust/core/src/run.rs](../../rust/core/src/run.rs) binds to that enum. Because of this, `overtruss-web` and `overtruss-node` duplicate run outcomes, map bundle builders, baseline status logic, and CLI flag parsers.
4. **Unlayered `overtruss_web` modules.** Root [Cargo.toml](../../Cargo.toml) maps `overtruss_rust` and `overtruss_node` submodules across `cli`, `rules`, `evidence`, and `model`, but lists only `overtruss_web` in `cli`. All 16 web submodules inherit the outermost layer and skip `forbid-effects` checks.
5. **Closed control enums block custom rules.** [internal/engine/registry.go](../../internal/engine/registry.go) and [internal/engine/check.go](../../internal/engine/check.go) restrict `Tool` and `WorkerKind` to built-in Go tools. External scripts that read `overtruss graph` cannot use `ratchet` baselines, `overtruss findings`, or the Truss Map.
6. **Manual polyglot orchestration and asymmetric modes.** Non-Go frontends cannot be governed by `truss/registry.yml` modes (`observe`, `ratchet`, `block`, `review`) or enforcement `points` (`pre-commit`, `ci`), and `overtruss` does not invoke sibling `overtruss-*` binaries automatically.
7. **Self-check and CI drift.** GitHub Actions omits `web-check` and `web-acceptance`, `contract-test` omits `overtruss-web map`, `just regression` omits `html.*` and `typescript.*`, and `overtruss-node` lacks an `exclude` config key to skip its own negative fixtures.

## Related Documents

- [ADR-001](../adr/adr-001-truss-identity.md): Language-prefixed truss codes as the join key across evidence and reports.
- [RFC-001](rfc-001-incremental-analysis-cache.md): Content-addressed analysis cache design for large repositories.
- [RFC-002](rfc-002-architecture-target.md): Declared Go architecture targets and automated package moves.
- [RFC-003](rfc-003-map-data-contract.md): The `overtruss/map/v1` bundle shared across language CLIs.
- [RFC-005](rfc-005-jvm-and-web-analysis.md): Typed evidence and upstream linter adapters for JVM and web projects.
- [RFC-006](rfc-006-api-contracts.md): Cross-language API contract IR and boundary checks.

# Detailed Design

## Target Architecture

Keep one clean split across every language: **producers** gather language facts and emit `truss-result/v1` or `overtruss/map/v1` evidence, while the **gate** ([internal/engine](../../internal/engine/registry.go)) evaluates that evidence against `truss/registry.yml`, shrink-only baselines, and review verdicts.

1. **Standalone producer protocol.** Every native CLI (`overtruss`, `overtruss-rust`, `overtruss-web`, `overtruss-node`) implements a uniform baseline surface: `version`, `list`, `llms`, `check [--all | CODE...]`, `audit [--json]`, `map [--data FILE]`, and `baseline CODE [--grow-reason TEXT]`. Each works standalone with zero registry in single-language projects.
2. **Generic Rust core (`overtruss-core`).** `overtruss-core` defines a `TrussSpec` trait instead of a Rust-only enum. All Rust-based producers (`overtruss-rust`, `overtruss-web`, `overtruss-node`) share one generic `run::result`, `map` builder, baseline evaluator, and CLI argument helper.
3. **Decomposed Go CLI.** `cmd/overtruss` becomes a thin command router. Go worker execution moves into a dedicated driver package, and report/allowance formatting moves into focused internal packages. `go/scan` and `go/typed` register checks through declarative `CheckSpec` tables rather than parallel switches.
4. **Open extension contract (`tool: command`).** `internal/engine` gains a `command` control tool. A repo-owned script can consume `overtruss graph` (or scoped paths) and emit JSON findings on stdout (`overtruss/findings/v1`), gaining `observe -> ratchet -> block` modes, baselines, and Truss Map support without forking OverTruss.
5. **Polyglot federation.** When `truss/registry.yml` lists non-Go trusses (or when `overtruss audit` / `map` runs in a polyglot root), `overtruss` discovers installed `overtruss-<lang>` binaries on `PATH`, runs them once per language, and evaluates all outcomes through one gate pass.

## Delivery Slices

Each slice ships as one or more small, reviewable pull requests with independent verification. Earlier slices remove structural blockers and test gaps before core refactors or new extension points land.

| Slice | Deliverable | Unblocks | Primary paths |
| --- | --- | --- | --- |
| 0 | Unified local and release CLI install (completed in checkout) | Local multi-CLI testing | `justfile`, `.github/workflows/release.yml`, `rust/*/Cargo.toml`, `README.md`, `docs/releasing.md` |
| 1 | CI parity, regression routing, `overtruss-node` exclusions, and `overtruss_web` layer rules | Safe refactoring across all four native CLIs | `.github/workflows/test.yml`, `justfile`, `Cargo.toml`, `rust/node/src/{config,tree}.rs`, `overtruss-node.json` |
| 2 | Split `cmd/overtruss`, share one Go typed load, and replace `scan`/`typed` switches with `CheckSpec` tables | Adding CLI and engine features without hitting file or size limits | `cmd/overtruss/`, `go/{scan,typed,reach}/`, `truss/architecture.yml` |
| 3 | Extract `TrussSpec` trait in `overtruss-core` and share run, map, and CLI harness across Rust producers | Zero-boilerplate checks and uniform CLI verbs in Rust/Web/Node | `rust/core/src/`, `rust/src/`, `rust/web/src/`, `rust/node/src/`, `cmd/gomove/` |
| 4 | Port static TypeScript import and API-contract checks into native `overtruss-node` | Zero-Node static TS checks and single-binary contract extraction | `rust/node/src/`, `typescript/`, `cmd/overtruss/contract*_test.go` |
| 5 | Add `tool: command` external controls and `overtruss/findings/v1` schema to `internal/engine` | Custom repo checks and third-party SARIF/linter wrappers in `registry.yml` | `internal/engine/`, `truss/schema/`, `examples/import-impact/`, `docs/extensions.md` |
| 6 | Registry-governed non-Go trusses and automatic `overtruss-*` producer orchestration | One `overtruss check` / `audit` / `map` workflow for polyglot repos | `internal/engine/`, `cmd/overtruss/`, `internal/trussmap/`, `truss/llms.txt` |
| 7 | Expand `shared-policies/v1`, config key aliases, and maintainer conformance to Web and TS | Enforced rule and default-limit parity across all languages | `truss/shared-policies.yml`, `scripts/maintainer*.go`, `scripts/shared_defaults.py` |

### Slice 0: Complete local and release CLI installation

- **Goal:** Install every standalone OverTruss binary (`overtruss`, `gomove`, `overtruss-rust`, `overtruss-web`, `overtruss-node`) via `just install` and ship matching release assets and `cargo-binstall` metadata.
- **Verification:** `just install` populates `~/.local/bin` with all five binaries using shared `target/` build artifacts; `just self-check` passes.

### Slice 1: Close CI, regression, and self-governance gaps

- **Goal:** Ensure OverTruss holds every shipped frontend to its own rules in CI before structural refactors begin.
- **Scope:**
  - Add `web-check` and `web-acceptance` jobs to [.github/workflows/test.yml](../../.github/workflows/test.yml), and expand `just web-check` to run the newer `css.design.*` and `a11y` checks against built site output.
  - Add `overtruss-web map` to `just contract-test` so [site/test/contract.mjs](../../site/test/contract.mjs) validates all four map producers.
  - Route `html.*` to `just web-acceptance` and `typescript.*` to TypeScript acceptance tests in `just regression`.
  - Add an `exclude` path-prefix list to `overtruss-node.json` (matching `overtruss-web.json`) and add a root `overtruss-node.json` excluding `rust/node/tests/fixtures` and `site/dist` so `overtruss-node audit .` runs clean on this repo.
  - Partition `overtruss_web::*` modules into `rules`, `evidence`, and `model` in root [Cargo.toml](../../Cargo.toml) so `overtruss-rust` enforces layer boundaries and `forbid-effects` on web check code.
- **Verification:** `just ci`, `overtruss-node audit .`, and `overtruss-rust check --all` pass with zero unexpected findings.

### Slice 2: Decompose `cmd/overtruss` and deduplicate Go type loading

- **Goal:** Drop `cmd/overtruss` well below the 20-file and 1,000-line gates, cut duplicate Go type-checking in half, and simplify Go check registration.
- **Scope:**
  - Move Go worker execution, `golangci-lint` claim wiring, and coverage scoping (`workers.go`, `lint_config.go`, `coverage_findings.go`) into an internal Go driver package, and move report and allowance rendering (`report.go`, `allowances.go`, `freeze_growth.go`) into focused internal packages. Update [truss/architecture.yml](../../truss/architecture.yml) and the import-edge baseline.
  - Share one `sync.OnceValues` `go/packages` load across `go/typed` and `go/reach` within a single CLI run so typed checks and reachability reuse one syntax and type graph.
  - Replace parallel `switch` tables in [go/scan/checks.go](../../go/scan/checks.go) and [go/typed/checks.go](../../go/typed/checks.go) with declarative `CheckSpec` slices carrying check ID, runner, default limits, baseline key mode, and site noun.
- **Verification:** `cmd/overtruss` holds 12 or fewer production `.go` files and no file over 600 lines; `just self-check`, `just go-unit`, `just truss-acceptance`, and `just journeys` pass; `overtruss check --point ci .` records one typed package load instead of two.

### Slice 3: Generalize `overtruss-core` across Rust producers

- **Goal:** Make `overtruss-core` truly language-neutral so `overtruss-rust`, `overtruss-web`, and `overtruss-node` share one implementation of audit outcomes, map bundles, baselines, and CLI verbs.
- **Scope:**
  - Move the 16 `rust.*` `Truss` variants from `overtruss-core` into `overtruss-rust`.
  - Introduce a `TrussSpec` trait in `overtruss-core` (`code`, `family`, `title`, `rule`, `fix`, `control`) and parameterize `run::{Run, outcome, result}` and `map` assembly over `T: TrussSpec`.
  - Delete duplicated `Run` / `AuditedRow` outcome and allowance code in `rust/web/src/{audit,bundle}.rs` and `rust/node/src/{bundle,main}.rs`.
  - Add a shared CLI flag/subcommand helper in `overtruss-core` (and add `gomove version` in `cmd/gomove`) so `version`, `list`, `llms`, `check --all`, `audit --json`, `map --data`, and `baseline` behave identically across tools.
- **Verification:** `just rust-test`, `just web-acceptance`, and `just contract-test` pass with existing golden JSON fixtures unchanged.

### Slice 4: Port static TypeScript checks into `overtruss-node`

- **Goal:** Run static TypeScript import and API-contract checks from the standalone `overtruss-node` binary without requiring Node.js or `typescript/node_modules`.
- **Scope:**
  - Port `typescript.architecture.restricted-named-imports`, `typescript.contract.validated-response-parse`, and `contract-extract` from [typescript/cli.mjs](../../typescript/cli.mjs) and [typescript/contract.mjs](../../typescript/contract.mjs) into `overtruss-node` over `oxc_parser`.
  - Keep [typescript/eslint.mjs](../../typescript/eslint.mjs) isolated for optional project-installed ESLint 10 runs per [RFC-005](rfc-005-jvm-and-web-analysis.md).
  - Switch `cmd/overtruss/contract_acceptance_test.go` and `just shared-conformance` to `overtruss-node`.
- **Verification:** Parity tests confirm identical `truss-result/v1` outcomes and `overtruss/api-contract/v1` observations on all existing fixtures; `just language-imports` and `go test ./cmd/overtruss -run Contract` pass.

### Slice 5: Open external check controls (`tool: command`)

- **Goal:** Let repositories register custom checks and external analyzers in `truss/registry.yml` with full baseline, gate, and Truss Map support.
- **Scope:**
  - Define `truss/schema/findings-v1.schema.json` (`key`, `file`, `line`, `weight`, `message`).
  - Add `ToolCommand` (`tool: command`) and `WorkerCommand` in `internal/engine`, supporting declared `argv`, `timeout`, and `stdin` input (`none`, `go-import-graph/v1`, `rust-item-graph/v1`, `api-contract/v1`, or changed paths).
  - Fail closed (`not_run` in results, exit 2 in direct checks) on non-zero command errors, timeouts, or invalid JSON.
  - Wire [examples/import-impact/check.py](../../examples/import-impact/check.py) into an end-to-end registry acceptance test and document the contract in [docs/extensions.md](../../docs/extensions.md) and [truss/llms.txt](../../truss/llms.txt).
- **Verification:** Unit and integration tests cover pass, violation, `ratchet` baseline, `allowances` diff, timeout, and malformed output; `just self-check` passes.

### Slice 6: Polyglot registry gating and producer orchestration

- **Goal:** Give polyglot repositories a single `overtruss check`, `overtruss audit`, and `overtruss map` workflow across Go, Rust, Web, Node, and API contracts.
- **Scope:**
  - Permit non-Go truss codes in `truss/registry.yml` backed by `tool: producer` (naming `overtruss-rust`, `overtruss-web`, `overtruss-node`, or `overtruss-jvm`).
  - Pass registry-configured `limits` and path scopes to the producer, ingest its `truss-result/v1` outcomes, and evaluate `observe`, `ratchet`, `block`, and `review` verdicts in `internal/engine`.
  - In `overtruss audit` and `overtruss map` without a registry, detect root project markers (`go.mod`, `Cargo.toml`, `overtruss-web.json`, `package.json` / `overtruss-node.json`) and invoke available `overtruss-*` producers on `PATH` (or print an install hint when missing).
  - Keep standalone zero-registry operation in every `overtruss-*` binary unchanged.
- **Verification:** End-to-end polyglot journey in `test-support/overtruss-journeys.sh` plus dogfooding a combined check on OverTruss itself; `just truss-manual` and `truss/llms.txt` updated.

### Slice 7: Shared-policy catalog and config normalization

- **Goal:** Bring all languages and shared rules under `overtruss/shared-policies/v1` conformance and align configuration keys.
- **Scope:**
  - Add `css` and `html` to [truss/shared-policies.yml](../../truss/shared-policies.yml) and add `css`, `html`, and `typescript` fixture adapters to [scripts/maintainer_acceptance.go](../../scripts/maintainer_acceptance.go).
  - Register existing multi-language rules (`complexity.parameter-limit`, `errors.empty-catch`, Go's `architecture.acyclic-modules`, and boundary validation controls) in `truss/shared-policies.yml`.
  - Accept canonical snake_case limit names (with kebab-case aliases preserved for backward compatibility) in `overtruss-web.json`, `overtruss-node.json`, and `overtruss-java.properties`, verified by `scripts/shared_defaults.py`.
- **Verification:** `just maintainer audit`, `just maintainer-test`, `just shared-conformance`, and `just capabilities` pass with zero unindexed multi-language rules.

## Technical Acceptance Criteria

| Criterion | Contract | Verification |
| --- | --- | --- |
| AC-1: Package and layer budgets | `cmd/overtruss` stays under 15 production files and 600 lines per file; all `overtruss_web` rules/model modules pass `forbid-effects`. | `overtruss check --strict --point ci .` and `overtruss-rust check --all` |
| AC-2: Single Go typed load | Running typed checks and `go.reachability.unreachable-code` in one invocation executes `packages.Load` once. | Unit test counting loader invocations in Go driver package |
| AC-3: Byte-compatible schemas | Refactoring `overtruss-core` preserves `truss-result/v1` and `overtruss/map/v1` output shapes across Rust, Web, and Node. | Golden tests in `rust/core/tests/goldens.rs`, `rust/web/tests/map.rs`, and `just contract-test` |
| AC-4: Fail-closed external commands | A `tool: command` process that times out, exits with error, or prints invalid JSON yields `not_run` and never passes a strict gate. | Engine unit tests and CLI acceptance test |
| AC-5: Backward-compatible standalone CLIs | Existing single-language `overtruss-rust`, `overtruss-web`, and `overtruss-node` invocations without `truss/registry.yml` keep working unchanged. | Existing Rust, Web, and Node acceptance suites |

# Drawbacks

- Moving files out of `cmd/overtruss` touches internal import edges, requiring a one-time update to `truss/architecture.yml` and its baseline.
- Supporting both snake_case and kebab-case config keys in JSON/properties files adds small serde alias annotations until v1.0 deprecates legacy spellings.
- Polyglot producer orchestration spawns child binaries on `PATH`, so version skew between `overtruss` and `overtruss-rust` must be surfaced clearly in `producer` metadata and diagnostics.

# Alternatives

## Alternative 1: Compile every analyzer into one CGo/FFI binary

Linking Go (`go/packages`) and Rust (`ra_ap_*`, `oxc_*`, `lightningcss`, `html5ever`) into a single binary via CGo would break zero-CGo cross-compilation in `.github/workflows/release.yml` and balloon binary size for single-language Go users (`go tool overtruss`). Keeping standalone binaries connected by versioned JSON schemas preserves fast `go tool` adoption and zero-CGo builds.

## Alternative 2: Keep each language CLI completely independent

Leaving `overtruss-rust`, `overtruss-web`, and `overtruss-node` disconnected avoids registry changes, but forces polyglot repositories to maintain N bespoke CI scripts, N config conventions, and no unified `observe -> ratchet -> block` promotion flow.

# Adoption Strategy

Each slice is additive and non-breaking for existing consumers:

1. Slices 0–3 are internal build, CI, and modularity improvements; existing `go tool overtruss` and `overtruss-*` commands keep identical flags and schemas.
2. Slice 4 keeps `node typescript/cli.mjs` working as a thin shim or ESLint bridge while moving static checks into `overtruss-node`.
3. Slices 5–7 are opt-in registry capabilities (`tool: command` and non-Go `truss/registry.yml` entries); single-language repositories need no config migration.

# Unresolved Questions

| Question | Owner | Blocking impact | Resolution or next step |
| --- | --- | --- | --- |
| Should `overtruss` require exact producer version parity (`overtruss` == `overtruss-rust`) in `--strict` mode, or only major/schema compatibility? | OverTruss maintainers | Blocks Slice 6 `--strict` behavior only | Default to schema compatibility with a warning on version mismatch; decide strictness before Slice 6 |
| Should `tool: command` accept SARIF 2.1.0 directly in addition to `overtruss/findings/v1`? | OverTruss maintainers | Non-blocking (can ship `findings/v1` in Slice 5 and a SARIF adapter later per RFC-005) | Prototype `findings/v1` first |
