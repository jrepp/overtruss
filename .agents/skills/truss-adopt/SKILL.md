---
name: truss-adopt
description: Add OverTruss to a consuming Go module or try its native checker in a Cargo workspace.
---

For Go, use the tool dependency and vendoring commands in README.md. Verify the installed build with `go tool overtruss llms`. Audit the consuming module first. Select the checks it can supply evidence for, adapt the named lint rules and scope paths, and enable clean rules in block mode. Record repository-local allowances for existing debt and approved inventory before enabling those ratchets. A result produced against a different registry has a different digest.

For Cargo, install the native tool from the checkout with `cargo install --locked --path rust` and use `overtruss-rust list` to discover supported checks. Run the check from the consumer workspace or pass its Cargo.toml explicitly.
