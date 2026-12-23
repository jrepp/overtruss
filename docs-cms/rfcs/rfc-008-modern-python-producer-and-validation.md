---
id: rfc-008
project_id: overtruss
doc_uuid: 8d4c91f2-6b3e-4e8a-9c71-2a5f0e3d1b64
title: Native modern Python producer and polyglot validation integration
status: Draft
author: OverTruss contributors
created: 2026-12-23T16:25:00Z
tags: [architecture, cli, multi-language, python, rfc, rust]
---

# Summary

OverTruss ships native static producers for Go, Rust, Web, Node.js, and JVM projects, but lacks first-class structural checks for Python. This RFC introduces `overtruss-python` (`rust/python`), a zero-runtime static binary built on `overtruss-core` and a pinned Python 3.15 parser. It brings eleven `python.*` structural trusses, `pyproject.toml` (`[tool.overtruss]`) and `overtruss-python.json` configuration, polyglot CLI orchestration, and self-hosted validation of OverTruss's own Python scripts into CI.

# Motivation

Python services, CLI scripts, and ML workloads share repositories with Go, Rust, and TypeScript code. Today, OverTruss cannot audit or gate Python code without custom external scripts:

1. **No zero-environment Python analyzer.** Python projects often require virtual environments, native C extensions, or specific interpreter versions before linters can import modules. OverTruss needs one static binary that parses modern Python 3.12–3.15 syntax (PEP 695 generics and `type` aliases, PEP 701 f-strings, PEP 750 template strings, `match`/`case`, and `except*` groups) without running project code or requiring `.venv`.
2. **Missing shared-policy coverage.** Ten portable controls in `truss/shared-policies.yml` apply directly to Python (`acyclic-modules`, `file-size-limit`, `layered-imports`, `restricted-named-imports`, `parameter-limit`, `owned-tasks`, `read-at-entrypoints`, `validated-boundary-payload`, `injected-clock`, and `empty-catch`), yet Python has zero bindings in the capability matrix.
3. **Python-specific runtime hazards.** Discarded `asyncio.create_task()` handles allow garbage collection to cancel tasks mid-flight. Runtime imports mixed with `if TYPE_CHECKING:` guards obscure real load-time cycles. Unconstrained dependencies in PEP 621 `[project.dependencies]` or PEP 735 `[dependency-groups]` allow silent supply-chain drift.
4. **Ungoverned repository Python code.** OverTruss itself relies on Python scripts under `scripts/`, `test-support/`, and `examples/import-impact/`, none of which are audited by an OverTruss producer in `just ci`.

## Related Documents

- [ADR-001](../adr/adr-001-truss-identity.md): Language-prefixed truss codes as the join key across evidence and baselines.
- [RFC-003](rfc-003-map-data-contract.md): The `overtruss/map/v1` bundle consumed by shared Truss Map pages.
- [RFC-006](rfc-006-api-contracts.md): Boundary payload validation across services and clients.
- [RFC-007](rfc-007-unified-producer-and-extensibility-architecture.md): Generic `overtruss-core` producer traits and polyglot `tool: producer` federation.

# Detailed Design

## Producer Architecture (`overtruss-python`)

`overtruss-python` lives at `rust/python` as a Cargo workspace member and follows the four-layer Cargo architecture enforced by `overtruss-rust`:

- **`cli` (`overtruss_python`)**: Command router implementing the standard producer verbs (`version`, `list`, `llms`, `check CODE ROOT [POLICY.json]`, `check --all ROOT`, `audit [--json] ROOT`, `map [--data FILE] ROOT`, and `baseline CODE ROOT [--grow-reason TEXT]`).
- **`rules` (`overtruss_python::checks`, `overtruss_python::bundle`)**: Pure structural evaluators and `overtruss/map/v1` assembly with `forbid-effects` enforced.
- **`evidence` (`overtruss_python::facts`, `overtruss_python::tree`)**: File discovery, `pyproject.toml` workspace/package indexing, import resolution, and AST fact extraction. All `ruff_python_parser` and `ruff_python_ast` types stay isolated inside `src/facts.rs`.
- **`model` (`overtruss_python::catalog`, `overtruss_python::config`)**: `TrussSpec` implementation and dual configuration parsing with `forbid-effects` enforced.

Exit codes match sibling producers: `0` for clean runs, `1` for findings (or `not_run` checks during `audit`), and `2` for invalid configuration, syntax errors, or missing required declarations.

## Configuration Surface

Python projects configure OverTruss in either `[tool.overtruss]` inside `pyproject.toml` or `overtruss-python.json` at the audit root. When both files exist, `overtruss-python.json` overrides `[tool.overtruss]` only if `[tool.overtruss]` is absent; declaring `[tool.overtruss]` in `pyproject.toml` alongside `overtruss-python.json` exits `2` so policy has one unambiguous source of truth.

Supported keys accept both `kebab-case` and `snake_case` spellings:

| Key | Default | Purpose |
| --- | --- | --- |
| `file-lines` / `file_lines` | `1000` | Physical line ceiling per `.py` file (`1..=2147483647`). |
| `max-parameters` / `max_parameters` | `7` | Parameter ceiling per function or method, excluding `self`/`cls` receivers and `@overload` stubs. |
| `catch-comment-explains` / `catch_comment_explains` | `false` | Permit a comment inside an otherwise empty `except` or `except*` handler. |
| `forbid-type-imports` / `forbid_type_imports` | `false` | Enforce `forbid-imports` on imports guarded by `if TYPE_CHECKING:`. |
| `entrypoints` | unset | Root-relative path prefixes allowed to read `os.environ` or wall-clock time. |
| `forbid-imports` / `forbid_imports` | unset | Map of source path prefixes to forbidden path prefixes or package names, with `!` exceptions. |
| `restricted-imports` / `restricted_imports` | unset | List of `{files, except, module, name, reason}` adapter restrictions. |
| `exclude` | `[]` | Root-relative path prefixes skipped during tree walks. |

The file walker skips `.git`, `.overtruss`, `.venv`, `venv`, `__pycache__`, `.tox`, `.nox`, `.mypy_cache`, `.ruff_cache`, `.pytest_cache`, `build`, `dist`, `site-packages`, `node_modules`, `target`, `vendor`, and `.pyi` stub files.

## Module Resolution and Truss Catalog

Import resolution handles classic packages (`__init__.py`), `src/` layouts, PEP 420 implicit namespace directories, relative imports (`from . import`, `from ..pkg import`), and `[tool.uv.workspace]` member roots.

| Truss code | Shared policy | One finding counts |
| --- | --- | --- |
| `python.architecture.acyclic-modules` | `architecture.acyclic-modules` | One strongly connected production module cycle across top-level static imports, excluding `if TYPE_CHECKING:`, function-local imports, and test files. |
| `python.architecture.file-size-limit` | `architecture.file-size-limit` | One `.py` file exceeding `file-lines` physical lines. |
| `python.architecture.layered-imports` | `architecture.layered-imports` | One import from a `forbid-imports` source prefix to a forbidden path or package target not exempted by `!`. |
| `python.architecture.restricted-named-imports` | `architecture.restricted-named-imports` | One import or re-export of a restricted `module#name` symbol outside its `except` adapter files. |
| `python.complexity.parameter-limit` | `complexity.parameter-limit` | One `def` or `async def` (excluding `@overload` stubs and `self`/`cls` method receivers) exceeding `max-parameters`. |
| `python.concurrency.owned-tasks` | `concurrency.owned-tasks` | One bare expression statement spawning `asyncio.create_task`, `loop.create_task`, or `asyncio.ensure_future` whose task handle is discarded. |
| `python.configuration.read-at-entrypoints` | `configuration.read-at-entrypoints` | One `os.environ`, `os.environb`, or `os.getenv` read in production code outside declared `entrypoints`. |
| `python.contract.validated-boundary-payload` | `contract.validated-boundary-payload` | One production boundary site casting or annotating `.json()` with `typing.cast` / typed assignment or awaiting raw `request.json()` in a route handler without runtime validation. |
| `python.determinism.injected-clock` | `determinism.injected-clock` | One direct wall-clock call (`datetime.now`, `datetime.utcnow`, `date.today`, `time.time`, `time.time_ns`) in production code outside declared `entrypoints`. |
| `python.errors.empty-catch` | `errors.empty-catch` | One `except` or `except*` handler whose body is only `pass` or `...` (unless `catch-comment-explains` is set and a comment is present). |
| `python.workspace.dependencies-have-version-constraints` | native | One dependency in `pyproject.toml` (`project.dependencies`, `project.optional-dependencies`, or `dependency-groups`) lacking a version specifier or pinned revision. |

Every truss supports shrink-only baselines at `truss/baselines/CODE.txt` keyed by owning directory (or manifest directory for workspace checks).

## Validation Paths and Polyglot Integration

1. **Engine and Go CLI (`internal/engine`, `cmd/overtruss`)**:
   - Add `"overtruss-python"` to `engine.ValidProducer`.
   - Extend `overtruss audit --polyglot` to detect `overtruss-python.json` and `pyproject.toml` and invoke `overtruss-python`.
   - Extend `overtruss init` to accept a Python root (`pyproject.toml` or `overtruss-python.json`) alongside Go and Cargo roots, seeding `tool: producer` (`check: overtruss-python`) entries in `truss/registry.yml`.
2. **Shared Catalog and Maintainer Tooling**:
   - Add `python` to `truss/shared-policies.yml` and bind all ten shared rules.
   - Route `python.*` in `just regression`, `scripts/maintainer_acceptance.go`, `cmd/overtruss/shared_policies_test.go`, and `test-support/shared_policies.py` (`file-line-boundary` conformance workload).
3. **Map Contract, CI, Release, and Dogfooding**:
   - Validate `overtruss-python map` in `just contract-test` against `truss/schema/map-v1.schema.json`.
   - Package `overtruss-python` in `just install` and `.github/workflows/release.yml` (including static `*-musl` verification).
   - Modernize `scripts/*.py`, `test-support/*.py`, and `examples/import-impact/*.py` for Python 3.13+, add root `pyproject.toml` with `[tool.overtruss]`, and enforce `overtruss-python check --all .` in `just ci`.

## Technical Acceptance Criteria

| Criterion | Contract | Verification |
| --- | --- | --- |
| AC-1: Modern Python syntax support | `overtruss-python` parses Python 3.12–3.15 constructs (`type` aliases, PEP 695 generics, `match`/`case`, `except*`, PEP 701 f-strings, PEP 750 t-strings) with zero Python runtime. | Unit tests in `rust/python/src/facts.rs` and CLI validation in `test-support/test_python_validation.py` |
| AC-2: Acceptance and shared conformance | Every `python.*` truss has a passing negative/positive fixture pair (plus named `regressions/`) in `rust/python/acceptance.yml`, replayed by both Cargo and Go (`TestPythonAcceptance`), and `python.architecture.file-size-limit` passes `file-line-boundary` conformance within budget. | `just python-acceptance`, `just regression python.*`, `just maintainer audit`, and `just shared-conformance` |
| AC-3: Map, smoke, and golden compliance | `overtruss-python` pins `catalog-v1.json` and `map-v1.json` goldens, passes CLI `smoke.rs` fail-closed checks, and conforms to `truss-result/v1` and `overtruss/map/v1`. | `rust/python/tests/{smoke,map}.rs` and `just contract-test` |
| AC-4: Polyglot and self-hosted enforcement | `overtruss init`, `overtruss check`, and `overtruss audit --polyglot` orchestrate `overtruss-python`, and this repository passes `just python-check` and `overtruss-rust check --all`. | `just python-check` and `just ci` |

# Drawbacks

- Pinning `ruff_python_parser` and `toml` adds pure-Rust compile units to the Cargo workspace, slightly increasing cold Cargo build times.
- Supporting both `[tool.overtruss]` in `pyproject.toml` and `overtruss-python.json` requires testing both config loaders and rejecting conflicting dual configs cleanly.

# Alternatives

## Alternative 1: Write `overtruss-python` in Python using stdlib `ast`

Using Python's built-in `ast` module avoids Rust parser dependencies, but ties syntax support to whichever `python3` binary happens to be on the host `PATH` (for example, failing on Python 3.12 hosts when auditing Python 3.14 t-strings or PEP 695 constructs) and breaks single-file static binary distribution.

## Alternative 2: Delegate all checks to Ruff or Flake8 plugins

Ruff excels at per-file lint rules, which teams should continue using. However, Ruff does not emit `truss-result/v1` or `overtruss/map/v1` dependency bundles, maintain directory-keyed shrink-only OverTruss baselines with `--grow-reason`, or participate in `truss/registry.yml` polyglot promotion gates.

# Adoption Strategy

1. Single-language Python repositories can install `overtruss-python` directly (`cargo binstall` or release archive), run `overtruss-python audit .` with zero configuration, and add `[tool.overtruss]` to `pyproject.toml` when declaring `entrypoints` or `forbid-imports`.
2. Polyglot repositories can run `overtruss init` or add `tool: producer` (`check: overtruss-python`) trusses to `truss/registry.yml` and gate Python alongside Go, Rust, Web, and Node.js.

# Unresolved Questions

| Question | Owner | Blocking impact | Resolution or next step |
| --- | --- | --- | --- |
| Should `overtruss-python` gain a `contract-extract` subcommand for FastAPI routes and `httpx`/`requests` callers under RFC-006? | OverTruss maintainers | Non-blocking for core structural producer and boundary validation check | Defer route/client extraction to a follow-up RFC-006 slice once `overtruss-python` lands |
