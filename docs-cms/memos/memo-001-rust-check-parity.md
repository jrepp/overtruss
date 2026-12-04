---
title: Rust check parity with Go, built on whole-program graph and type analysis
author: Jacob Repp
created: 2026-12-03T18:17:33Z
tags: [analysis, memo, parity, reachability, rust]
id: memo-001
project_id: overtruss
doc_uuid: 67a0ab51-35b3-4aa4-a596-0d20572ceda6
---

# Overview

When this memo was written, the Go catalog held 67 trusses and the Rust executable held 3, all reading only `cargo metadata`. Rust had no syntactic, typed, reachability, delegated-lint or coverage control. The analysis below is kept as written; [Status since this memo](#status-since-this-memo) records what has been built.

A spike shows the gap can close on the stable toolchain. The rust-analyzer library crates (`ra_ap_*`) load a whole Cargo workspace with its dependencies and standard library, resolve names and infer types, and yield a cross-crate call graph. On this repository the load and graph took 1.6 seconds.

Of the 67 Go trusses, 33 need a native Rust check, 20 are covered by claiming Clippy or rustc lints, 5 are already refused by the compiler, 7 have no Rust meaning, and 2 are language-neutral review gates. Rust can also carry checks Go cannot express. The recommendation is one fact-extraction layer on `ra_ap_hir`, a Clippy claims tier that mirrors the golangci-lint tier, and a compiler-driver tier deferred until a check needs it.

# Status since this memo

The Rust executable now has nine native trusses, listed by `overtruss-rust list`: the three `rust.workspace.*` dependency checks, five `rust.architecture.*` checks (`declared-layers`, `layered-imports`, `acyclic-modules`, `effect-free-layers`, `owned-api-types`) and `rust.reachability.unreachable-code`.

- **Fact layer.** `rust/src/facts.rs` loads the workspace, its dependencies and the standard library through the `ra_ap_*` crates and returns plain records. It is the only module that names an `ra_ap_*` type. `overtruss-rust graph` prints the facts as `overtruss/rust-item-graph/v1`. Loading needs `rustup component add rust-src`.
- **Layer declaration.** Layers are declared in the root `Cargo.toml` under `workspace.metadata.overtruss.architecture.layers`, with no separate registry file.
- **Audit and map.** `overtruss-rust audit` runs every check over one load and prints an inventory, or `truss-result/v1` with `--json`. `overtruss-rust map` writes the `overtruss/map/v1` bundle.
- **Shared contract.** Both CLIs emit the same `overtruss/map/v1` bundle, and `just contract-test` holds both to the schema (steps 1 and 2 of [RFC-003](../rfcs/rfc-003-map-data-contract.md)).
- **Acceptance.** `rust/acceptance.yml` indexes one case per truss in the `truss-acceptance/v1` schema, each with a rejected and an accepted workspace. A test fails when a truss has no case.
- **Releases.** One Cargo version covers both CLIs, and tags build one archive per target triple. See [Releasing](../../docs/releasing.md).

Not built yet: the native engine (registry, modes, baselines, allowances, enforcement points and plan), the Clippy claims tier, coverage, and the shared HTML pages (RFC-003 steps 3 and 4). The parity matrix marks the three rows now built. The other native trusses have no row in it. The matrix verdicts are otherwise unchanged.

# Context

OverTruss names each check with a truss code and joins the implementation, acceptance case, findings and baseline on that code. The Go side runs five kinds of control.

| Go control | Evidence | Trusses |
| --- | --- | --- |
| `scan` | `go/ast` per file, no types | 10 |
| `go-analysis` | `go/types`, one type-check of the module | 17 |
| reachability | SSA and rapid type analysis from `main`, public API and tests | 2 (inside the 17) |
| `golangci-lint` | claimed linters, attributed by claim | 37 |
| coverage and review | cover profile, recorded verdicts | 3 |

At the time of writing, the Rust side was `rust/src/main.rs` and `rust/src/workspace.rs`, about 200 lines. It decoded `cargo metadata --no-deps` with serde and reported three dependency-declaration rules. It had no registry, mode, baseline or point; the Go engine in `internal/engine` owns those.

# Details

## Candidate backends

Each was judged on four questions: does it see the whole workspace, does it resolve types, does it see function bodies, and does it run on stable.

| Backend | Whole workspace | Types | Bodies | Toolchain | Verdict |
| --- | --- | --- | --- | --- | --- |
| `cargo metadata` (`cargo_metadata`, `guppy`) | crate graph only | no | no | stable | keep for manifest rules; add `guppy` for feature and platform graphs |
| `syn` 3 | no | no | syntax | stable | skip; it drops ordinary comments, which two governance checks need |
| `ra_ap_syntax` | no | no | lossless syntax, comments kept | stable | syntax tier; arrives with the next row |
| `ra_ap_hir` with `ra_ap_load-cargo` 0.0.369 | yes, with dependencies and std | yes | yes, macro-expanded | stable | primary backend |
| `rust-analyzer scip` and the `scip` crate | yes | symbol strings only | references, not typed calls | stable | fallback; decoupled but too weak for type rules |
| rustdoc JSON (`rustdoc-types` 0.61, format 61) | per crate | signatures fully resolved | no | unstable flag; works on stable with `RUSTC_BOOTSTRAP=1` | optional cross-check for API-shape rules |
| `cargo clippy --message-format=json` | per crate | yes | yes | stable | delegated-lint tier, same role as golangci-lint |
| rustc driver (`rustc_private`, `dylint_linting` 6.4, `rustc_plugin`) | per crate; mono-item collector is whole-program for a binary | yes, authoritative | MIR, drop and borrow facts | pinned nightly | deferred precision tier |
| `cargo llvm-cov` | yes | n/a | n/a | stable | coverage tier |

## What the spike measured

The spike lives outside the repository. It linked the `ra_ap_*` crates, loaded a workspace, listed every function of local crates, and resolved each method call and path expression to its definition.

- A clean release build of the `ra_ap_*` dependency set took 38 seconds on this machine. The binary was 23 MB.
- Loading this repository with the standard library and extracting the graph took 1.6 seconds.
- Calls resolved across crates and into std with type-qualified names: `core_lib::<Wall>::now => std::time::<Instant>::now` and `core_lib::deep_dead => std::env::var`. An injected-clock or environment-read rule can therefore match the resolved definition, not a spelling.
- A call through `&dyn Clock` resolved to the trait method `core_lib::Clock::now`. Reaching the implementations needs one more step: enumerate `Impl::all_for_trait` and keep the types the program constructs. That is the same rapid type analysis the Go side runs.
- Return types printed resolved (`Option<Order>`, `Result<ExitCode, String>`), and `Function::is_test` identified test functions once `set_test` was on.
- `rust-analyzer scip .` indexed the sample workspace in 1.6 seconds, and rustdoc JSON returned resolved paths for every signature, including private items.

Three hazards appeared, and each shapes the design.

1. Without `sysroot: Discover` every std type printed as `{unknown}` and std calls did not resolve. The `rust-src` component is a hard requirement. Its absence must exit 2 as unavailable evidence.
2. The first run on this repository panicked with `Tried to use attached db, but no db is attached`. Type queries must run inside `hir_ty::attach_db`. This is undocumented API behavior of an unstable library.
3. The spike walked source syntax, so it would miss calls inside macro invocations such as `println!("{}", f())`. The real extractor must walk lowered bodies or descend into macro expansions.

The spike did not exercise procedural macros or build scripts. Both need `load_out_dirs_from_check` and a proc-macro server, which run project code the way `cargo check` does.

## Parity by family

Verdicts: **build** means a Rust analog is worth writing, **lint** means a Clippy or rustc lint claim covers it, **compiler** means rustc already refuses the code, **n/a** means the concept does not exist in Rust.

### Architecture and types

| Go truss | Rust analog | Backend | Verdict |
| --- | --- | --- | --- |
| architecture.layered-imports | Crates and modules depend inward along declared layers | hir use edges | built (`rust.architecture.layered-imports`) |
| architecture.declared-import-edges | Shrink-only allowlist of crate-to-crate and module-to-module edges | metadata, hir | build; item-level edges are finer than Go's import edges |
| architecture.package-file-limit | A module directory holds at most N source files | syntax | build |
| architecture.typed-store-access | No `dyn Any` downcast to find an optional capability | hir | build |
| architecture.owned-api-types | A crate's `pub` API names no type from a non-workspace crate | hir or rustdoc JSON | built (`rust.architecture.owned-api-types`) |
| types.named-data-shapes | `pub` API passes no `HashMap<String, serde_json::Value>` or `serde_json::Value` | hir | build |
| types.named-identifiers | `pub` API passes no identifier as bare `u64`, `String` or `&str` | hir | build |
| types.named-map-keys | A `HashMap<String, _>` is not built or indexed with string literals | hir | build |
| types.generic-round-trips | No `Box<dyn Any>` produced and downcast at once | hir | build |
| types.named-domain-values | A `pub` field named code, kind, mode, phase, role, state or status is not `String` | hir | build |
| architecture.package-cohesion | Disconnected components of a module's item-use graph | hir | build |
| architecture.type-size-limits | Method count across all `impl` blocks, field count | hir | build; hir sees impls in other files and modules |
| architecture.file-size-limit | Line count | syntax | build |
| architecture.no-reexports | `pub use` of an item another workspace crate owns | hir | build; a declared facade crate needs an allowance |
| architecture.package-contracts | Every crate and `pub` module has a `//!` contract; no `util` or `common` names | syntax, hir | build |

### Context, concurrency, lifecycle and state

Go's `context.Context` has no single Rust counterpart, so four context trusses do not transfer. Their intent, cancellation that reaches every task, maps to task ownership.

| Go truss | Rust analog | Backend | Verdict |
| --- | --- | --- | --- |
| context.roots-at-entrypoints | Runtimes (`Runtime::new`, `block_on`) are created only in `main` | hir | build |
| context.propagate-caller-context | none | | n/a |
| context.requests-carry-context | none | | n/a |
| context.pass-context-as-argument | none | | n/a |
| context.no-context-growth-in-loops | none | | n/a |
| concurrency.owned-goroutines | A `JoinHandle` from `tokio::spawn` or `thread::spawn` is joined, stored or aborted, never dropped | hir types | build; typed, where Go counts `go` statements |
| lifecycle.exit-only-from-main | `process::exit` and `abort` only in `main` | `clippy::exit` plus hir | lint |
| state.no-mutable-package-globals | No `static mut`; statics with interior mutability are reported | rustc `static_mut_refs`, hir | build |
| concurrency.no-redundant-loop-copies | none | | n/a |
| state.no-foreign-variable-reassignment | none; a foreign `static` cannot be assigned safely | | compiler |
| determinism.injected-clock | No resolved call to `Instant::now`, `SystemTime::now` or `chrono::Utc::now` outside entrypoints | hir, or `clippy::disallowed_methods` | build |
| configuration.read-at-entrypoints | No resolved call to `std::env::var`, `var_os` or `vars` below the root | hir | build |
| output.use-assigned-streams | No `println!`, `eprintln!`, `dbg!` or `io::stdout()` in library crates | `clippy::print_stdout`, `print_stderr`, `dbg_macro` | lint |

### Errors

| Go truss | Rust analog | Backend | Verdict |
| --- | --- | --- | --- |
| errors.wrap-at-boundaries | A `pub fn` does not return another crate's error type unconverted | hir return types | build; a type fact in Rust, a dataflow guess in Go |
| errors.check-returned-errors | `unused_must_use` at deny, `clippy::let_underscore_must_use` | rustc, Clippy | lint |
| errors.no-panic-control-flow | No `unwrap`, `expect`, `panic!`, `todo!`, `unimplemented!` in production code | Clippy; hir reachability for panics reachable from public API | lint, then build |
| errors.preserve-error-identity | No matching on `err.to_string()`; `source()` is kept | `clippy::map_err_ignore`, hir | lint |
| errors.no-swallowed-errors | `Err(_) => Ok(..)` arms, `.ok()` discarded | hir | build |
| errors.consistent-error-returns | Error type naming; no `Result<Option<T>, E>` returning `Ok(None)` for failure | `clippy::error_impl_error`, hir | lint |

### Correctness, resources and security

| Go truss | Rust analog | Backend | Verdict |
| --- | --- | --- | --- |
| correctness.vet-diagnostics | rustc warnings at deny | rustc | lint |
| correctness.staticcheck-diagnostics | `clippy::correctness` and `clippy::suspicious` | Clippy | lint |
| correctness.compiles | `cargo check` passes; an unloadable crate is exit 2, never a skipped crate | cargo | build |
| correctness.duration-arithmetic | none; `Duration * Duration` does not type-check | | compiler |
| correctness.safe-slice-and-address-construction | none | | n/a |
| correctness.exhaustive-switches | No wildcard arm over an enum the workspace owns | `clippy::wildcard_enum_match_arm` scoped by hir ownership | build; the compiler already demands exhaustiveness, so the truss guards against `_` hiding new variants |
| types.checked-type-assertions | `downcast` results are handled, not unwrapped | Clippy `unwrap_used` | lint |
| correctness.no-wasted-assignments | `unused_assignments` at deny | rustc | compiler |
| resources.close-on-all-paths | none; `Drop` discharges on every path | | compiler |
| security.justified-exclusions | `unsafe` blocks carry a `SAFETY:` comment; advisories pass | `clippy::undocumented_unsafe_blocks`, `cargo deny` | lint |
| security.unambiguous-source-text | `text_direction_codepoint_in_literal`, `non_ascii_idents`, `uncommon_codepoints` | rustc | lint |

### Complexity, style, documentation and maintenance

| Go truss | Rust analog | Backend | Verdict |
| --- | --- | --- | --- |
| complexity.function-budgets | `cognitive_complexity`, `too_many_lines`, `too_many_arguments` | Clippy | lint |
| readability.explicit-long-function-returns | none; Rust has no naked return | | n/a |
| maintenance.resolve-debt-markers | `TODO`, `FIXME` comments; `clippy::todo` | syntax, Clippy | build |
| maintenance.no-duplicate-code | Token-sequence clone detection | syntax | build |
| documentation.comment-quality | `clippy::doc_markdown` and related | Clippy | lint |
| documentation.spelling | `typos` | external tool | lint |
| documentation.declaration-comments | A comment is a doc comment, a `SAFETY:` note or a directive | `ra_ap_syntax` | build |
| readability.name-repeated-literals | Repeated string literals | syntax | build |
| style.avoid-needless-conversions | `useless_conversion`, `useless_format` | Clippy | lint |
| style.idiomatic-code | `clippy::style` and chosen `pedantic` lints | Clippy | lint |
| style.consistent-loop-expressions | `needless_range_loop`, `manual_*` | Clippy | lint |
| testing.test-conventions | `tests_outside_test_module`, should-panic without message | Clippy | lint |
| testing.table-driven-cases | Repeated literal calls to one subject in a test | syntax | build |

### Reachability, coverage, governance and review

| Go truss | Rust analog | Backend | Verdict |
| --- | --- | --- | --- |
| reachability.unused-declarations | rustc `dead_code` at deny | rustc | compiler |
| reachability.unreachable-code | Every function is reached from a binary `main` or the external API of a published crate, across the workspace | hir call graph with trait-impl resolution | built (`rust.reachability.unreachable-code`) |
| reachability.unused-parameters-and-results | `unused_variables`, `clippy::unused_self`, `unnecessary_wraps` | rustc, Clippy | lint |
| testing.cover-exported-api | Every external API function is reached from a `#[test]` | hir call graph | build |
| testing.package-coverage-target | Per-crate line coverage from `cargo llvm-cov --json` | coverage | build |
| governance.record-suppressions | Each `#[allow]`, `#[expect]` and `#![allow]` has an allowance tied to its item | `ra_ap_syntax` | build |
| governance.explain-suppressions | `clippy::allow_attributes_without_reason`, `allow_attributes` | Clippy | lint |
| review.generation-residue | Language-neutral | review gate | reuse |
| review.shared-design-patterns | Language-neutral | review gate | reuse |

### Totals

| Verdict | Count |
| --- | --- |
| built (native Rust check exists) | 3 |
| build (native Rust check still to write) | 30 |
| lint (Clippy or rustc claim) | 20 |
| compiler (already refused) | 5 |
| n/a | 7 |
| reuse | 2 |

The three `rust.workspace.*` trusses have no Go counterpart and stay. The built count is 3 of the 67 rows; the other six native trusses have no row above, and the matrix still sums to 67.

## Where Rust can do better than Go

These follow from the type system and the crate model, and have no Go truss today.

- **Workspace-wide unused `pub`.** rustc's `dead_code` stops at the crate boundary, so a `pub` item no other workspace crate uses is invisible to it. The hir reference graph finds it. For an application workspace this is exact, because no outside importer exists.
- **Item-level dependency surface.** The Go graph records package imports. The Rust graph can record which items cross each module and crate edge, so the allowlist states what a boundary carries, not only that it exists.
- **Typed error boundary.** `Result<T, E>` puts the error type in the signature. A foreign `E` in a `pub fn` is a fact, with no dataflow approximation.
- **Unsafe budget.** Count `unsafe` blocks, `unsafe fn` and `unsafe impl` per crate and ratchet them. Add `unsafe` reachable from public API through the call graph.
- **Async hazards.** A lock guard held across `.await`, blocking calls reachable from an `async fn`. Clippy covers the first; the call graph covers the second.
- **Feature and version hygiene.** `guppy` exposes the feature graph: duplicate versions of one crate, features no member enables, a default feature that pulls in a layer the crate may not depend on.
- **Semver.** `cargo-semver-checks` runs on rustdoc JSON and can gate a release on API compatibility. The Go release pipeline has `versioncheck` only for the tag format.
- **Panic reachability.** With the call graph, report public API functions from which a `panic!`, `unwrap` or slice index is reachable, in place of counting sites.

## Limits of the primary backend

- `ra_ap_*` has no stable API. Versions are `0.0.x`, published weekly, and break without notice. The `attach_db` panic above is an example.
- rust-analyzer's type inference is not rustc's. It can leave a type `{unknown}` where rustc would not. A check must treat an unknown type as unavailable evidence and count it, never as a pass.
- The call graph is over generic HIR, not monomorphized MIR. A call through a type parameter resolves to the trait method, and implementations are added by enumeration. This over-approximates reachability, which is the safe direction for a dead-code rule and the unsafe direction for a "panic is unreachable" claim.
- Function pointers and closures need the conservative rule the spike used: any path that names a function is an edge.
- Checks that need drop order, borrow facts or exact monomorphization belong to the compiler-driver tier. None of the 33 native checks above needs it.

# Recommendations

1. **Build one fact layer on `ra_ap_hir`.** Add a module that loads the workspace once and returns owned facts: crates, modules, items with visibility and resolved signatures, use edges, call edges and source spans. Checks read facts and never touch an `ra_ap` type. This confines the API churn to one file, makes the facts cacheable under RFC-001, and lets fixtures assert on facts. Pin `ra_ap_*` with `=` and upgrade deliberately. Depends on: the spike results. Reversed by: inference leaving more than a few percent of signatures unknown on a real workspace with procedural macros.
2. **Export the facts.** Add `overtruss-rust graph` with a versioned schema such as `overtruss/rust-item-graph/v1`, the counterpart of `overtruss/go-import-graph/v1`. Extensions and the Truss Map then work for Cargo workspaces.
3. **Land reachability first.** `rust.reachability.unreachable-code` and `rust.testing.cover-exported-api` exercise the whole pipeline: loading, call edges, trait-impl resolution, roots and test detection. They are also the checks where Rust tooling is weakest today. Port the root rules from `go/reach`: binary `main`, external API of publishable crates, tests as a separate root set.
4. **Then the API-shape checks, then body checks.** The ten architecture and type rules read signatures only and are low risk. The clock, environment, spawn-ownership and error-swallowing rules read bodies and come next.
5. **Add a Clippy claims tier.** Mirror the golangci-lint contract: a truss claims named lints, one `cargo clippy --message-format=json` run serves all claims, and no two trusses claim the same lint. This closes 20 rows with configuration and fixtures.
6. **Defer the compiler driver.** A pinned nightly and `rustc_private` cost every adopter a toolchain install. Adopt it only when a wanted check needs MIR.
7. **Give Rust its own gate.** Modes, baselines, allowances and points live in the Go engine, and the Rust executable only prints findings. The decision below settles ownership; the Rust engine is not built.

## Decision: each language owns a complete OverTruss

Each language gets a complete native OverTruss with its own engine. No language's users consume another language's packages, so Rust users do not install Go and the Go CLI does not drive `overtruss-rust` as a worker. Truss codes are aligned by name across languages when the goal matches, for example `rust.architecture.layered-imports` and `go.architecture.layered-imports`. The shared pieces are the contracts, not the code: `truss-result/v1`, `overtruss/map/v1` and the acceptance schema. The cost is that registry, mode, baseline, allowance and point logic must be written again in Rust.

## Open questions
- Is a 23 MB binary and a 38-second dependency build acceptable for the `rust-test` lane and for `cargo install`?
- Should procedural macros and build scripts load by default? Loading them runs project code. Skipping them leaves derive-generated items out of the graph.
- Which crates count as public API roots: every `pub` item of every library crate, or only crates with `publish` enabled?

# References

- [Go acceptance index](../../go/acceptance.yml)
- [Truss registry](../../truss/registry.yml)
- [Go reachability analysis](../../go/reach/reach.go)
- [Native Rust checker](../../rust/README.md)
- [RFC-001 incremental analysis cache](../rfcs/rfc-001-incremental-analysis-cache.md)
- [rust-analyzer library crates](https://crates.io/crates/ra_ap_hir)
- [rustdoc JSON types](https://crates.io/crates/rustdoc-types)
- [Dylint](https://crates.io/crates/dylint_linting)

# Appendix

## Spike method

Versions: cargo and rust-analyzer 1.99.1, `ra_ap_*` 0.0.369, rustdoc JSON format 61. Host: aarch64 macOS.

The loader configuration that produced resolved std types:

```rust
let cargo = CargoConfig {
    all_targets: true,
    set_test: true,
    sysroot: Some(RustLibSource::Discover),
    ..Default::default()
};
let load = LoadCargoConfig {
    load_out_dirs_from_check: false,
    with_proc_macro_server: ProcMacroServerChoice::None,
    prefill_caches: false,
    num_worker_threads: 1,
    proc_macro_processes: 1,
};
let (db, _vfs, _) = load_workspace_at(root, &cargo, &load, &|_| {})?;
hir_ty::attach_db(&db, || extract(&db));
```

Edges came from `Semantics::resolve_method_call` on each method call and `Semantics::resolve_path` on each path that resolved to a function. The sample workspace had two crates, a trait with one implementation, a `dyn` call, a chain of two uncalled functions, and one function called only from a test.
