# Native Rust checker

From the repository root, run `cargo run --locked -p overtruss-rust -- list` to see implemented trusses. The first, rust.workspace.path-dependencies-are-members, checks whether each local path dependency of a workspace member resolves to another member. This is an architectural convention that a project may choose to enforce. Cargo itself permits path dependencies outside a workspace.

Run `overtruss-rust check rust.workspace.path-dependencies-are-members --manifest-path path/to/Cargo.toml`. It uses offline Cargo metadata and reports the importing member and dependency. Exit 0 means clean, 1 means findings, and 2 means invalid input or unavailable evidence.

The root Cargo.toml owns the tooling workspace. Sample projects under tests/fixtures own separate workspaces. Each native code has a passing workspace, a failing workspace and its expected diagnostic. Add a named regression under `tests/fixtures/CODE/regressions/NAME/` with the same good and bad workspaces and expected diagnostics. Run `just regression CODE` from the repository root for that check, or `cargo test --locked --workspace` for the full acceptance suite. Two further checks inspect the effective dependency declarations of each workspace member, including inherited, build, dev and target-specific dependencies.

- `rust.workspace.registry-dependencies-have-version-constraints` reports registry dependencies whose Cargo requirement is `*`. A partial wildcard such as `1.*` constrains the version and passes.
- `rust.workspace.git-dependencies-pin-commits` requires Git dependencies to declare a 40-hex-digit commit in `rev`. A branch, tag, short revision or default branch produces a finding even when Cargo.lock records a resolved commit.
