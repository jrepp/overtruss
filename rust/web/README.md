# Native web checker

`overtruss-web` is the native checker for web frontends: CSS, TypeScript and
JavaScript. It shares the domain model with `overtruss-rust` through
`overtruss-core`, so its findings flow through the same pipeline as every
other producer's: the `truss-result/v1` artifact, the ratchet baselines and
the `overtruss/map/v1` bundle, with no adapter code.

## Commands

- `overtruss-web version` prints the Cargo package version, which the
  workspace sets in the root `Cargo.toml`.
- `overtruss-web list` prints the implemented checks, one per line: the
  truss code, two spaces, the title.
- `overtruss-web check CODE ROOT` runs one check over the audit root.
  Exit 0 is clean, 1 is findings, 2 is invalid input: a missing or invalid
  config, a stylesheet that does not parse, or a malformed baseline.
- `overtruss-web audit [--json] ROOT` inventories every implemented check
  over the audit root. It prints the text inventory, or `--json` prints the
  `truss-result/v1` artifact. Debt is the expected content of an inventory,
  so the audit exits 1 only when a check could not run.

## The checks

Both checks hold the text styles a project writes to the values its design
system declares, so a locked system can be enforced rather than suggested.

- `css.design.type-scale` reports a font size that is not one of the sizes
  the project declares. It reads `font-size` longhands and the size slot of
  the `font` shorthand, including a shorthand whose size is a `var()`.
- `css.design.type-weight-set` reports a font weight that is not one of the
  weights the project declares. It reads `font-weight` longhands and the
  weight slot of the `font` shorthand, where `bold` and `normal` carry
  their numeric weights (700 and 400) and `bolder` and `lighter` are
  outside any numeric set.

Both checks key their findings, so both take a baseline.

## Configuration

The checks read `overtruss-web.json` at the audit root. The file declares
the type scale and the weight set; without it there is nothing to hold the
styles to, so `check` exits 2.

```json
{
  "font-sizes": ["0.75rem", "0.875rem", "1rem", "16px", "18px"],
  "font-weights": [400, 500, 600, 700]
}
```

- `font-sizes` is a list of px or rem sizes, such as `"16px"` or
  `"0.9375rem"`. A size in any other unit is outside the declared scale.
  Two entries with the same value and unit are one token: `"16px"` and
  `"16.0px"` are the same size.
- `font-weights` is a list of weights from 1 to 1000, or the keywords
  `"normal"` (400) and `"bold"` (700).
- An unknown key, a size in another unit, or a weight outside the range is
  invalid config and exits 2; it is never a finding and never a panic.

## What the scanner reads

Stylesheets are parsed with lightningcss (compile-time only; the binary
needs no Node, no npm install and no browser). Every style rule under the
root is read, including rules inside `@media`, `@supports`, `@layer`,
`@container`, `@scope`, `@starting-style`, nesting and `@keyframes`. A
declaration the parser types fully — such as `font: 600 16px/1.5 system-ui`
— is read through its typed slots. A declaration that carries a `var()` —
such as `font: 600 var(--scale-label)/1.5 var(--mono)` — arrives as a token
list, and the `font` shorthand's positional grammar locates the weight and
size slots in it without resolving anything: a `var(--name, fallback)`
whose fallback is a single value is read as that value, and a `var()` with
no usable fallback leaves its slot unverifiable and passes silently.
Resolving definitions across files, or reporting unresolved references
themselves, is future work.

A constant `calc()` is simplified by the parser, so `calc(12px + 4px)` is
judged as `16px`; a `calc()` over a variable is judged as written.
Custom property definitions (`--x: 21px`) are not font values and are not
read.

## Findings and keys

A finding is a core `Finding`: the file relative to the audit root, a line,
the text, and the key a baseline counts by. The key is
`<relative-file> <property>:<value>`, with the value written the way CSS
writes it, and it is line-free: moving a rule does not churn a baseline.

The line is the rule's first line, not the declaration's: the parser keeps
positions per rule only. The finding text names the property and value, so
a row is findable in the rule; no per-declaration line is fabricated.

## Baselines

Both checks are ratchets in the shared format: a baseline lives at
`truss/baselines/CODE.txt` under the audit root, with `#` comment lines and
one `<count> <key>` row per key, sorted. `check` holds the check to it:
every key at or below its row passes, a key above its row — including a key
with no row — fails with the key named, and a key below its row is stale:
noted on stderr, still passing, until the row is lowered. The recording
semantics are the core crate's: a rise needs a grow reason, which is kept
in the file's header.

## Audit

`audit` runs both checks over one walk of the audit root. The JSON artifact
clusters each truss's findings by directory under `sites`, reports the
`ratchet_baseline` entries when the root records one, and records the css
worker's time under `metrics` — the same shape the gate, `overtruss report`
and the map bundles read from every other producer.

## Scope

`check` and `audit` read every `.css` file under the audit root, in path
order. Directories whose names start with `.` and `node_modules` are
skipped; they are not project sources. TypeScript and JavaScript checks
follow in later work, under the same config file and the same pipeline.

## Distribution

The checker is one static binary: the CSS engine compiles in, and there is
no runtime dependency on Node, npm or a browser.

## Map

The planned `map` subcommand writes an `overtruss/map/v1` bundle through
`overtruss-core`, so the gate, the report and the Truss Map consume web
findings unchanged, beside the bundles they read from the other producers
today.
