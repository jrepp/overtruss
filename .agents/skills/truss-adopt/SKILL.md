---
name: truss-adopt
description: Add OverTruss to a consuming Go module or try its native checker in a Cargo workspace.
---

For Go, use the tool dependency and vendoring commands in README.md. Verify the installed build with `go tool overtruss llms`. Run `go tool overtruss init` to generate a project registry whose mechanical checks start in observe mode, without OverTruss-specific scopes or baselines. Adjust numeric defaults under each control's `limits` and add exact-file or directory-prefix overrides under `limits.paths`; the most specific matching path wins. Audit the consuming module, configure named lint rules, and enable clean rules in block mode. Use `go tool overtruss baseline CODE` to record repository-local shrink-only allowances for existing debt. The older `freeze` command is an alias. A result produced against a different registry has a different digest.

For Cargo, install the native tool from the checkout with `cargo install --locked --path rust` and use `overtruss-rust list` to discover supported checks. Run the check from the consumer workspace or pass its Cargo.toml explicitly.
