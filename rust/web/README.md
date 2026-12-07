# Native web checker

`overtruss-web` is the native checker for web frontends: CSS, TypeScript and
JavaScript. It shares the domain model with `overtruss-rust` through
`overtruss-core`, so its findings flow through the same pipeline as every
other producer's: the `truss-result/v1` artifact, the ratchet baselines and
the `overtruss/map/v1` bundle, with no adapter code.

## Commands

- `overtruss-web version` prints the Cargo package version, which the
  workspace sets in the root `Cargo.toml`.
- `overtruss-web list` prints the implemented checks. None are implemented
  yet, so it prints nothing: the catalog lists implemented checks only.
- `overtruss-web check CODE [CODE...]` and `overtruss-web audit` refuse with
  exit 2 until the first check lands, rather than report an empty catalog as
  clean. `audit --json` still writes the empty `truss-result/v1` artifact,
  so the handoff shape is proven end to end.

## Planned checks

The first checks land under the `css.design.*` namespace, starting with the
shared `design.tokens-defined` control: the values a frontend writes are the
tokens the design system declares, and every reference resolves to one.
Later namespaces follow the same `language.family.rule` shape the truss
codes use everywhere.

## Baselines

A ratchet baseline keeps the format every producer shares:
`truss/baselines/CODE.txt` under the workspace root, comment lines starting
with `#`, then one `<count> <key>` row per key, sorted by key. The
repository's allowance tooling already reads this format, so a web baseline
needs no new reader and only ever shrinks.

## Distribution

The checker is one static binary with no runtime dependencies: it needs no
Node, no npm install and no browser to run. The web language engines are
compiled in, the way `overtruss-rust` compiles its own analysis libraries
in.

## Map

The planned `map` subcommand writes an `overtruss/map/v1` bundle through
`overtruss-core`, so the gate, the report and the Truss Map consume web
findings unchanged, beside the bundles they read from the other producers
today.
