<a href="https://jrepp.github.io/overtruss/manual.html">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="design/marks/overtruss-hero-dark.svg">
    <img alt="OverTruss — open the manual" src="design/marks/overtruss-hero-light.svg">
  </picture>
</a>

OverTruss validates code structure and automates Go package refactoring. It maps dependencies, checks structural rules, and turns a declared Go architecture into a plan for automated package moves and merges. Each rule has a stable code, such as `go.architecture.declared-import-edges`, that connects a finding to its explanation and a worked example.

## Try it in your Go module

Run this from the directory containing your project's `go.mod`.

```sh
go run github.com/jrepp/overtruss/cmd/overtruss@latest map
```

Open `.overtruss/map.html` to explore the Truss Map. Use dependency layers to drill from directories into packages and their imports and importers, select a family on the radar to inspect its checks, or select a heatmap tile to open a file and its sibling dependencies. Choose **Findings shown** to shade the heatmap by one family or one truss.

Each run is also kept under `.overtruss/maps/`, named after its commit, so mapping again later draws the previous run on the family radar and lists each truss whose count moved. Add `--compare ../other-repo` to lay another repository's latest run over yours, and `--family architecture` to map one family. Go downloads the tool on the first run. The command leaves your module's dependencies alone. If your project has no OverTruss registry, it uses the built-in catalog of 67 Go rules.

Use Go 1.27.3 or newer. Lint checks also need `golangci-lint` 2.14.0 on your `PATH`. The report identifies checks that need more configuration or evidence. To include test coverage, pass `map --coverage cover.out` with a profile from your module.

## Automate Go package refactoring

Use the package graph as input to a refactoring pipeline. Declare where packages
should live and which imports they may use; OverTruss generates an ordered plan.
The companion `gomove` tool relocates packages, merges packages with the same
Go package name, and rewrites affected import paths across the module.

From your Go module:

```sh
overtruss architecture init
# Edit truss/architecture.yml: target packages, imports and explicit moves.
overtruss architecture plan
# Review .overtruss/architecture-plan.json before applying it.
go run github.com/jrepp/overtruss/cmd/gomove@latest .overtruss/architecture-plan.json
go test ./...
overtruss graph
overtruss check --strict --point ci .
```

A move marked for review stops `gomove` unless explicitly allowed. Verification
is a separate step: `gomove` does not run tests or structural checks itself.
Package splitting and arbitrary import-edge changes are not automated; edge
changes in the plan record intent for follow-up edits. Work on a branch and
review the resulting diff. [Target format, moves and verification](docs/architecture.md)

## Install locally

From an OverTruss checkout, run `just install` to build or update every CLI in `~/.local/bin`: `overtruss`, `gomove`, `overtruss-rust`, `overtruss-web`, `overtruss-node`, and `overtruss-python`. To install a single component, run `just install-go`, `just install-rust`, `just install-web`, `just install-node`, or `just install-python`.

If `~/.local/bin` is missing from your `PATH`, add this line to your shell profile and reload it:

```sh
export PATH="$HOME/.local/bin:$PATH"
```

Run `overtruss help` to verify the installation.

## Use it with your team

Generate a project-owned registry with the default checks and thresholds. Mechanical checks start in observe mode, OverTruss-specific paths and baselines are removed, ordering is stable, and an existing registry is never overwritten.

```sh
go get -tool github.com/jrepp/overtruss/cmd/overtruss@latest
go tool overtruss init
go tool overtruss audit
```

Review `truss/registry.yml`, set project thresholds and choose which checks to enforce. Commit the resolved tool version in `go.mod` and `go.sum`.

```sh
go tool overtruss check --strict --point ci .
```

`go get -tool` records the resolved version. Teammates and CI run `go tool overtruss` with that version. If your project vendors its dependencies, run `go mod vendor` after adding or updating the tool. Use `go tool overtruss baseline CODE` to record existing findings as a shrink-only allowance; `freeze` remains an alias.

When you're ready to enforce rules, select them in your own `truss/registry.yml` and configure their lint rules and allowances. Then use `go tool overtruss check --strict --point ci .` in CI to check the whole module. [Adoption guide](docs/dev/trusses.md#using-the-cli)

In a multi-module or legacy repository, pilot one active pure-Go module first (chosen by recent commit frequency, before tackling build-tagged or CGo modules). Use `overtruss audit` to promote already-clean checks straight to `block` mode and freeze existing debt in `ratchet` mode with `overtruss baseline CODE` so regressions are blocked without a big-bang rewrite. Commit `truss/` (registry, architecture, baselines) and ignore `.overtruss/` (local run artifacts). Before wiring a pre-commit hook, check `git config --get core.hooksPath` — if a managed global hook dispatcher is configured, install into `.git/hooks/pre-commit` rather than overriding `core.hooksPath`, and scope checks to touched modules.

## Agent quickstart

For a repository with OverTruss pinned, add this paragraph to its agent instructions.

> Run `go tool overtruss llms` for the guide that matches this repository's tool version. Run `go tool overtruss audit` to find issues, then `go tool overtruss findings TRUSS_CODE` with a code from the audit. Inspect the reported source and cite the code and location when proposing a fix.

The guide is also available as [llms.txt](truss/llms.txt). For custom checks, `go tool overtruss graph` exports the module's package dependencies as JSON. [Extension example](docs/extensions.md)

## Rust workspaces

From a Cargo workspace, install the experimental Rust checker, list its checks and run one. A Cargo workspace needs no registry: `overtruss init` and `overtruss architecture init` govern a Go module, and they point a root that holds a `Cargo.toml` but no `go.mod` at this checker.

```sh
cargo install --git https://github.com/jrepp/overtruss --locked overtruss-rust
overtruss-rust list
overtruss-rust check rust.workspace.path-dependencies-are-members
```

Three checks read Cargo dependency declarations. The architecture and reachability checks load the whole program, so they need `rustup component add rust-src`; layers are declared in the root `Cargo.toml`. `overtruss-rust audit` runs every check and prints an inventory, and `overtruss-rust map` writes the `overtruss/map/v1` data bundle; `overtruss map --bundle .overtruss/map.json` turns it into the Truss Map, kept and compared like a Go run.

See the [Rust guide](rust/README.md) for the checks, the layer declaration and exit codes.

## Node.js projects

From a JavaScript or TypeScript project, install the experimental Node.js checker and run its audit. It needs no Node install and runs no project code.

```sh
cargo install --git https://github.com/jrepp/overtruss --locked overtruss-node
overtruss-node audit .
overtruss-node check javascript.architecture.acyclic-modules .
```

It reports import cycles, oversized files, functions with too many parameters, empty `catch` blocks, and, once declared in `overtruss-node.json`, import boundaries and `process.env` reads outside entrypoints. See the [Node.js guide](rust/node/README.md).

## Python projects

From a Python project or `uv` workspace, install the experimental Python checker and run its audit. It parses modern Python 3.12–3.15 syntax without a Python runtime or `.venv`, and reads `[tool.overtruss]` from `pyproject.toml` (or `overtruss-python.json`).

```sh
cargo install --git https://github.com/jrepp/overtruss --locked overtruss-python
overtruss-python audit .
overtruss-python check python.architecture.acyclic-modules .
```

It reports `TYPE_CHECKING`-aware import cycles, oversized modules, functions with too many parameters, discarded `asyncio.create_task` handles, unvalidated `.json()` boundary payloads, direct wall-clock reads, silent `except`/`except*` handlers, unconstrained `pyproject.toml` dependencies, and declared import or entrypoint boundaries. See the [Python guide](rust/python/README.md).

## Contributing

In an OverTruss checkout, run `just ci` for the full suite or `just regression TRUSS_CODE` to replay one rule's acceptance cases. The CI lanes use Go 1.27.4 (the go.mod toolchain line; the module itself builds on 1.27.3), golangci-lint 2.14.0, stable Rust with rustfmt and rust-src, and Node 26. [Contributor instructions](AGENTS.md) · [Recording a regression](docs/dev/trusses.md#recording-a-regression) · [Engineering documents](docs-cms/README.md) · [MIT license](LICENSE)
