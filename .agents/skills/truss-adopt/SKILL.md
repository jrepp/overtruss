---
name: truss-adopt
description: Add OverTruss to a consuming Go module or try its native checker in a Cargo workspace.
---

For Go, use the tool dependency and vendoring commands in README.md. Verify the installed build with `go tool overtruss llms`. In a multi-module repository, pilot one active pure-Go module first (avoiding CGo/build-tagged `main` packages until the base workflow is proven); ensure `go.sum` is populated so type-checking succeeds. Run `go tool overtruss init` to generate a project registry whose mechanical checks start in observe mode, without OverTruss-specific scopes or baselines. Adjust numeric defaults under each control's `limits` and add exact-file or directory-prefix overrides under `limits.paths`; the most specific matching path wins. Audit the consuming module, map findings to the project's existing coding standards, and promote checks in `truss/registry.yml`:

- Clean checks → `mode: block` (ensure `waiver_role: review` is set).
- Existing debt → `mode: ratchet` with `baseline: truss/baselines/CODE.txt`, then run `go tool overtruss baseline CODE` to record shrink-only allowances (`freeze` is an alias).
- Pre-commit gating → add `pre-commit` to `points` on each promoted truss, commit `truss/`, and add `.overtruss/` to `.gitignore`. Check `git config --get core.hooksPath` before wiring hooks: if a managed global hooks path is active, install into `.git/hooks/pre-commit` (which global dispatchers chain) rather than overriding `core.hooksPath`, and scope checks to touched modules.

A result produced against a different registry has a different digest.

For Cargo, install the native tool from the checkout with `cargo install --locked --path rust` and use `overtruss-rust list` to discover supported checks. Run the check from the consumer workspace or pass its Cargo.toml explicitly. A Cargo workspace needs no registry: `go tool overtruss init` and `overtruss architecture init` govern a Go module, and a root that holds a Cargo.toml and no go.mod is pointed at the native tool instead. `overtruss audit` on a root with no Go module leaves the Go trusses out as not applicable, and a root with a Cargo.toml is pointed at `overtruss-rust audit`.
